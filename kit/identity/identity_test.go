package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"google.golang.org/adk/v2/server/authn"
)

func TestScopePatterns(t *testing.T) {
	ss := Scopes{"inventory:*", "xero:read"}
	for scope, want := range map[string]bool{
		"inventory:read": true, "inventory:batch:write": true, "xero:read": true,
		"xero:write": false, "inventory": false, "inventoryx:read": false,
	} {
		if got := ss.Allows(scope); got != want {
			t.Errorf("%s: got %v", scope, got)
		}
	}
	if !(Scopes{"*"}).Allows("anything:at:all") {
		t.Error("* must allow every scope")
	}
	for _, bad := range []string{"", "Inventory:read", "inventory:", "inv*", "*:read", "a::b"} {
		if CheckPattern(bad) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestAccessRefusesATypo(t *testing.T) {
	_, err := NewAccess(AccessData{
		Roles:  map[string][]string{"staff": {"inventory:read"}},
		Users:  map[string][]string{"staff:sam": {"stafff"}},
		Tokens: []TokenData{{Name: "bot", SHA256: "abc", Roles: []string{"staff"}}},
		Issuers: []IssuerData{
			{Name: "staff", Issuer: "http://example.com", Audience: "a"},
			{Name: "token", Issuer: "https://x.test", Audience: "a"},
		},
	})
	for _, want := range []string{`"stafff"`, "64 hex", "must use https", `"token"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %s in %v", want, err)
		}
	}
}

func TestResolveGivesTheRolesAndScopesAndDropsUnknownRoles(t *testing.T) {
	a, err := NewAccess(AccessData{
		Roles: map[string][]string{"staff": {"inventory:read"}, "manager": {"inventory:*", "xero:read"}},
		Users: map[string][]string{"staff:sam": {"manager"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := a.Resolve(&Principal{ID: "staff:sam", Roles: []string{"staff", "admin"}})
	if !slices.Equal(p.Roles, []string{"manager", "staff"}) || !p.Allows("inventory:write", "xero:read") || p.Allows("xero:write") {
		t.Fatalf("%+v", p)
	}
	var none *Access
	if q := none.Resolve(&Principal{ID: "x"}); !q.Allows("xero:write") {
		t.Fatal("single-operator mode gives every scope")
	}
}

func req(hdr map[string]string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestProgramTokensMatchOnlyTheirHash(t *testing.T) {
	tok := strings.Repeat("s", 40)
	a, err := NewAccess(AccessData{
		Roles:  map[string][]string{"bot": {"inventory:read"}},
		Tokens: []TokenData{{Name: "stock-bot", SHA256: HashToken(tok), Roles: []string{"bot"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Tokens().Authenticate(req(map[string]string{"Authorization": "Bearer " + tok}))
	if err != nil || p.ID != "token:stock-bot" || p.Kind != Service {
		t.Fatal(p, err)
	}
	if _, err := a.Tokens().Authenticate(req(map[string]string{"Authorization": "Bearer nope"})); !errors.Is(err, ErrNoCredential) {
		t.Fatal(err)
	}
}

// issuer is a fake OIDC issuer with one RSA key.
type issuer struct {
	srv *httptest.Server
	key *rsa.PrivateKey
}

func newIssuer(t *testing.T) *issuer {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	is := &issuer{key: key}
	is.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": is.srv.URL, "jwks_uri": is.srv.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(is.srv.Close)
	return is
}

func (is *issuer) sign(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(claims)
	jws, err := s.Sign(b)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (is *issuer) claims(extra map[string]any) map[string]any {
	c := map[string]any{"iss": is.srv.URL, "aud": "agent", "sub": "u1", "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

func TestOIDCChecksTheSignatureTheAudienceAndTheEmail(t *testing.T) {
	is := newIssuer(t)
	o, err := NewOIDC(context.Background(), IssuerData{Name: "staff", Issuer: is.srv.URL, Audience: "agent", UserClaim: "email", RolesClaim: "roles", Roles: []string{"staff"}}, is.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	good := is.sign(t, is.key, is.claims(map[string]any{"email": "sam@example.com", "email_verified": true, "roles": []any{"manager"}}))
	p, err := o.Authenticate(req(map[string]string{"Authorization": "Bearer " + good}))
	if err != nil || p.ID != "staff:sam@example.com" || !slices.Equal(p.Roles, []string{"staff", "manager"}) {
		t.Fatal(p, err)
	}

	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	for name, tok := range map[string]string{
		"another key":       is.sign(t, other, is.claims(map[string]any{"email": "sam@example.com"})),
		"other audience":    is.sign(t, is.key, is.claims(map[string]any{"email": "sam@example.com", "aud": "else"})),
		"expired":           is.sign(t, is.key, is.claims(map[string]any{"email": "sam@example.com", "exp": time.Now().Add(-time.Hour).Unix()})),
		"email not checked": is.sign(t, is.key, is.claims(map[string]any{"email": "sam@example.com", "email_verified": false})),
		"no email":          is.sign(t, is.key, is.claims(nil)),
	} {
		if _, err := o.Authenticate(req(map[string]string{"Authorization": "Bearer " + tok})); !errors.Is(err, ErrBadCredential) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A token from another issuer is not this issuer's business.
	foreign := is.sign(t, is.key, map[string]any{"iss": "https://other.test", "aud": "agent", "sub": "x", "exp": time.Now().Add(time.Hour).Unix()})
	if _, err := o.Authenticate(req(map[string]string{"Authorization": "Bearer " + foreign})); !errors.Is(err, ErrNoCredential) {
		t.Fatal(err)
	}
}

func TestABadTokenStopsTheChain(t *testing.T) {
	is := newIssuer(t)
	o, err := NewOIDC(context.Background(), IssuerData{Name: "staff", Issuer: is.srv.URL, Audience: "agent"}, is.srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := is.sign(t, other, is.claims(nil))
	// The forged token is also the operator token, so a chain that falls
	// through would let it in.
	chain := Chain{o, OperatorToken{Token: forged}}
	if _, err := chain.Authenticate(req(map[string]string{"Authorization": "Bearer " + forged})); !errors.Is(err, ErrBadCredential) {
		t.Fatal(err)
	}
}

func TestMiddlewareSetsThePrincipalAndTheAuthorizerKeepsEachCallerToItself(t *testing.T) {
	a, err := NewAccess(AccessData{Roles: map[string][]string{"staff": {"inventory:read"}}, Users: map[string][]string{"sam": {"staff"}}})
	if err != nil {
		t.Fatal(err)
	}
	var got *Principal
	var actErr, otherErr error
	h := Middleware(Header{Name: "X-User"}, a, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = FromContext(r.Context())
		if c, ok := authn.CallerFromContext(r.Context()); !ok || c.UserID != "sam" {
			t.Errorf("caller %v", c)
		}
		actErr = Authorizer{}.CanActAsUser(r.Context(), "sam")
		otherErr = Authorizer{}.CanActAsUser(r.Context(), "alex")
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req(map[string]string{"X-User": "sam"}))
	if w.Code != 200 || got == nil || !got.Allows("inventory:read") || actErr != nil || otherErr == nil {
		t.Fatal(w.Code, got, actErr, otherErr)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req(nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
