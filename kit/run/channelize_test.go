package run

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rubics-code/agent-kit/kit/threads"
)

func historyAs(t *testing.T, a *Agent, hdr map[string]string, id string) (threads.Thread, []threads.Item) {
	t.Helper()
	w := do(a.Handler, "GET", "/kit/threads/"+id+"/messages", nil, hdr)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out struct {
		Thread threads.Thread `json:"thread"`
		Items  []threads.Item `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Thread, out.Items
}

func texts(items []threads.Item) string {
	var out []string
	for _, it := range items {
		if it.Kind == "user" {
			out = append(out, it.Author+":"+it.Text)
		}
	}
	return strings.Join(out, " | ")
}

func TestAPinnedChatBecomesAChannelWithItsHistory(t *testing.T) {
	m := &seenModel{}
	a, ft := inboxAgentWith(t, &notebook{}, func(c *Config) { c.LLM = m })
	owner, brewer, admin := as(t, ft, "owner@example.com"), as(t, ft, "brewer@example.com"), as(t, ft, "greg@example.com")
	a2aAs(t, a, owner, "hello, the cold room is at 3 degrees")

	if w := do(a.Handler, "POST", "/kit/threads/c1/channel", nil, brewer); w.Code != 404 {
		t.Fatalf("another person's chat: %d", w.Code)
	}
	w := do(a.Handler, "POST", "/kit/threads/c1/channel", nil, owner)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	ts := threadsAs(t, a, owner)
	if len(ts) != 1 || ts[0].Kind != threads.Channel || ts[0].ID != "c1" || strings.Join(ts[0].Members, ",") != "owner@example.com" {
		t.Fatalf("the chat is a channel with its owner: %+v", ts)
	}
	if w := do(a.Handler, "POST", "/kit/threads/c1/channel", nil, owner); w.Code != 400 {
		t.Fatalf("a channel cannot become a channel again: %d", w.Code)
	}
	_, items := historyAs(t, a, owner, "c1")
	if got := texts(items); got != "owner@example.com:hello, the cold room is at 3 degrees" {
		t.Fatalf("the history comes with the channel, with its author: %s", got)
	}

	// The candidates are the users who are not members.
	w = do(a.Handler, "GET", "/kit/channels/c1/candidates", nil, owner)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "brewer@example.com") || strings.Contains(w.Body.String(), "owner@example.com") {
		t.Fatalf("candidates: %d %s", w.Code, w.Body)
	}

	// The brewer joins with the new messages only; the admin with all.
	if w := do(a.Handler, "POST", "/kit/channels/c1/members", strings.NewReader(`{"email":"brewer@example.com","history":false}`), jsonAs(owner)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "POST", "/kit/channels/c1/members", strings.NewReader(`{"email":"greg@example.com","history":true}`), jsonAs(owner)); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	time.Sleep(5 * time.Millisecond)
	if code, _ := post(t, a, brewer, "c1", "hello from the brewer"); code != 200 {
		t.Fatalf("the brewer posts: %d", code)
	}
	if !strings.Contains(m.last(), "brewer@example.com (brewer) joined on") {
		t.Fatalf("the agent knows who joined late:\n%s", m.last())
	}
	th, items := historyAs(t, a, brewer, "c1")
	if th.SeesFrom == nil || strings.Contains(texts(items), "cold room") || !strings.Contains(texts(items), "hello from the brewer") {
		t.Fatalf("the brewer sees only the new messages: %+v %s", th.SeesFrom, texts(items))
	}
	th, items = historyAs(t, a, admin, "c1")
	if th.SeesFrom != nil || !strings.Contains(texts(items), "cold room") {
		t.Fatalf("the admin sees the full history: %s", texts(items))
	}
}

func TestADreamWritesThePurposeAndKeepsACorrection(t *testing.T) {
	m := &seenModel{}
	a, ft := inboxAgentWith(t, &notebook{}, func(c *Config) { c.LLM = m })
	owner := as(t, ft, "owner@example.com")
	ch := newChannel(t, a, owner, `{"title":"cold-room"}`)
	post(t, a, owner, ch.ID, "hello, count the kegs")

	w := do(a.Handler, "POST", "/kit/channels/"+ch.ID+"/dream", nil, owner)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"purpose":"The team uses this channel to talk with the dev agent.","purposeBy":"agent"`) {
		t.Fatalf("the dream writes the purpose: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(m.last(), threads.DreamLead) || !strings.Contains(m.last(), "owner@example.com: hello, count the kegs") {
		t.Fatalf("the dream reads the channel:\n%s", m.last())
	}
	if ts, _ := a.threads.ToDream(context.Background()); len(ts) != 0 {
		t.Fatalf("a channel with no change since the dream: %+v", ts)
	}

	// A person corrects the purpose. The next dream starts from it.
	if w := do(a.Handler, "PATCH", "/kit/threads/"+ch.ID, strings.NewReader(`{"purpose":"Count the kegs in the cold room."}`), jsonAs(owner)); w.Code != 200 || !strings.Contains(w.Body.String(), `"purposeBy":"owner@example.com"`) {
		t.Fatalf("a correction: %d %s", w.Code, w.Body)
	}
	time.Sleep(5 * time.Millisecond)
	post(t, a, owner, ch.ID, "hello again")
	a.Dream(context.Background())
	if !strings.Contains(m.last(), `written by a person on the team: "Count the kegs in the cold room."`) {
		t.Fatalf("the dream keeps the correction:\n%s", m.last())
	}
}
