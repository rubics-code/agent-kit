package run

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/session"

	"github.com/rubics-code/agent-kit/kit/inbox"
	"github.com/rubics-code/agent-kit/kit/threads"
)

func jsonAs(hdr map[string]string) map[string]string {
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range hdr {
		h[k] = v
	}
	return h
}

func newChannel(t *testing.T, a *Agent, hdr map[string]string, body string) threads.Thread {
	t.Helper()
	w := do(a.Handler, "POST", "/kit/channels", strings.NewReader(body), jsonAs(hdr))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out struct {
		Thread threads.Thread `json:"thread"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out.Thread
}

func post(t *testing.T, a *Agent, hdr map[string]string, id, text string) (int, []threads.Item) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"text": text})
	w := do(a.Handler, "POST", "/kit/channels/"+id+"/messages", strings.NewReader(string(b)), jsonAs(hdr))
	var out struct {
		Items []threads.Item `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out.Items
}

func TestAChannelIsSharedByItsMembersOnly(t *testing.T) {
	a, ft := inboxAgent(t, &notebook{})
	owner, brewer, admin := as(t, ft, "owner@example.com"), as(t, ft, "brewer@example.com"), as(t, ft, "greg@example.com")
	ch := newChannel(t, a, owner, `{"title":"New beers","members":["brewer@example.com"]}`)
	if ch.Kind != threads.Channel || ch.Title != "New beers" || strings.Join(ch.Members, ",") != "brewer@example.com,owner@example.com" {
		t.Fatalf("%+v", ch)
	}
	for who, hdr := range map[string]map[string]string{"owner": owner, "brewer": brewer} {
		if ts := threadsAs(t, a, hdr); len(ts) != 1 || ts[0].ID != ch.ID {
			t.Fatalf("%s: %+v", who, ts)
		}
	}
	if ts := threadsAs(t, a, admin); len(ts) != 0 {
		t.Fatalf("a person who is not a member must not see the channel: %+v", ts)
	}
	if code, _ := post(t, a, admin, ch.ID, "hello"); code != 404 {
		t.Fatalf("a post from a person who is not a member: %d", code)
	}
	if w := do(a.Handler, "POST", "/kit/channels/"+ch.ID+"/members", strings.NewReader(`{"email":"stranger@example.com"}`), jsonAs(owner)); w.Code != 400 {
		t.Fatalf("a person who is not a user: %d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "POST", "/kit/channels/"+ch.ID+"/members", strings.NewReader(`{"email":"greg@example.com"}`), jsonAs(owner)); w.Code != 200 {
		t.Fatalf("add a member: %d %s", w.Code, w.Body)
	}
	if ts := threadsAs(t, a, admin); len(ts) != 1 {
		t.Fatalf("a new member sees the channel: %+v", ts)
	}
}

func TestInAChannelTheAgentUsesTheRoleOfTheWriter(t *testing.T) {
	n := &notebook{}
	a, ft := teamAgent(t, n) // write_note: owner only
	owner, brewer := as(t, ft, "owner@example.com"), as(t, ft, "brewer@example.com")
	ch := newChannel(t, a, owner, `{"title":"Notes","members":["brewer@example.com"]}`)

	code, items := post(t, a, brewer, ch.ID, "Write a note called Plants with the text: water.")
	if code != 200 || len(n.writes) != 0 {
		t.Fatalf("%d %v", code, n.writes)
	}
	for _, it := range items {
		if it.Kind == "approval" {
			t.Fatalf("the brewer may not use write_note, also in a channel: %+v", items)
		}
	}
	if items[0].Author != "brewer@example.com" || items[0].Text != "Write a note called Plants with the text: water." {
		t.Fatalf("the author of a message: %+v", items[0])
	}
	_, items = post(t, a, owner, ch.ID, "Write a note called Plants with the text: water.")
	var asked bool
	for _, it := range items {
		asked = asked || it.Kind == "approval"
	}
	if !asked {
		t.Fatalf("the owner may use write_note in the channel: %+v", items)
	}
}

func TestABrewersRequestInAChannelWaitsForAnOwner(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgent(t, n)
	owner, brewer := as(t, ft, "owner@example.com"), as(t, ft, "brewer@example.com")
	ch := newChannel(t, a, owner, `{"title":"New beers","members":["brewer@example.com"]}`)
	post(t, a, brewer, ch.ID, "Write a note called Plants with the text: water.")
	qs, _ := a.inbox.List(t.Context(), time.Now().Add(-time.Hour))
	if len(qs) != 1 || qs[0].AskedBy != "brewer@example.com" || qs[0].RunUser() != threads.ChannelUser(ch.ID) {
		t.Fatalf("%+v", qs)
	}
	if code, _ := decideAs(a, brewer, qs[0].ID, true); code != 403 {
		t.Fatalf("the brewer's own approval: %d", code)
	}
	if code, body := decideAs(a, owner, qs[0].ID, true); code != 200 || len(n.writes) != 1 {
		t.Fatalf("the owner's approval: %d %s %v", code, body, n.writes)
	}
	got, _ := a.inbox.Get(t.Context(), qs[0].ID)
	if got.State != inbox.Approved || got.DecidedBy != "owner@example.com" {
		t.Fatalf("%+v", got)
	}
}

// A channel runs for months. Its older messages become a summary, but a
// request that waits for an owner still works, and the console still shows
// each message.
func TestALongChannelKeepsAWaitingRequest(t *testing.T) {
	n := &notebook{}
	a, ft := inboxAgentWith(t, n, 50) // the fake model reports 100 prompt tokens
	owner, brewer := as(t, ft, "owner@example.com"), as(t, ft, "brewer@example.com")
	ch := newChannel(t, a, owner, `{"title":"New beers","members":["brewer@example.com"]}`)
	post(t, a, brewer, ch.ID, "Write a note called Plants with the text: water.")
	var items []threads.Item
	for i := range 8 {
		var code int
		code, items = post(t, a, owner, ch.ID, fmt.Sprintf("hello %d", i))
		if code != 200 {
			t.Fatalf("post %d: %d", i, code)
		}
	}
	s, err := a.Sessions.Get(t.Context(), &session.GetRequest{AppName: a.appName, UserID: threads.ChannelUser(ch.ID), SessionID: ch.ID})
	if err != nil {
		t.Fatal(err)
	}
	var summaries int
	for ev := range s.Session.Events().All() {
		if c := ev.Actions.Compaction; c != nil {
			summaries++
			if c.CompactedContent == nil || len(c.CompactedContent.Parts) == 0 || c.CompactedContent.Parts[0].Text != "Summary of the earlier messages." {
				t.Fatalf("the summary must come from the team summarizer: %+v", c.CompactedContent)
			}
		}
	}
	if summaries == 0 {
		t.Fatal("a long channel must have a summary of its older messages")
	}
	var users int
	for _, it := range items {
		if it.Kind == "user" {
			users++
		}
		if it.Kind == "agent" && strings.Contains(it.Text, "Summary of the earlier messages") {
			t.Fatalf("the console must not show the summary as a message: %+v", it)
		}
	}
	if users != 9 {
		t.Fatalf("the console shows each message of the channel, got %d: %+v", users, items)
	}
	q := pendingOne(t, a)
	if code, body := decideAs(a, owner, q.ID, true); code != 200 || len(n.writes) != 1 {
		t.Fatalf("the owner's approval after the summary: %d %s %v", code, body, n.writes)
	}
}
