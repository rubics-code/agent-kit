package run

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rubics-code/agent-kit/kit/access"
	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/users"
)

const (
	testTeam = "example.cloudflareaccess.com"
	testAud  = "aud-123"
)

// fakeTeam signs Access tokens and serves the team's keys. The agent's HTTP
// client sends each call to it, so no call leaves this machine.
type fakeTeam struct {
	key *rsa.PrivateKey
	srv *httptest.Server
}

func newFakeTeam(t *testing.T) *fakeTeam {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ft := &fakeTeam{key: k}
	ft.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cdn-cgi/access/certs" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA",
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
		}}})
	}))
	t.Cleanup(ft.srv.Close)
	return ft
}

// client sends every request to the fake team.
func (ft *fakeTeam) client() *http.Client {
	u, _ := url.Parse(ft.srv.URL)
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (ft *fakeTeam) token(t *testing.T, email string) string {
	t.Helper()
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	head := enc(map[string]any{"alg": "RS256", "kid": "k1"}) + "." + enc(map[string]any{
		"iss": "https://" + testTeam, "aud": []string{testAud}, "email": email,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	})
	sum := sha256.Sum256([]byte(head))
	sig, err := rsa.SignPKCS1v15(rand.Reader, ft.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return head + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func teamAgent(t *testing.T, n *notebook) (*Agent, *fakeTeam) {
	t.Helper()
	ft := newFakeTeam(t)
	cfg := config(t, n)
	cfg.Addr = "0.0.0.0:4141"
	cfg.Origins = nil
	cfg.HTTPClient = ft.client()
	cfg.Access = &Access{
		TeamDomain: testTeam, Audience: testAud, Admin: "Greg@Example.com",
		Rules: users.Rules{Roles: []string{"admin", "owner", "brewer"}, Tools: map[string][]string{"write_note": {"owner"}}},
	}
	a, _ := build(t, cfg, credentials.Environ{})
	for email, role := range map[string]string{"owner@example.com": "owner", "brewer@example.com": "brewer"} {
		if _, err := a.access.users.Put(t.Context(), email, role); err != nil {
			t.Fatal(err)
		}
	}
	return a, ft
}

func as(t *testing.T, ft *fakeTeam, email string) map[string]string {
	return map[string]string{access.Header: ft.token(t, email), "Host": "agent.example.com"}
}

func toolsOf(t *testing.T, a *Agent, hdr map[string]string) (string, []string) {
	t.Helper()
	w := do(a.Handler, "GET", "/kit/info", nil, hdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var info struct {
		Role  string   `json:"role"`
		Tools []string `json:"tools"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	return info.Role, info.Tools
}

func TestAccessRefusesARequestWithNoValidToken(t *testing.T) {
	a, ft := teamAgent(t, &notebook{})
	if w := do(a.Handler, "GET", "/kit/info", nil, map[string]string{"Host": "agent.example.com"}); w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
	tok := ft.token(t, "greg@example.com")
	bad := tok[:len(tok)-4] + "AAAA"
	if w := do(a.Handler, "GET", "/kit/info", nil, map[string]string{access.Header: bad, "Host": "agent.example.com"}); w.Code != 401 {
		t.Fatalf("bad signature: %d", w.Code)
	}
	if w := do(a.Handler, "GET", "/kit/info", nil, map[string]string{"Cf-Access-Authenticated-User-Email": "greg@example.com", "Host": "agent.example.com"}); w.Code != 401 {
		t.Fatalf("the plain email header must not be trusted: %d", w.Code)
	}
}

func TestAccessGives403ToAPersonWhoIsNotAUser(t *testing.T) {
	a, ft := teamAgent(t, &notebook{})
	w := do(a.Handler, "GET", "/kit/info", nil, as(t, ft, "stranger@example.com"))
	if w.Code != 403 || !strings.Contains(w.Body.String(), "ask an admin") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAccessShowsEachRoleOnlyItsTools(t *testing.T) {
	a, ft := teamAgent(t, &notebook{})
	role, tools := toolsOf(t, a, as(t, ft, "greg@example.com"))
	if role != "admin" || !slices.Contains(tools, "write_note") || !slices.Contains(tools, users.PutTool) {
		t.Fatalf("admin: %s %v", role, tools)
	}
	role, tools = toolsOf(t, a, as(t, ft, "owner@example.com"))
	if role != "owner" || !slices.Contains(tools, "write_note") || slices.Contains(tools, users.PutTool) {
		t.Fatalf("owner: %s %v", role, tools)
	}
	role, tools = toolsOf(t, a, as(t, ft, "brewer@example.com"))
	if role != "brewer" || slices.Contains(tools, "write_note") || !slices.Contains(tools, "put_dashboard_card") {
		t.Fatalf("brewer: %s %v", role, tools)
	}
}

func a2aAs(t *testing.T, a *Agent, hdr map[string]string, text string) string {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m-%d","contextId":"c1","role":"ROLE_USER","parts":[{"text":%q}]}}}`, time.Now().UnixNano(), text)
	h := map[string]string{"Content-Type": "application/json", "A2A-Version": "1.0"}
	for k, v := range hdr {
		h[k] = v
	}
	w := do(a.Handler, "POST", "/a2a", strings.NewReader(body), h)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return w.Body.String()
}

func TestAccessARoleCannotUseAToolOfAnotherRole(t *testing.T) {
	n := &notebook{}
	a, ft := teamAgent(t, n)
	reply := a2aAs(t, a, as(t, ft, "brewer@example.com"), "Write a note called Plants with the text: water.")
	if strings.Contains(reply, "adk_request_confirmation") || len(n.writes) != 0 {
		t.Fatalf("the brewer got an approval for write_note: writes=%v\n%s", n.writes, reply)
	}
	reply = a2aAs(t, a, as(t, ft, "owner@example.com"), "Write a note called Plants with the text: water.")
	if !strings.Contains(reply, "adk_request_confirmation") {
		t.Fatalf("the owner must get the approval for write_note:\n%s", reply)
	}
}

func TestAccessAUserCannotReadTheSessionsOfAnotherUser(t *testing.T) {
	a, ft := teamAgent(t, &notebook{})
	path := "/api/apps/" + a.appName + "/users/owner@example.com/sessions"
	if w := do(a.Handler, "GET", path, nil, as(t, ft, "brewer@example.com")); w.Code != 403 {
		t.Fatalf("another user's sessions: %d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "GET", path, nil, as(t, ft, "owner@example.com")); w.Code != 200 {
		t.Fatalf("the owner's own sessions: %d %s", w.Code, w.Body)
	}
}

func TestAccessNeedsAnAdmin(t *testing.T) {
	ft := newFakeTeam(t)
	cfg := config(t, &notebook{})
	cfg.Addr = "0.0.0.0:4141"
	cfg.HTTPClient = ft.client()
	cfg.Access = &Access{TeamDomain: testTeam, Audience: testAud, Rules: users.Rules{Roles: []string{"admin"}}}
	if _, err := Build(t.Context(), cfg, credentials.Environ{}, &strings.Builder{}); err == nil || !strings.Contains(err.Error(), "EXAMPLE_ADMIN_EMAIL") {
		t.Fatalf("an agent with no admin must not start: %v", err)
	}
	a, _ := build(t, cfg, credentials.Environ{"EXAMPLE_ADMIN_EMAIL": "greg@example.com"})
	if u, ok, _ := a.access.users.Get(t.Context(), "greg@example.com"); !ok || u.Role != "admin" {
		t.Fatalf("the admin from the environment: %v %v", u, ok)
	}
}

func TestAccessOnALaptopKeepsEveryTool(t *testing.T) {
	cfg := config(t, &notebook{})
	cfg.Access = &Access{TeamDomain: testTeam, Audience: testAud, Rules: users.Rules{Roles: []string{"admin", "brewer"}}}
	a, _ := build(t, cfg, credentials.Environ{})
	_, tools := toolsOf(t, a, nil)
	if !slices.Contains(tools, "write_note") {
		t.Fatalf("on loopback, every tool stays: %v", tools)
	}
}
