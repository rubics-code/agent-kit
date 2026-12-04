package users

import (
	"errors"
	"testing"

	"github.com/rubics-code/agent-kit/kit/internal/kittest"
)

var rules = Rules{
	Roles:    []string{"admin", "owner", "brewer"},
	Tools:    map[string][]string{"count_stock": {"brewer", "owner"}, GroupKey("shopify"): {"owner"}},
	Everyone: []string{"put_dashboard_card"},
}

func store(t *testing.T) *Store {
	t.Helper()
	s, err := New(kittest.Open(t, kittest.DSN(t)), rules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPutGetAndNormalize(t *testing.T) {
	s := store(t)
	if _, err := s.Put(t.Context(), "  Brewer@Example.COM ", "brewer"); err != nil {
		t.Fatal(err)
	}
	u, ok, err := s.Get(t.Context(), "brewer@example.com")
	if err != nil || !ok || u.Role != "brewer" {
		t.Fatalf("%v %v %v", u, ok, err)
	}
	if _, err := s.Put(t.Context(), "x@example.com", "king"); !errors.Is(err, ErrUnknownRole) {
		t.Fatalf("an unknown role must fail: %v", err)
	}
	if _, err := s.Put(t.Context(), "not an email", "brewer"); err == nil {
		t.Fatal("an email with a space must fail")
	}
}

func TestKeepsTheLastAdmin(t *testing.T) {
	s := store(t)
	ok, err := s.Bootstrap(t.Context(), "Greg@Example.com")
	if err != nil || !ok {
		t.Fatalf("bootstrap: %v %v", ok, err)
	}
	if ok, _ := s.Bootstrap(t.Context(), "other@example.com"); ok {
		t.Fatal("a second bootstrap must do nothing while an admin exists")
	}
	if _, err := s.Put(t.Context(), "greg@example.com", "owner"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("taking the role from the last admin must fail: %v", err)
	}
	if err := s.Remove(t.Context(), "greg@example.com"); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("removing the last admin must fail: %v", err)
	}
	if _, err := s.Put(t.Context(), "second@example.com", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(t.Context(), "greg@example.com"); err != nil {
		t.Fatalf("with two admins, one can go: %v", err)
	}
}

func TestRulesAllow(t *testing.T) {
	for _, c := range []struct {
		role, tool, group string
		want              bool
	}{
		{"admin", "anything", "", true},
		{"brewer", "count_stock", "", true},
		{"brewer", "shopify_list_orders", "shopify", false},
		{"owner", "shopify_list_orders", "shopify", true},
		{"brewer", "put_dashboard_card", "", true},
		{"brewer", ListTool, "", false},
		{"brewer", "a_tool_no_rule_names", "", false},
		{"", "put_dashboard_card", "", false},
	} {
		if got := rules.Allows(c.role, c.tool, c.group); got != c.want {
			t.Errorf("Allows(%q, %q, %q) = %v", c.role, c.tool, c.group, got)
		}
	}
}

func TestRulesCheck(t *testing.T) {
	bad := []Rules{
		{},
		{Roles: []string{"admin", "admin"}},
		{Roles: []string{"admin", "two words"}},
		{Roles: []string{"admin"}, Tools: map[string][]string{"t": {"ghost"}}},
	}
	for _, r := range bad {
		if r.Check() == nil {
			t.Errorf("%+v must fail", r)
		}
	}
	if err := rules.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestAnApproveRuleSaysWhoMayApprove(t *testing.T) {
	r := Rules{Roles: []string{"admin", "owner", "brewer"},
		Tools:   map[string][]string{"put_beer": {"owner", "brewer"}, "count": {"owner", "brewer"}, "group:shop": {"owner", "brewer"}},
		Approve: map[string][]string{"put_beer": {"owner"}, "group:shop": {"owner"}}}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role, tool, group string
		want              bool
	}{
		{"brewer", "put_beer", "", false},
		{"owner", "put_beer", "", true},
		{"admin", "put_beer", "", true},
		{"brewer", "count", "", true},
		{"brewer", "set_stock", "shop", false},
		{"owner", "set_stock", "shop", true},
		{"", "count", "", false},
	} {
		if got := r.MayApprove(c.role, c.tool, c.group); got != c.want {
			t.Errorf("%s may approve %s: %v, want %v", c.role, c.tool, got, c.want)
		}
	}
	if got := r.Approvers("put_beer", ""); len(got) != 1 || got[0] != "owner" {
		t.Fatal(got)
	}
	bad := r
	bad.Approve = map[string][]string{"x": {"chef"}}
	if err := bad.Check(); err == nil {
		t.Fatal("an approve rule with an unknown role must fail")
	}
}
