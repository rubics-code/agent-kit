package users

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Rules are the agent's roles and the tools that each role may use. The
// roles are a fixed list in code, so a change is a PR.
type Rules struct {
	// Roles are the role names. The first role is the admin role: it may use
	// every tool, and only it may change the users.
	Roles []string
	// Tools names, for each tool, the roles that may use it, besides the
	// admin. A key is a tool name, or "group:<id>" for every tool of a group.
	// A tool that no key names is for the admin only.
	Tools map[string][]string
	// Everyone are tools that each role may use, for example the Kit's
	// dashboard card.
	Everyone []string
}

// GroupKey is the Tools key for every tool of a group.
func GroupKey(id string) string { return "group:" + id }

// Admin is the admin role.
func (r Rules) Admin() string {
	if len(r.Roles) == 0 {
		return ""
	}
	return r.Roles[0]
}

// Check fails for an empty role list, a role name twice, or a rule that
// names a role that is not in the list.
func (r Rules) Check() error {
	if len(r.Roles) == 0 {
		return errors.New("the agent has no roles; the first role is the admin")
	}
	seen := map[string]bool{}
	for _, role := range r.Roles {
		if role == "" || strings.ContainsAny(role, " \t\n") {
			return fmt.Errorf("the role %q must be one word", role)
		}
		if seen[role] {
			return fmt.Errorf("the role %q is in the list twice", role)
		}
		seen[role] = true
	}
	for key, roles := range r.Tools {
		for _, role := range roles {
			if !seen[role] {
				return fmt.Errorf("the tool rule %q names the role %q, which is not in the role list", key, role)
			}
		}
	}
	return nil
}

// Allows is true when role may use the tool. group is the tool's group id,
// or "" for an agent's own tool.
func (r Rules) Allows(role, tool, group string) bool {
	if role == "" {
		return false
	}
	if role == r.Admin() || slices.Contains(r.Everyone, tool) {
		return true
	}
	if slices.Contains(r.Tools[tool], role) {
		return true
	}
	return group != "" && slices.Contains(r.Tools[GroupKey(group)], role)
}
