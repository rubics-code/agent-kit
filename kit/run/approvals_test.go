package run

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/inbox"
	"github.com/rubics-code/agent-kit/kit/users"
)

// inboxAgent is a team agent where a brewer may ask for write_note, and only
// an owner may approve it.
func inboxAgent(t *testing.T, n *notebook) (*Agent, *fakeTeam) {
	t.Helper()
	return inboxAgentWith(t, n, 0)
}

// inboxAgentWith is inboxAgent with a compaction threshold in tokens.
func inboxAgentWith(t *testing.T, n *notebook, compactAt int) (*Agent, *fakeTeam) {
	t.Helper()
	ft := newFakeTeam(t)
	cfg := config(t, n)
	cfg.CompactAt = compactAt
	cfg.Addr = "0.0.0.0:4141"
	cfg.Origins = nil
	cfg.HTTPClient = ft.client()
	cfg.Access = &Access{
		TeamDomain: testTeam, Audience: testAud, Admin: "greg@example.com",
		Rules: users.Rules{Roles: []string{"admin", "owner", "brewer"},
			Tools:   map[string][]string{"write_note": {"owner", "brewer"}},
			Approve: map[string][]string{"write_note": {"owner"}}},
	}
	a, _ := build(t, cfg, credentials.Environ{})
	for email, role := range map[string]string{"owner@example.com": "owner", "brewer@example.com": "brewer"} {
		if _, err := a.access.users.Put(t.Context(), email, role); err != nil {
			t.Fatal(err)
		}
	}
	return a, ft
}

func pendingOne(t *testing.T, a *Agent) inbox.Request {
	t.Helper()
	qs, err := a.inbox.List(t.Context(), time.Now().Add(-time.Hour))
	if err != nil || len(qs) != 1 {
		t.Fatalf("want one request: %v %+v", err, qs)
	}
	return qs[0]
}

type inboxList struct {
	Requests []ApprovalView `json:"requests"`
	Waiting  int            `json:"waiting"`
}

func listAs(t *testing.T, a *Agent, hdr map[string]string) inboxList {
	t.Helper()
	w := do(a.Handler, "GET", "/kit/approvals", nil, hdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var l inboxList
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func decideAs(a *Agent, hdr map[string]string, id string, approve bool) (int, string) {
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range hdr {
		h[k] = v
	}
	w := do(a.Handler, "POST", "/kit/approvals/"+id, strings.NewReader(fmt.Sprintf(`{"approve":%v}`, approve)), h)
	return w.Code, w.Body.String()
}

// a2aDecide answers a confirmation over A2A, as the console does without A2UI.
func a2aDecide(t *testing.T, a *Agent, hdr map[string]string, q inbox.Request, approve bool) string {
	t.Helper()
	part := map[string]any{"data": map[string]any{"id": q.ID, "name": "adk_request_confirmation",
		"response": map[string]any{"confirmed": approve, "payload": map[string]any{"argsHash": q.ArgsHash}}},
		"metadata": map[string]any{"adk_type": "function_response"}}
	msg := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": map[string]any{"message": map[string]any{
		"messageId": fmt.Sprintf("m-%d", time.Now().UnixNano()), "contextId": "c1", "role": "ROLE_USER", "parts": []any{part}}}}
	b, _ := json.Marshal(msg)
	h := map[string]string{"Content-Type": "application/json", "A2A-Version": "1.0"}
	for k, v := range hdr {
		h[k] = v
	}
	return do(a.Handler, "POST", "/a2a", strings.NewReader(string(b)), h).Body.String()
}

func TestABrewersRequestWaitsForAnOwnerWhoApprovesItInTheInbox(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	brewer, owner := as(t, ft, "brewer@example.com"), as(t, ft, "owner@example.com")

	reply := a2aAs(t, a, brewer, "Write a note called Plants with the text: water.")
	if !strings.Contains(reply, "adk_request_confirmation") {
		t.Fatalf("the brewer may ask: %s", reply)
	}
	q := pendingOne(t, a)
	if q.AskedBy != "brewer@example.com" || q.Tool != "write_note" || q.State != inbox.Pending || q.Summary == "" {
		t.Fatalf("%+v", q)
	}

	// The brewer may not approve it, over A2A or in the inbox.
	out := a2aDecide(t, a, brewer, q, true)
	if !strings.Contains(out, "only an owner may approve") || len(n.writes) != 0 {
		t.Fatalf("the brewer's approval must be refused: %s %v", out, n.writes)
	}
	if code, body := decideAs(a, brewer, q.ID, true); code != 403 || !strings.Contains(body, "only an owner") {
		t.Fatalf("%d %s", code, body)
	}
	if got, _ := a.inbox.Get(t.Context(), q.ID); got.State != inbox.Pending {
		t.Fatalf("the request must stay open: %+v", got)
	}

	// The brewer sees it as theirs; the owner sees it waiting for them.
	if l := listAs(t, a, brewer); len(l.Requests) != 1 || !l.Requests[0].Mine || l.Requests[0].MayApprove || l.Waiting != 0 || l.Requests[0].WaitsFor != "an owner" {
		t.Fatalf("brewer: %+v", l)
	}
	if l := listAs(t, a, owner); len(l.Requests) != 1 || l.Requests[0].Mine || !l.Requests[0].MayApprove || l.Waiting != 1 {
		t.Fatalf("owner: %+v", l)
	}

	code, body := decideAs(a, owner, q.ID, true)
	if code != 200 || len(n.writes) != 1 {
		t.Fatalf("the owner's approval: %d %s %v", code, body, n.writes)
	}
	if !strings.Contains(body, "owner@example.com decided this request in Approvals.") {
		t.Fatalf("the reply after a decision comes from code, not the model: %s", body)
	}
	got, _ := a.inbox.Get(t.Context(), q.ID)
	if got.State != inbox.Approved || got.DecidedBy != "owner@example.com" || got.Result == "" {
		t.Fatalf("%+v", got)
	}
	if code, _ := decideAs(a, owner, q.ID, true); code != 409 {
		t.Fatalf("a second decision: %d", code)
	}
	if l := listAs(t, a, owner); l.Waiting != 0 {
		t.Fatalf("nothing waits now: %+v", l)
	}
}

func TestThePersonWhoAskedMayWithdrawTheRequest(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	brewer := as(t, ft, "brewer@example.com")
	a2aAs(t, a, brewer, "Write a note called Plants with the text: water.")
	q := pendingOne(t, a)
	code, body := decideAs(a, brewer, q.ID, false)
	if code != 200 || !strings.Contains(body, "decided this request in Approvals. Not done") {
		t.Fatalf("%d %s", code, body)
	}
	if qs, _ := a.inbox.List(t.Context(), time.Now().Add(-time.Hour)); len(qs) != 1 {
		t.Fatalf("a rejection must not make a new request: %+v", qs)
	}
	if got, _ := a.inbox.Get(t.Context(), q.ID); got.State != inbox.Rejected || len(n.writes) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAnOwnersOwnRequestNeedsNoOtherPerson(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	owner := as(t, ft, "owner@example.com")
	a2aAs(t, a, owner, "Write a note called Plants with the text: water.")
	q := pendingOne(t, a)
	a2aDecide(t, a, owner, q, true)
	if got, _ := a.inbox.Get(t.Context(), q.ID); got.State != inbox.Approved || got.DecidedBy != "owner@example.com" || len(n.writes) != 1 {
		t.Fatalf("%+v %v", got, n.writes)
	}
}

func TestARequestExpires(t *testing.T) {
	n := &notebook{}
	cfg := config(t, n)
	cfg.ApprovalTTL = time.Millisecond
	a, _ := build(t, cfg, credentials.Environ{})
	a2aAs(t, a, nil, "Write a note called Plants with the text: water.")
	q := pendingOne(t, a)
	time.Sleep(5 * time.Millisecond)
	listAs(t, a, nil)
	got, _ := a.inbox.Get(t.Context(), q.ID)
	if got.State != inbox.Expired || !strings.Contains(got.Reason, "expired") || len(n.writes) != 0 {
		t.Fatalf("%+v", got)
	}
	if code, _ := decideAs(a, nil, q.ID, true); code != 409 {
		t.Fatalf("an expired request: %d", code)
	}
}
