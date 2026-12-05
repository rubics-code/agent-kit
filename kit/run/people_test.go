package run

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rubics-code/agent-kit/kit/credentials"
)

func TestTheAdminSeesThePeopleAndWhatEachRoleMayDo(t *testing.T) {
	a, ft := inboxAgent(t, &notebook{})
	w := do(a.Handler, "GET", "/kit/people", nil, as(t, ft, "greg@example.com"))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var out struct {
		Users []Person     `json:"users"`
		Roles []string     `json:"roles"`
		Tools []ToolRights `json:"tools"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Users) != 3 || out.Users[0].Email == "" || len(out.Roles) != 3 {
		t.Fatalf("%+v", out)
	}
	var note *ToolRights
	for i := range out.Tools {
		if out.Tools[i].Name == "write_note" {
			note = &out.Tools[i]
		}
	}
	if note == nil {
		t.Fatal("write_note is not listed")
	}
	if !note.Write {
		t.Fatal("write_note is a write")
	}
	want := map[string]RoleRights{"admin": {true, true}, "owner": {true, true}, "brewer": {true, false}}
	for role, r := range want {
		if note.Roles[role] != r {
			t.Errorf("%s: %+v, want %+v", role, note.Roles[role], r)
		}
	}
}

func TestOnlyTheAdminMayChangeThePeople(t *testing.T) {
	a, ft := inboxAgent(t, &notebook{})
	owner, admin := as(t, ft, "owner@example.com"), as(t, ft, "greg@example.com")
	if w := do(a.Handler, "GET", "/kit/people", nil, owner); w.Code != 403 {
		t.Fatalf("an owner: %d", w.Code)
	}
	body := `{"email":"brewer@example.com","role":"owner"}`
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range owner {
		h[k] = v
	}
	if w := do(a.Handler, "POST", "/kit/people", strings.NewReader(body), h); w.Code != 403 {
		t.Fatalf("an owner's change: %d", w.Code)
	}
	for k, v := range admin {
		h[k] = v
	}
	if w := do(a.Handler, "POST", "/kit/people", strings.NewReader(body), h); w.Code != 200 || !strings.Contains(w.Body.String(), `"role":"owner"`) {
		t.Fatalf("the admin's change: %d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "POST", "/kit/people", strings.NewReader(`{"email":"x@example.com","role":"chef"}`), h); w.Code != 422 {
		t.Fatalf("an unknown role: %d", w.Code)
	}
	if w := do(a.Handler, "DELETE", "/kit/people/greg@example.com", nil, admin); w.Code != 400 {
		t.Fatalf("the last admin must stay: %d %s", w.Code, w.Body)
	}
	if w := do(a.Handler, "DELETE", "/kit/people/owner@example.com", nil, admin); w.Code != 204 {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
}

func TestTheInfoSaysWhenTheConsoleIsForOneAgent(t *testing.T) {
	cfg := config(t, &notebook{})
	cfg.SingleAgentConsole = true
	a, _ := build(t, cfg, credentials.Environ{})
	w := do(a.Handler, "GET", "/kit/info", nil, nil)
	if !strings.Contains(w.Body.String(), `"singleAgent":true`) {
		t.Fatal(w.Body.String())
	}
}
