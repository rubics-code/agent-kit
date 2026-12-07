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

// addMember answers POST /kit/channels/{id}/members {"email"}. A member or
// the admin may add a person.
func (a *Agent) addMember(w http.ResponseWriter, r *http.Request) {
	t, ok := a.channelOf(w, r)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, `send {"email": "..."}`, http.StatusBadRequest)
		return
	}
	if a.checked() {
		if _, known, err := a.access.users.Get(r.Context(), body.Email); err != nil || !known {
			http.Error(w, body.Email+" is not a user of the agent. An admin adds them in People first", http.StatusBadRequest)
			return
		}
	}
	who, _ := a.speakerOf(r)
	if err := a.threads.AddMember(r.Context(), t.ID, body.Email, who); err != nil {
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
