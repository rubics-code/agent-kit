package access

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const (
	team = "example.cloudflareaccess.com"
	aud  = "aud-tag-123"
)

var now = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

// Team is a fake Access team: it signs tokens and serves its key set.
type Team struct {
	key     *rsa.PrivateKey
	kid     string
	fetches atomic.Int32
	srv     *httptest.Server
}

func newTeam(t *testing.T) *Team {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tm := &Team{key: k, kid: "kid-1"}
	tm.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tm.fetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": tm.kid, "kty": "RSA", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
		}}})
	}))
	t.Cleanup(tm.srv.Close)
	return tm
}

func (tm *Team) sign(t *testing.T, key *rsa.PrivateKey, hdr, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	head := enc(hdr) + "." + enc(claims)
	sum := sha256.Sum256([]byte(head))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return head + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (tm *Team) token(t *testing.T, change func(c map[string]any)) string {
	c := map[string]any{
		"iss": "https://" + team, "aud": []string{aud}, "email": "Brewer@Example.com", "sub": "s1",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
	if change != nil {
		change(c)
	}
	return tm.sign(t, tm.key, map[string]any{"alg": "RS256", "kid": tm.kid}, c)
}

func (tm *Team) verifier(t *testing.T, clock *time.Time) *Verifier {
	t.Helper()
	v, err := New(Config{TeamDomain: team, Audience: aud, CertsURL: tm.srv.URL, Client: tm.srv.Client(), Now: func() time.Time { return *clock }})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAcceptsAValidToken(t *testing.T) {
	tm := newTeam(t)
	clock := now
	id, err := tm.verifier(t, &clock).Verify(t.Context(), tm.token(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if id.Name() != "brewer@example.com" {
		t.Fatalf("name = %q, want the email in lower case", id.Name())
	}
}

func TestAcceptsAServiceToken(t *testing.T) {
	tm := newTeam(t)
	clock := now
	id, err := tm.verifier(t, &clock).Verify(t.Context(), tm.token(t, func(c map[string]any) {
		delete(c, "email")
		c["common_name"] = "abc.access"
	}))
	if err != nil || id.Name() != "abc.access" {
		t.Fatalf("%v %v", id, err)
	}
}

func TestRefusesBadTokens(t *testing.T) {
	tm := newTeam(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	cases := map[string]string{
		"wrong audience": tm.token(t, func(c map[string]any) { c["aud"] = []string{"another-app"} }),
		"wrong issuer":   tm.token(t, func(c map[string]any) { c["iss"] = "https://evil.cloudflareaccess.com" }),
		"expired":        tm.token(t, func(c map[string]any) { c["exp"] = now.Add(-2 * time.Minute).Unix() }),
		"not yet valid":  tm.token(t, func(c map[string]any) { c["nbf"] = now.Add(5 * time.Minute).Unix() }),
		"no identity":    tm.token(t, func(c map[string]any) { delete(c, "email") }),
		"other key": tm.sign(t, other, map[string]any{"alg": "RS256", "kid": tm.kid},
			map[string]any{"iss": "https://" + team, "aud": aud, "email": "a@b.c", "exp": now.Add(time.Hour).Unix()}),
		"alg none": tm.sign(t, tm.key, map[string]any{"alg": "none", "kid": tm.kid},
			map[string]any{"iss": "https://" + team, "aud": aud, "email": "a@b.c", "exp": now.Add(time.Hour).Unix()}),
		"not a jwt": "abc.def",
	}
	for name, tok := range cases {
		clock := now
		if _, err := tm.verifier(t, &clock).Verify(t.Context(), tok); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestATamperedClaimFails(t *testing.T) {
	tm := newTeam(t)
	clock := now
	tok := tm.token(t, nil)
	parts := splitJWT(tok)
	b, _ := json.Marshal(map[string]any{"iss": "https://" + team, "aud": aud, "email": "owner@example.com", "exp": now.Add(time.Hour).Unix()})
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString(b) + "." + parts[2]
	if _, err := tm.verifier(t, &clock).Verify(t.Context(), forged); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a changed claim must fail, got %v", err)
	}
}

func TestCachesTheKeysAndLimitsFetchesForAnUnknownKey(t *testing.T) {
	tm := newTeam(t)
	clock := now
	v := tm.verifier(t, &clock)
	for range 3 {
		if _, err := v.Verify(t.Context(), tm.token(t, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if n := tm.fetches.Load(); n != 1 {
		t.Fatalf("fetches = %d, want 1", n)
	}
	unknown := tm.sign(t, tm.key, map[string]any{"alg": "RS256", "kid": "made-up"}, map[string]any{"exp": now.Add(time.Hour).Unix()})
	for range 5 {
		_, _ = v.Verify(t.Context(), unknown)
	}
	if n := tm.fetches.Load(); n != 1 {
		t.Fatalf("an unknown key id made %d fetches in the refetch gap, want 1 in all", n)
	}
	clock = clock.Add(2 * time.Hour)
	tok := tm.token(t, func(c map[string]any) { c["exp"] = clock.Add(time.Hour).Unix() })
	if _, err := v.Verify(t.Context(), tok); err != nil || tm.fetches.Load() != 2 {
		t.Fatalf("old keys must be fetched again: err=%v fetches=%d", err, tm.fetches.Load())
	}
}

func TestFromRequestNeedsTheHeader(t *testing.T) {
	tm := newTeam(t)
	clock := now
	v := tm.verifier(t, &clock)
	r := httptest.NewRequest("GET", "/", nil)
	if _, err := v.FromRequest(r); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	r.Header.Set(Header, tm.token(t, nil))
	if _, err := v.FromRequest(r); err != nil {
		t.Fatal(err)
	}
}

func TestNewChecksTheConfig(t *testing.T) {
	if _, err := New(Config{TeamDomain: "https://x.cloudflareaccess.com/", Audience: "a"}); err != nil {
		t.Fatalf("a team domain with a scheme must be accepted: %v", err)
	}
	for _, c := range []Config{{TeamDomain: "", Audience: "a"}, {TeamDomain: "x/y", Audience: "a"}, {TeamDomain: "x.cloudflareaccess.com"}} {
		if _, err := New(c); err == nil {
			t.Fatalf("%+v must fail", c)
		}
	}
}

func splitJWT(s string) []string {
	var out []string
	start := 0
	for i := range len(s) {
		if s[i] == '.' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}
