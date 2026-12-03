// Package access verifies the Cloudflare Access JWT that Access adds to each
// request it lets through (the Cf-Access-Jwt-Assertion header). The agent
// checks the signature, the issuer, the audience and the time itself, so a
// request that does not come through Access fails, even when it reaches the
// origin by another path.
package access

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Header is the header that Cloudflare Access sets on each request to the origin.
const Header = "Cf-Access-Jwt-Assertion"

// ErrInvalid wraps each reason that a token is refused.
var ErrInvalid = errors.New("the Cloudflare Access token is not valid")

// Config is one Cloudflare Access application.
type Config struct {
	// TeamDomain is the team's domain, for example "example.cloudflareaccess.com".
	TeamDomain string
	// Audience is the Application Audience (AUD) tag of the Access application.
	Audience string
	// Client fetches the team's keys. Default http.DefaultClient.
	Client *http.Client
	// Now replaces the clock, for tests.
	Now func() time.Time
	// CertsURL replaces https://<TeamDomain>/cdn-cgi/access/certs, for tests.
	CertsURL string
}

// Identity is who the token names. A person has an Email. An Access service
// token has a CommonName and no Email.
type Identity struct {
	Email      string
	CommonName string
	Subject    string
}

// Name is the email in lower case, or the service token's common name.
func (i Identity) Name() string {
	if i.Email != "" {
		return strings.ToLower(i.Email)
	}
	return i.CommonName
}

// Verifier checks tokens. It keeps the team's keys and fetches them again
// when a token names a key it does not hold.
type Verifier struct {
	cfg    Config
	issuer string
	certs  string

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

// keyTTL is how long the keys stay before the Verifier fetches them again.
// refetchGap is the shortest time between two fetches for an unknown key,
// so a token with a made-up key id cannot make the agent call Cloudflare on
// each request.
const (
	keyTTL     = time.Hour
	refetchGap = 30 * time.Second
	leeway     = time.Minute
)

// New makes a Verifier. It fetches no key until the first token.
func New(cfg Config) (*Verifier, error) {
	cfg.TeamDomain = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.TeamDomain)), "https://"), "/")
	if cfg.TeamDomain == "" || strings.ContainsAny(cfg.TeamDomain, "/?#@ ") {
		return nil, fmt.Errorf("the Access team domain %q is not a host name like example.cloudflareaccess.com", cfg.TeamDomain)
	}
	if strings.TrimSpace(cfg.Audience) == "" {
		return nil, errors.New("the Access application audience (AUD tag) is empty")
	}
	if cfg.Client == nil {
		cfg.Client = http.DefaultClient
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	certs := cfg.CertsURL
	if certs == "" {
		certs = "https://" + cfg.TeamDomain + "/cdn-cgi/access/certs"
	}
	return &Verifier{cfg: cfg, issuer: "https://" + cfg.TeamDomain, certs: certs}, nil
}

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type claims struct {
	Iss        string          `json:"iss"`
	Aud        json.RawMessage `json:"aud"`
	Exp        float64         `json:"exp"`
	Nbf        float64         `json:"nbf"`
	Iat        float64         `json:"iat"`
	Sub        string          `json:"sub"`
	Email      string          `json:"email"`
	CommonName string          `json:"common_name"`
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Verify checks a token and gives its identity.
func (v *Verifier) Verify(ctx context.Context, token string) (Identity, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Identity{}, invalid("it is not a JWT")
	}
	var h header
	if err := decodePart(parts[0], &h); err != nil {
		return Identity{}, invalid("the header: %v", err)
	}
	if h.Alg != "RS256" {
		return Identity{}, invalid("the algorithm %q is not RS256", h.Alg)
	}
	key, err := v.key(ctx, h.Kid)
	if err != nil {
		return Identity{}, err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Identity{}, invalid("the signature is not base64url")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig); err != nil {
		return Identity{}, invalid("the signature does not match")
	}
	var c claims
	if err := decodePart(parts[1], &c); err != nil {
		return Identity{}, invalid("the claims: %v", err)
	}
	if c.Iss != v.issuer {
		return Identity{}, invalid("the issuer %q is not %q", c.Iss, v.issuer)
	}
	if !audienceHas(c.Aud, v.cfg.Audience) {
		return Identity{}, invalid("the audience is not this application")
	}
	now := v.cfg.Now()
	if c.Exp == 0 || now.After(unix(c.Exp).Add(leeway)) {
		return Identity{}, invalid("the token has expired")
	}
	if c.Nbf != 0 && now.Add(leeway).Before(unix(c.Nbf)) {
		return Identity{}, invalid("the token is not valid yet")
	}
	id := Identity{Email: c.Email, CommonName: c.CommonName, Subject: c.Sub}
	if id.Name() == "" {
		return Identity{}, invalid("the token names no email and no service token")
	}
	return id, nil
}

// FromRequest verifies the Access header of a request.
func (v *Verifier) FromRequest(r *http.Request) (Identity, error) {
	tok := r.Header.Get(Header)
	if tok == "" {
		return Identity{}, invalid("the request has no %s header; it did not come through Cloudflare Access", Header)
	}
	return v.Verify(r.Context(), tok)
}

func unix(f float64) time.Time { return time.Unix(int64(f), 0) }

func audienceHas(raw json.RawMessage, want string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == want
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return slices.Contains(many, want)
	}
	return false
}

func decodePart(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return errors.New("not base64url")
	}
	return json.Unmarshal(b, v)
}

// key gives the public key for a key id, and fetches the keys when it holds
// none, when they are old, or when the id is new and the last fetch is not
// too recent.
func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.cfg.Now()
	k, ok := v.keys[kid]
	stale := v.keys == nil || now.Sub(v.fetched) > keyTTL
	if ok && !stale {
		return k, nil
	}
	if !ok && !stale && now.Sub(v.fetched) < refetchGap {
		return nil, invalid("the key %q is not a key of the team", kid)
	}
	keys, err := v.fetch(ctx)
	if err != nil {
		if ok {
			return k, nil
		}
		return nil, fmt.Errorf("fetch the Cloudflare Access keys: %w", err)
	}
	v.keys, v.fetched = keys, now
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, invalid("the key %q is not a key of the team", kid)
}

type jwks struct {
	Keys []struct {
		Kid string `json:"kid"`
		Kty string `json:"kty"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

func (v *Verifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certs, nil)
	if err != nil {
		return nil, err
	}
	res, err := v.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", v.certs, res.Status)
	}
	var set jwks
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	out := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		n, err1 := base64.RawURLEncoding.DecodeString(k.N)
		e, err2 := base64.RawURLEncoding.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		out[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(out) == 0 {
		return nil, errors.New("the key set has no RSA key")
	}
	return out, nil
}
