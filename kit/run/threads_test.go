package run

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rubics-code/agent-kit/kit/threads"
)

func threadsAs(t *testing.T, a *Agent, hdr map[string]string) []threads.Thread {
	t.Helper()
	w := do(a.Handler, "GET", "/kit/threads", nil, hdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out struct {
		Threads []threads.Thread `json:"threads"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Threads
}

func TestEachPersonSeesTheirOwnThreadsOnEachDevice(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	owner, brewer := as(t, ft, "owner@example.com"), as(t, ft, "brewer@example.com")

	a2aAs(t, a, owner, "Write a note called Plants with the text: water.")
	ts := threadsAs(t, a, owner)
	if len(ts) != 1 || ts[0].ID != "c1" || ts[0].Title != "Write a note called Plants with the text: water." || ts[0].Kind != "chat" {
		t.Fatalf("%+v", ts)
	}
	if got := threadsAs(t, a, brewer); len(got) != 0 {
		t.Fatalf("the brewer must not see the owner's thread: %+v", got)
	}

	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range owner {
		h[k] = v
	}
	if w := do(a.Handler, "PATCH", "/kit/threads/c1", strings.NewReader(`{"title":"Plants","pinned":true}`), h); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if ts := threadsAs(t, a, owner); ts[0].Title != "Plants" || !ts[0].Pinned {
		t.Fatalf("%+v", ts)
	}
	hb := map[string]string{"Content-Type": "application/json"}
	for k, v := range brewer {
		hb[k] = v
	}
	if w := do(a.Handler, "PATCH", "/kit/threads/c1", strings.NewReader(`{"title":"Mine"}`), hb); w.Code != 404 {
		t.Fatalf("another person's rename: %d", w.Code)
	}
	if w := do(a.Handler, "GET", "/kit/threads/c1/messages", nil, brewer); w.Code != 404 {
		t.Fatalf("another person's history: %d", w.Code)
	}

	w := do(a.Handler, "GET", "/kit/threads/c1/messages", nil, owner)
	var out struct {
		Items []threads.Item `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, it := range out.Items {
		kinds = append(kinds, it.Kind)
	}
	got := strings.Join(kinds, ",")
	if !strings.HasPrefix(got, "user,tool,approval") || out.Items[1].State != "waiting" || out.Items[2].Approval["tool"] != "write_note" {
		t.Fatalf("the history: %s %+v", got, out.Items)
	}
}

func TestTheHistoryShowsADecisionAndTheToolResult(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	owner := as(t, ft, "owner@example.com")
	a2aAs(t, a, owner, "Write a note called Plants with the text: water.")
	a2aDecide(t, a, owner, pendingOne(t, a), true)
	w := do(a.Handler, "GET", "/kit/threads/c1/messages", nil, owner)
	var out struct {
		Items []threads.Item `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	var tool, ap *threads.Item
	for i := range out.Items {
		switch out.Items[i].Kind {
		case "tool":
			tool = &out.Items[i]
		case "approval":
			ap = &out.Items[i]
		}
	}
	if tool == nil || ap == nil || tool.State != "done" || ap.Decision != "approved" {
		t.Fatalf("%+v", out.Items)
	}
}
