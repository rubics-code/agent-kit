package run

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/rubics-code/agent-kit/kit/users"
)

// Person is one user as the People page shows it.
type Person struct {
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func person(u users.User) Person {
	return Person{Email: u.Email, Name: u.Name, Role: u.Role, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
}

// ToolRights is what each role may do with one tool.
type ToolRights struct {
	Name string `json:"name"`
	// Write is true for a tool behind the approval gate.
	Write bool                  `json:"write"`
	Group string                `json:"group,omitempty"`
	Roles map[string]RoleRights `json:"roles"`
}

// RoleRights says whether a role may use a tool, and approve a request for it.
type RoleRights struct {
	Use     bool `json:"use"`
	Approve bool `json:"approve"`
}

// isAdmin is true for the admin, and on a laptop.
func (a *Agent) isAdmin(r *http.Request) bool {
	if !a.checked() {
		return true
	}
	return a.access.role(r.Context(), caller(r.Context())) == a.access.rules.Admin()
}

// people answers GET /kit/people for the admin: the users, the roles, and
// what each role may do with each tool. The rights come from the agent's
// rules, so the page cannot differ from what the agent does.
func (a *Agent) people(w http.ResponseWriter, r *http.Request) {
	if a.access == nil {
		writeJSON(w, http.StatusOK, map[string]any{"users": []Person{}, "roles": []string{}, "tools": []ToolRights{}})
		return
	}
	if !a.isAdmin(r) {
		http.Error(w, "only an admin may see the people", http.StatusForbidden)
		return
	}
	us, err := a.access.users.List(r.Context())
	if err != nil {
		http.Error(w, "the users could not be read", http.StatusInternalServerError)
		return
	}
	people := make([]Person, len(us))
	for i, u := range us {
		people[i] = person(u)
	}
	rules := a.access.rules
	tools := make([]ToolRights, 0, len(a.Tools))
	for _, t := range a.Tools {
		g := a.access.groupOf[t]
		tr := ToolRights{Name: t, Group: g, Write: a.writes[t], Roles: map[string]RoleRights{}}
		for _, role := range rules.Roles {
			use := rules.Allows(role, t, g)
			tr.Roles[role] = RoleRights{Use: use, Approve: tr.Write && (use && rules.MayApprove(role, t, g) || role == rules.Admin())}
		}
		tools = append(tools, tr)
	}
	slices.SortFunc(tools, func(x, y ToolRights) int { return strings.Compare(x.Group+"/"+x.Name, y.Group+"/"+y.Name) })
	writeJSON(w, http.StatusOK, map[string]any{"users": people, "roles": rules.Roles, "admin": rules.Admin(), "tools": tools, "you": caller(r.Context())})
}

// putPerson answers POST /kit/people {"email", "role", "name"} for the
// admin. Each field but the email is optional for a user who is there: a
// role changes the role, and a name ("" removes it) changes the display
// name. The admin's click is the decision, so it needs no other approval.
// The store keeps at least one admin.
func (a *Agent) putPerson(w http.ResponseWriter, r *http.Request) {
	if a.access == nil || !a.isAdmin(r) {
		http.Error(w, "only an admin may change the people", http.StatusForbidden)
		return
	}
	var body struct {
		Email string  `json:"email"`
		Role  string  `json:"role"`
		Name  *string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || (body.Role == "" && body.Name == nil) {
		http.Error(w, `send {"email": "...", "role": "...", "name": "..."}`, http.StatusBadRequest)
		return
	}
	var u users.User
	var err error
	if body.Role != "" {
		u, err = a.access.users.Put(r.Context(), body.Email, body.Role)
	}
	if err == nil && body.Name != nil {
		u, err = a.access.users.SetName(r.Context(), body.Email, *body.Name)
	}
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, users.ErrUnknownRole) {
			status = http.StatusUnprocessableEntity
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": person(u)})
}

// removePerson answers DELETE /kit/people/{email} for the admin.
func (a *Agent) removePerson(w http.ResponseWriter, r *http.Request) {
	if a.access == nil || !a.isAdmin(r) {
		http.Error(w, "only an admin may change the people", http.StatusForbidden)
		return
	}
	if err := a.access.users.Remove(r.Context(), r.PathValue("email")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
