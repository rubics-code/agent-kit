package identity

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"google.golang.org/adk/v2/server/authn"
	"google.golang.org/adk/v2/server/authz"
)

// Authenticator finds the principal of a request. It does not set the roles
// from access.users or the scopes: Middleware does that with Access.Resolve.
type Authenticator interface {
	Authenticate(r *http.Request) (*Principal, error)
}

// ErrNoCredential means that the request has no credential for this
// authenticator, so the next one in a Chain can try.
var ErrNoCredential = errors.New("no credential for this authenticator")

// ErrBadCredential means that the request has a credential, and it is not
// valid. A Chain stops at this error.
var ErrBadCredential = errors.New("the credential is not valid")

// Chain tries each authenticator in turn. The first principal wins. A bad
// credential stops the chain, so a bad token never falls through to a weaker
// check.
type Chain []Authenticator

func (c Chain) Authenticate(r *http.Request) (*Principal, error) {
	for _, a := range c {
		p, err := a.Authenticate(r)
		if errors.Is(err, ErrNoCredential) {
			continue
		}
		return p, err
	}
	return nil, ErrNoCredential
}

// Header trusts a header that a proxy sets with the user's name. Use it only
// behind a proxy that does the sign-in and removes the header from the
// client's request.
type Header struct{ Name string }

func (h Header) Authenticate(r *http.Request) (*Principal, error) {
	v := strings.TrimSpace(r.Header.Get(h.Name))
	if v == "" {
		return nil, ErrNoCredential
	}
	return &Principal{ID: v, Name: v, Kind: Person, Source: "header"}, nil
}

// OperatorToken is the agent's own bearer token (<PREFIX>_TOKEN). Its
// principal is the operator.
type OperatorToken struct {
	Token string
	Name  string // the operator's name, for copy
}

func (o OperatorToken) Authenticate(r *http.Request) (*Principal, error) {
	got, ok := bearer(r)
	if !ok {
		return nil, ErrNoCredential
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(o.Token)) != 1 {
		return nil, ErrNoCredential
	}
	return &Principal{ID: OperatorID, Name: o.Name, Kind: Person, Source: "token"}, nil
}

// Tokens checks the bearer token against the hashes in access.tokens.
func (a *Access) Tokens() Authenticator { return tokenAuth{a} }

type tokenAuth struct{ a *Access }

func (t tokenAuth) Authenticate(r *http.Request) (*Principal, error) {
	got, ok := bearer(r)
	if !ok || t.a == nil {
		return nil, ErrNoCredential
	}
	sum := sha256.Sum256([]byte(got))
	for _, tk := range t.a.tokens {
		if subtle.ConstantTimeCompare(sum[:], tk.hash) == 1 {
			return &Principal{ID: "token:" + tk.name, Name: tk.name, Kind: Service, Source: "token", Roles: append([]string{}, tk.roles...)}, nil
		}
	}
	return nil, ErrNoCredential
}

// HashToken gives the value for access.tokens[].sha256.
func HashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return fmt.Sprintf("%x", sum)
}

func bearer(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) < 7 || !strings.EqualFold(h[:7], "Bearer ") {
		return "", false
	}
	t := strings.TrimSpace(h[7:])
	return t, t != ""
}

// OIDC checks a JWT from one issuer: the signature against the issuer's
// keys, the issuer, the audience and the expiry.
type OIDC struct {
	is       IssuerData
	verifier *oidc.IDTokenVerifier
}

// NewOIDC makes the check for one issuer. Without a JWKS URL it reads the
// issuer's discovery document now, so a wrong issuer stops the agent at
// start. client makes the calls for the keys. It obeys HTTPS_PROXY.
func NewOIDC(ctx context.Context, is IssuerData, client *http.Client) (*OIDC, error) {
	if client != nil {
		ctx = oidc.ClientContext(ctx, client)
	}
	// The key set keeps this context for each later fetch of the keys, so it
	// must not end with the start-up context.
	ctx = context.WithoutCancel(ctx)
	conf := &oidc.Config{ClientID: is.Audience}
	if is.UserClaim == "" {
		is.UserClaim = "sub"
	}
	if is.JWKS != "" {
		return &OIDC{is: is, verifier: oidc.NewVerifier(is.Issuer, oidc.NewRemoteKeySet(ctx, is.JWKS), conf)}, nil
	}
	p, err := oidc.NewProvider(ctx, is.Issuer)
	if err != nil {
		return nil, fmt.Errorf("the issuer %s: %w", is.Name, err)
	}
	return &OIDC{is: is, verifier: p.Verifier(conf)}, nil
}

func (o *OIDC) token(r *http.Request) (string, bool) {
	if o.is.Header == "" || strings.EqualFold(o.is.Header, "Authorization") {
		return bearer(r)
	}
	t := strings.TrimSpace(r.Header.Get(o.is.Header))
	return t, t != ""
}

func (o *OIDC) Authenticate(r *http.Request) (*Principal, error) {
	raw, ok := o.token(r)
	if !ok || unverifiedIssuer(raw) != o.is.Issuer {
		// Not a JWT from this issuer: another authenticator can try.
		return nil, ErrNoCredential
	}
	tok, err := o.verifier.Verify(r.Context(), raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCredential, err)
	}
	var claims map[string]any
	if err := tok.Claims(&claims); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCredential, err)
	}
	user, _ := claims[o.is.UserClaim].(string)
	if strings.TrimSpace(user) == "" {
		return nil, fmt.Errorf("%w: the token has no %s claim", ErrBadCredential, o.is.UserClaim)
	}
	// An email that the issuer did not check could belong to anyone.
	if o.is.UserClaim == "email" {
		if v, ok := claims["email_verified"].(bool); ok && !v {
			return nil, fmt.Errorf("%w: the email is not verified", ErrBadCredential)
		}
	}
	roles := append([]string{}, o.is.Roles...)
	if o.is.RolesClaim != "" {
		switch v := claims[o.is.RolesClaim].(type) {
		case []any:
			for _, x := range v {
				if s, ok := x.(string); ok {
					roles = append(roles, s)
				}
			}
		case string:
			roles = append(roles, strings.Fields(v)...)
		}
	}
	name, _ := claims["name"].(string)
	if name == "" {
		name = user
	}
	return &Principal{ID: o.is.Name + ":" + user, Name: name, Kind: Person, Source: o.is.Name, Roles: roles}, nil
}

// unverifiedIssuer reads the iss claim with no check, only to pick the
// issuer whose keys check the token.
func unverifiedIssuer(raw string) string {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		Iss string `json:"iss"`
	}
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	return c.Iss
}

// Middleware authenticates each request and puts the principal on its
// context, with the roles and scopes from access. It also puts an ADK
// authn.Caller with the same id, for the ADK REST authorizer. With a local
// principal, every request gets that principal and no check runs: use it
// only on a loopback address.
func Middleware(a Authenticator, access *Access, local *Principal) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var p *Principal
			if local != nil {
				cp := *local
				p = &cp
			} else {
				var err error
				p, err = a.Authenticate(r)
				switch {
				case errors.Is(err, ErrNoCredential) || (err == nil && p == nil):
					http.Error(w, "unauthorized: a credential is needed", http.StatusUnauthorized)
					return
				case err != nil:
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				p = access.Resolve(p)
			}
			ctx := WithPrincipal(r.Context(), p)
			ctx = authn.WithCaller(ctx, &authn.Caller{UserID: p.ID})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// Authorizer is the ADK REST authorizer: a caller acts only as its own user
// id. The local operator may act as any user id.
type Authorizer struct{}

func (Authorizer) CanActAsUser(ctx context.Context, userID string) error {
	p, ok := FromContext(ctx)
	if !ok {
		return fmt.Errorf("%w: no principal", authz.ErrUnauthorized)
	}
	if p.Local || p.ID == userID {
		return nil
	}
	return fmt.Errorf("%w: a caller acts only as itself", authz.ErrUnauthorized)
}
