package run

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/group"
)

func TestTheCatalogGivesEachToolWithTheScopesThatTheGuardChecks(t *testing.T) {
	cfg := config(t, &notebook{})
	cfg.ToolScopes = map[string][]string{"write_note": {"notes:write"}}
	a, _ := build(t, cfg, credentials.Environ{})
	w := do(a.Handler, "GET", "/kit/catalog", nil, nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var got struct {
		Agent string
		Tools []group.ToolMeta
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []group.ToolMeta{
		{Name: "write_note", Group: "agent", Access: group.Write, Scopes: []string{"notes:write"}, Approval: true},
		{Name: "put_dashboard_card", Group: "dashboard", Access: group.Write, Scopes: []string{"dashboard:write"}},
	}
	if got.Agent != "Example" || !reflect.DeepEqual(got.Tools, want) {
		t.Fatalf("%s", w.Body)
	}
}
