package run

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"google.golang.org/adk/v2/session"

	"github.com/rubics-code/agent-kit/kit/threads"
)

// owner is the user whose threads the request may see: the signed-in
// person, or "" (every thread) on a laptop.
func (a *Agent) owner(r *http.Request) string {
	if !a.checked() {
		return ""
	}
	return caller(r.Context())
}

// listThreads answers GET /kit/threads: the person's threads, pinned first.
func (a *Agent) listThreads(w http.ResponseWriter, r *http.Request) {
	if a.checked() && caller(r.Context()) == "" {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	ts, err := a.threads.List(r.Context(), a.owner(r))
	if err != nil {
		http.Error(w, "the threads could not be read", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": ts})
}

// changeThread answers PATCH /kit/threads/{id} with {"title"}, {"pinned"},
// or a channel's {"purpose"}. Each member of a channel may change it.
func (a *Agent) changeThread(w http.ResponseWriter, r *http.Request) {
	var c threads.Change
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&c); err != nil {
		http.Error(w, `send {"title": "..."}, {"pinned": true} or {"purpose": "..."}`, http.StatusBadRequest)
		return
	}
	t, err := a.threads.Update(r.Context(), a.owner(r), r.PathValue("id"), c)
	switch {
	case errors.Is(err, threads.ErrNotFound):
		http.Error(w, "there is no such thread", http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"thread": t})
	}
}

// threadMessages answers GET /kit/threads/{id}/messages: the history of a
// thread from the agent's session, as console items.
func (a *Agent) threadMessages(w http.ResponseWriter, r *http.Request) {
	t, err := a.threads.Get(r.Context(), a.owner(r), r.PathValue("id"))
	if errors.Is(err, threads.ErrNotFound) {
		http.Error(w, "there is no such thread", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "the thread could not be read", http.StatusInternalServerError)
		return
	}
	got, err := a.Sessions.Get(r.Context(), &session.GetRequest{AppName: a.appName, UserID: t.UserID, SessionID: t.ID})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"thread": t, "items": []threads.Item{}})
		return
	}
	items := threads.Items(got.Session.Events().All())
	if t.SeesFrom != nil {
		// A member who joined later sees only the messages from then.
		from := t.SeesFrom.UnixMilli()
		items = slices.DeleteFunc(items, func(it threads.Item) bool { return it.At < from })
	}
	writeJSON(w, http.StatusOK, map[string]any{"thread": t, "items": items})
}
