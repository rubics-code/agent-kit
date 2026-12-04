package run

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rubics-code/agent-kit/kit/audit"
	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/identity"
	"github.com/rubics-code/agent-kit/kit/policy"
)

var (
	readerToken = strings.Repeat("r", 40)
	writerToken = strings.Repeat("w", 40)
)

// teamConfig is an agent for a team: it listens on all addresses, and its
// policy gives the reader token only agent:read, and the writer token
// agent:* (writerRoles replaces the writer's roles).
func teamConfig(t *testing.T, n *notebook, db string, writerRoles ...string) Config {
	if len(writerRoles) == 0 {
		writerRoles = []string{"writer"}
	}
	acc, err := identity.NewAccess(identity.AccessData{
		Roles: map[string][]string{"reader": {"agent:read"}, "writer": {"agent:*"}},
		Tokens: []identity.TokenData{
			{Name: "reader", SHA256: identity.HashToken(readerToken), Roles: []string{"reader"}},
			{Name: "writer", SHA256: identity.HashToken(writerToken), Roles: writerRoles},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config(t, n)
	cfg.Addr = "0.0.0.0:4141"
	cfg.DB = db
	cfg.Policy = &policy.Policy{Agent: "Example", Operator: "Sam", Access: acc}
	return cfg
}

func a2aWithToken(t *testing.T, a *Agent, token, parts string) map[string]any {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m-%d","contextId":"c1","role":"ROLE_USER","parts":%s}}}`, time.Now().UnixNano(), parts)
	w := do(a.Handler, "POST", "/a2a", strings.NewReader(body), map[string]string{
		"Content-Type": "application/json", "A2A-Version": "1.0", "Host": "agent.example.test", "Authorization": "Bearer " + token,
	})
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func textPart(s string) string { return fmt.Sprintf(`[{"text":%q}]`, s) }

// confirmation finds the adk_request_confirmation call in an A2A answer.
func confirmation(v any) (id string, payload any, ok bool) {
	switch x := v.(type) {
	case map[string]any:
		if x["name"] == "adk_request_confirmation" {
			if args, isMap := x["args"].(map[string]any); isMap {
				tc, _ := args["toolConfirmation"].(map[string]any)
				id, _ = x["id"].(string)
				return id, tc["payload"], true
			}
		}
		for _, e := range x {
			if id, p, ok := confirmation(e); ok {
				return id, p, true
			}
		}
	case []any:
		for _, e := range x {
			if id, p, ok := confirmation(e); ok {
				return id, p, true
			}
		}
	}
	return "", nil, false
}

func approvePart(t *testing.T, id string, payload any) string {
	b, err := json.Marshal([]any{map[string]any{
		"data":     map[string]any{"id": id, "name": "adk_request_confirmation", "response": map[string]any{"confirmed": true, "payload": payload}},
		"metadata": map[string]any{"adk_type": "function_response"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func auditOf(t *testing.T, a *Agent) []audit.Entry {
	t.Helper()
	got, err := a.Kit.Audit.List(t.Context(), audit.Query{Tool: "write_note"})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

const writeMsg = "Write a note called Plants with the text: water on Friday."

func TestAUserWithoutTheScopeCannotWrite(t *testing.T) {
	n := &notebook{}
	a, _ := build(t, teamConfig(t, n, filepath.Join(t.TempDir(), "a.db")), credentials.Environ{})
	out := a2aWithToken(t, a, readerToken, textPart(writeMsg))
	b, _ := json.Marshal(out)
	if !strings.Contains(string(b), "Not allowed") || !strings.Contains(string(b), "agent:write") || len(n.writes) != 0 {
		t.Fatalf("writes %v\n%s", n.writes, b)
	}
	if _, _, asked := confirmation(out); asked {
		t.Fatal("a refused call must not ask for an approval")
	}
	got := auditOf(t, a)
	if len(got) != 1 || got[0].Outcome != audit.Denied || got[0].UserID != "token:reader" || got[0].ArgsHash == "" {
		t.Fatalf("%+v", got)
	}
}

func TestAUserWithTheScopeWritesAfterTheyApprove(t *testing.T) {
	n := &notebook{}
	a, _ := build(t, teamConfig(t, n, filepath.Join(t.TempDir(), "a.db")), credentials.Environ{})
	id, payload, ok := confirmation(a2aWithToken(t, a, writerToken, textPart(writeMsg)))
	if !ok || len(n.writes) != 0 {
		t.Fatal("the write must wait for an approval")
	}
	a2aWithToken(t, a, writerToken, approvePart(t, id, payload))
	if len(n.writes) != 1 {
		t.Fatalf("writes %v", n.writes)
	}
	got := auditOf(t, a)
	if len(got) != 2 || got[1].Outcome != audit.ApprovalRequested || got[0].Outcome != audit.Done || got[0].Approver != "token:writer" {
		t.Fatalf("%+v", got)
	}
}

func TestAnApproverWhoLostTheScopeCannotApprove(t *testing.T) {
	n := &notebook{}
	db := filepath.Join(t.TempDir(), "a.db")
	a, _ := build(t, teamConfig(t, n, db), credentials.Environ{})
	id, payload, ok := confirmation(a2aWithToken(t, a, writerToken, textPart(writeMsg)))
	if !ok {
		t.Fatal("no approval")
	}
	_ = a.Close()
	// A person removes the write role before the approval comes back.
	b, _ := build(t, teamConfig(t, n, db, "reader"), credentials.Environ{})
	out := a2aWithToken(t, b, writerToken, approvePart(t, id, payload))
	raw, _ := json.Marshal(out)
	if len(n.writes) != 0 || !strings.Contains(string(raw), "the person who answered the approval does not hold") {
		t.Fatalf("writes %v\n%s", n.writes, raw)
	}
	if got := auditOf(t, b); got[0].Outcome != audit.Denied {
		t.Fatalf("%+v", got)
	}
}

func TestACallerSeesItselfAndActsOnlyAsItself(t *testing.T) {
	a, _ := build(t, teamConfig(t, &notebook{}, filepath.Join(t.TempDir(), "a.db")), credentials.Environ{})
	hdr := map[string]string{"Host": "agent.example.test", "Authorization": "Bearer " + readerToken}
	w := do(a.Handler, "GET", "/kit/whoami", nil, hdr)
	var p identity.Principal
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.ID != "token:reader" || p.Kind != identity.Service || p.Allows("agent:write") || !p.Allows("agent:read") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "GET", "/api/apps/example/users/token:reader/sessions", nil, hdr); w.Code != 200 {
		t.Fatalf("own sessions: %d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "GET", "/api/apps/example/users/token:writer/sessions", nil, hdr); w.Code != 403 {
		t.Fatalf("another user's sessions: %d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "GET", "/kit/whoami", nil, map[string]string{"Host": "agent.example.test", "Authorization": "Bearer nope"}); w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestTheLocalOperatorHoldsEveryScope(t *testing.T) {
	a, _ := build(t, config(t, &notebook{}), credentials.Environ{})
	w := do(a.Handler, "GET", "/kit/whoami", nil, nil)
	var p identity.Principal
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || !p.Local || !p.Allows("anything:write") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// a2aAccess sends A2A parts as a Cloudflare Access user.
func a2aAccess(t *testing.T, a *Agent, hdr map[string]string, parts string) map[string]any {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m-%d","contextId":"c1","role":"ROLE_USER","parts":%s}}}`, time.Now().UnixNano(), parts)
	h := map[string]string{"Content-Type": "application/json", "A2A-Version": "1.0"}
	for k, v := range hdr {
		h[k] = v
	}
	w := do(a.Handler, "POST", "/a2a", strings.NewReader(body), h)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAnAccessUserHasAPrincipalWithTheScopesOfTheirRole(t *testing.T) {
	a, ft := teamAgent(t, &notebook{})
	w := do(a.Handler, "GET", "/kit/whoami", nil, as(t, ft, "owner@example.com"))
	var p identity.Principal
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.ID != "owner@example.com" || p.Source != "cloudflare-access" ||
		p.Kind != identity.Person || !p.Allows("agent:write") || p.Local {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAnAccessUserWhoseRoleChangedCannotFinishAnApproval(t *testing.T) {
	n := &notebook{}
	a, ft := teamAgent(t, n)
	owner := as(t, ft, "owner@example.com")
	id, payload, ok := confirmation(a2aAccess(t, a, owner, textPart(writeMsg)))
	if !ok || len(n.writes) != 0 {
		t.Fatal("the owner's write must wait for an approval")
	}
	// An admin makes the owner a brewer before the approval comes back.
	if _, err := a.access.users.Put(t.Context(), "owner@example.com", "brewer"); err != nil {
		t.Fatal(err)
	}
	// The A2A check refuses the answer before it reaches the session.
	hdr := as(t, ft, "owner@example.com")
	hdr["Content-Type"], hdr["A2A-Version"] = "application/json", "1.0"
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"SendMessage","params":{"message":{"messageId":"m-x","contextId":"c1","role":"ROLE_USER","parts":%s}}}`, approvePart(t, id, payload))
	do(a.Handler, "POST", "/a2a", strings.NewReader(body), hdr)
	if len(n.writes) != 0 {
		t.Fatalf("writes %v", n.writes)
	}
	for _, e := range auditOf(t, a) {
		if e.Outcome == audit.Done {
			t.Fatalf("%+v", e)
		}
	}
}

// The inbox checks the approver's role before the run. The scope guard
// checks it again when the tool runs, so a role that changed between the two
// checks counts. decide here skips the first check, as a change in between
// would.
func TestTheGuardChecksTheApproversRoleWhenTheToolRuns(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	a2aAccess(t, a, as(t, ft, "brewer@example.com"), textPart(writeMsg))
	q := pendingOne(t, a)
	other := &identity.Principal{ID: "brewer@example.com", Kind: identity.Person, Roles: []string{"brewer"}, Scopes: a.access.scopesOf["brewer"]}
	if _, err := a.access.users.Put(t.Context(), "brewer2@example.com", "brewer"); err != nil {
		t.Fatal(err)
	}
	other.ID = "brewer2@example.com"
	ctx := identity.WithPrincipal(t.Context(), other)
	if _, err := a.decide(ctx, q, true, other.ID, ""); err != nil {
		t.Fatal(err)
	}
	got := auditOf(t, a)
	if len(n.writes) != 0 || got[0].Outcome != audit.Denied || !strings.Contains(got[0].Detail, "may not approve") {
		t.Fatalf("writes %v\n%+v", n.writes, got)
	}
}

func TestWithoutRolesOnlyTheAskerDecidesInTheInbox(t *testing.T) {
	n := &notebook{}
	a, _ := build(t, teamConfig(t, n, filepath.Join(t.TempDir(), "a.db")), credentials.Environ{})
	if _, _, ok := confirmation(a2aWithToken(t, a, writerToken, textPart(writeMsg))); !ok {
		t.Fatal("no approval")
	}
	q := pendingOne(t, a)
	reader := map[string]string{"Host": "agent.example.test", "Authorization": "Bearer " + readerToken}
	if code, _ := decideAs(a, reader, q.ID, true); code != 403 || len(n.writes) != 0 {
		t.Fatalf("%d %v", code, n.writes)
	}
	writer := map[string]string{"Host": "agent.example.test", "Authorization": "Bearer " + writerToken}
	if code, body := decideAs(a, writer, q.ID, true); code != 200 || len(n.writes) != 1 {
		t.Fatalf("%d %s %v", code, body, n.writes)
	}
}
