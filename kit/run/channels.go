package run

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"

	"github.com/rubics-code/agent-kit/kit/inbox"
	"github.com/rubics-code/agent-kit/kit/threads"
	"github.com/rubics-code/agent-kit/kit/users"
)

// channelLocks lets one run at a time use a channel's session.
var channelLocks sync.Map

func lockChannel(id string) func() {
	m, _ := channelLocks.LoadOrStore(id, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// speakerOf is the person who writes: the signed-in person, or "operator"
// on a laptop.
func (a *Agent) speakerOf(r *http.Request) (email, role string) {
	if !a.checked() {
		return "operator", "admin"
	}
	email = caller(r.Context())
	return email, a.access.role(r.Context(), email)
}

// createChannel answers POST /kit/channels {"title", "purpose", "members"}.
func (a *Agent) createChannel(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title   string   `json:"title"`
		Purpose string   `json:"purpose"`
		Members []string `json:"members"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		http.Error(w, `send {"title": "...", "purpose": "...", "members": ["..."]}`, http.StatusBadRequest)
		return
	}
	who, _ := a.speakerOf(r)
	id := uuid.NewString()
	t, err := a.threads.CreateChannel(r.Context(), a.appName, id, body.Title, body.Purpose, who, body.Members)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := a.Sessions.Create(r.Context(), &session.CreateRequest{AppName: a.appName, UserID: threads.ChannelUser(id), SessionID: id}); err != nil {
		http.Error(w, "the channel's session could not be made", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"thread": t})
}

// channelOf gives a channel that the person is a member of.
func (a *Agent) channelOf(w http.ResponseWriter, r *http.Request) (threads.Thread, bool) {
	t, err := a.threads.Get(r.Context(), a.owner(r), r.PathValue("id"))
	if errors.Is(err, threads.ErrNotFound) || (err == nil && t.Kind != threads.Channel) {
		http.Error(w, "there is no such channel", http.StatusNotFound)
		return t, false
	}
	if err != nil {
		http.Error(w, "the channel could not be read", http.StatusInternalServerError)
		return t, false
	}
	return t, true
}

// postToChannel answers POST /kit/channels/{id}/messages {"text"}. The agent
// answers in the channel's session, with the writer's role, and the reply
// is the channel's history.
func (a *Agent) postToChannel(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || strings.TrimSpace(body.Text) == "" {
		http.Error(w, `send {"text": "..."}`, http.StatusBadRequest)
		return
	}
	who, role := a.speakerOf(r)
	unlock := lockChannel(t.ID)
	defer unlock()
	msg := genai.NewContentFromText(threads.SpeakerLine(who, role)+strings.TrimSpace(body.Text), genai.RoleUser)
	ctx := inbox.WithSpeaker(r.Context(), who)
	for _, err := range a.Runner.Run(ctx, threads.ChannelUser(t.ID), t.ID, msg, agent.RunConfig{}) {
		if err != nil {
			http.Error(w, "the agent failed: "+err.Error(), http.StatusBadGateway)
			return
		}
	}
	a.threadMessages(w, r)
}

// makeChannel answers POST /kit/threads/{id}/channel: the person's chat
// becomes a channel with its history, and the person is its first member.
func (a *Agent) makeChannel(w http.ResponseWriter, r *http.Request) {
	t, err := a.threads.Get(r.Context(), a.owner(r), r.PathValue("id"))
	if errors.Is(err, threads.ErrNotFound) {
		http.Error(w, "there is no such thread", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "the thread could not be read", http.StatusInternalServerError)
		return
	}
	if t.Kind != threads.Chat {
		http.Error(w, "the thread is a channel already", http.StatusBadRequest)
		return
	}
	who, role := a.speakerOf(r)
	unlock := lockChannel(t.ID)
	defer unlock()
	if err := a.moveSession(r.Context(), t, who, role); err != nil {
		http.Error(w, "the chat's history could not be moved: "+err.Error(), http.StatusInternalServerError)
		return
	}
	ch, err := a.threads.MakeChannel(r.Context(), t.UserID, t.ID)
	if err != nil {
		_ = a.Sessions.Delete(r.Context(), &session.DeleteRequest{AppName: a.appName, UserID: threads.ChannelUser(t.ID), SessionID: t.ID})
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The chat's own session is not needed now. If the delete fails, only
	// an unused copy stays.
	_ = a.Sessions.Delete(r.Context(), &session.DeleteRequest{AppName: a.appName, UserID: t.UserID, SessionID: t.ID})
	ch, _ = a.threads.Get(r.Context(), a.owner(r), ch.ID)
	writeJSON(w, http.StatusOK, map[string]any{"thread": ch})
}

// moveSession copies a chat's session to the channel's own session. The
// person's messages get the speaker line, as in a channel, so the agent and
// the other members know who wrote them.
func (a *Agent) moveSession(ctx context.Context, t threads.Thread, who, role string) error {
	got, err := a.Sessions.Get(ctx, &session.GetRequest{AppName: a.appName, UserID: t.UserID, SessionID: t.ID})
	var events []*session.Event
	state := map[string]any{}
	if err == nil {
		events = slices.Collect(got.Session.Events().All())
		for k, v := range got.Session.State().All() {
			if !strings.HasPrefix(k, "app:") && !strings.HasPrefix(k, "user:") && !strings.HasPrefix(k, "temp:") {
				state[k] = v
			}
		}
	}
	made, err := a.Sessions.Create(ctx, &session.CreateRequest{AppName: a.appName, UserID: threads.ChannelUser(t.ID), SessionID: t.ID, State: state})
	if err != nil {
		return err
	}
	line := threads.SpeakerLine(who, role)
	for _, ev := range events {
		if ev == nil || ev.Partial {
			continue
		}
		cp := *ev
		cp.Actions.StateDelta = nil
		if ev.Author == "user" && ev.Content != nil {
			c := *ev.Content
			c.Parts = make([]*genai.Part, len(ev.Content.Parts))
			for i, p := range ev.Content.Parts {
				q := *p
				if q.Text != "" && !q.Thought {
					if author, _ := threads.SplitSpeaker(q.Text); author == "" {
						q.Text = line + q.Text
					}
				}
				c.Parts[i] = &q
			}
			cp.Content = &c
		}
		if err := a.Sessions.AppendEvent(ctx, made.Session, &cp); err != nil {
			_ = a.Sessions.Delete(ctx, &session.DeleteRequest{AppName: a.appName, UserID: threads.ChannelUser(t.ID), SessionID: t.ID})
			return err
		}
	}
	return nil
}

// Candidate is a user whom a member can add to a channel.
type Candidate struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
	Role  string `json:"role,omitempty"`
}

// channelCandidates answers GET /kit/channels/{id}/candidates for a member:
// the users of the agent who are not members of the channel.
func (a *Agent) channelCandidates(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	out := []Candidate{}
	if a.access != nil {
		us, err := a.access.users.List(r.Context())
		if err != nil {
			http.Error(w, "the users could not be read", http.StatusInternalServerError)
			return
		}
		for _, u := range us {
			if !slices.Contains(t.Members, u.Email) {
				out = append(out, Candidate{Email: u.Email, Name: u.Name, Role: u.Role})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": out})
}

// addMember answers POST /kit/channels/{id}/members {"email"}. A member or
// the admin may add a person.
func (a *Agent) addMember(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
		// History false shows the new member only the messages from now.
		// Nil shows the full history.
		History *bool `json:"history"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, `send {"email": "...", "history": true}`, http.StatusBadRequest)
		return
	}
	if a.checked() {
		if _, known, err := a.access.users.Get(r.Context(), body.Email); err != nil || !known {
			http.Error(w, body.Email+" is not a user of the agent. An admin adds them in People first", http.StatusBadRequest)
			return
		}
	}
	who, _ := a.speakerOf(r)
	if err := a.threads.AddMember(r.Context(), t.ID, body.Email, who, body.History == nil || *body.History); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	t, _ = a.threads.Get(r.Context(), "", t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"thread": t})
}

// removeMember answers DELETE /kit/channels/{id}/members/{email}.
func (a *Agent) removeMember(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	if err := a.threads.RemoveMember(r.Context(), t.ID, r.PathValue("email")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Member is one member of a channel, as the members panel shows it.
type Member struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
	Role  string `json:"role,omitempty"`
	// Approves are the write tools for which the member's role approves the
	// request of another person. ApprovesAll is true for the admin.
	Approves    []string `json:"approves,omitempty"`
	ApprovesAll bool     `json:"approvesAll,omitempty"`
}

// channelMembers answers GET /kit/channels/{id}/members for a member: each
// member with the name, the role, and the requests that they may approve.
func (a *Agent) channelMembers(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	out := make([]Member, 0, len(t.Members))
	for _, email := range t.Members {
		m := Member{Email: email}
		if a.access != nil {
			if u, known, err := a.access.users.Get(r.Context(), email); err == nil && known {
				m.Name, m.Role = u.Name, u.Role
			}
			m.Approves, m.ApprovesAll = a.approvesFor(m.Role)
		}
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

// approvesFor gives the write tools for which role approves the request of
// another person: the tools whose rules name the role as an approver.
func (a *Agent) approvesFor(role string) ([]string, bool) {
	rules := a.access.rules
	if role == "" {
		return nil, false
	}
	if role == rules.Admin() {
		return nil, true
	}
	var out []string
	for _, t := range a.Tools {
		if a.writes[t] && slices.Contains(rules.Approvers(t, a.access.groupOf[t]), role) {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out, false
}

// memberLabel names a channel member for the agent, with the name and the
// role when the agent knows them.
func (a *Agent) memberLabel(ctx context.Context, email string) string {
	if a.access == nil {
		return email
	}
	u, known, err := a.access.users.Get(ctx, email)
	if err != nil || !known {
		return email
	}
	return users.Label(u)
}
