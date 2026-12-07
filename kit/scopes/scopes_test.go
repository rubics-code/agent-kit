package scopes

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/rubics-code/agent-kit/kit/approval"
	"github.com/rubics-code/agent-kit/kit/policy"
)

type args struct {
	X string `json:"x"`
}

func read(t *testing.T, name string) tool.Tool {
	tl, err := functiontool.New(functiontool.Config{Name: name, Description: "read"}, func(agent.Context, args) (map[string]any, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func write(t *testing.T, name string, scopes ...string) tool.Tool {
	tl, err := approval.Tool(approval.Spec[args, struct{}]{
		Name: name, Description: "write", Policy: policy.Policy{}, Scopes: scopes,
		Prepare: func(agent.Context, args) (approval.Prep[struct{}], error) {
			return approval.Prep[struct{}]{Summary: "x"}, nil
		},
		Run: func(agent.Context, args, struct{}) (any, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func TestTheDefaultScopesComeFromTheGroupAndTheApprovalFlag(t *testing.T) {
	r, err := Index([]Tool{
		{Tool: read(t, "xero_list_invoices"), Group: "xero"},
		{Tool: write(t, "xero_draft_invoice"), Group: "xero"},
		{Tool: write(t, "stock_move", "inventory:write")},
		{Tool: read(t, "list_notes")},
		{Tool: read(t, "search_tools")},
	}, []string{"search_tools"}, map[string][]string{"list_notes": {"notes:read"}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"xero_list_invoices": {"xero:read"}, "xero_draft_invoice": {"xero:write"},
		"stock_move": {"inventory:write"}, "list_notes": {"notes:read"}, "search_tools": {},
	}
	for name, scopes := range want {
		if !slices.Equal(r[name], scopes) {
			t.Errorf("%s: %v", name, r[name])
		}
	}
}

func TestAnOverrideForAnUnknownToolOrABadScopeIsAnError(t *testing.T) {
	if _, err := Index([]Tool{{Tool: read(t, "a")}}, nil, map[string][]string{"b": {"x:read"}}); err == nil || !strings.Contains(err.Error(), "the tool b") {
		t.Fatal(err)
	}
	if _, err := Index([]Tool{{Tool: read(t, "a")}}, nil, map[string][]string{"a": {"X:*"}}); err == nil {
		t.Fatal("a bad scope must be an error")
	}
}
