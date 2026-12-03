package users

import (
	"fmt"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/rubics-code/agent-kit/kit/approval"
	"github.com/rubics-code/agent-kit/kit/policy"
)

// The names of the user tools. Only the admin role may use them, because no
// rule names them.
const (
	ListTool   = "kit_list_users"
	PutTool    = "kit_put_user"
	RemoveTool = "kit_remove_user"
)

type listArgs struct{}

type listResult struct {
	Users []userOut `json:"users"`
	Roles []string  `json:"roles"`
}

type userOut struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

type putArgs struct {
	Email string `json:"email" jsonschema:"The person's email, as they sign in to Cloudflare Access."`
	Role  string `json:"role" jsonschema:"One of the agent's roles."`
}

type removeArgs struct {
	Email string `json:"email" jsonschema:"The email of the user to remove."`
}

// Tools gives the user tools: a list, and two writes behind the approval gate.
func Tools(s *Store, pol policy.Policy) ([]tool.Tool, error) {
	list, err := functiontool.New(functiontool.Config{
		Name:        ListTool,
		Description: "List the people who may use this agent, with their roles, and the agent's roles.",
	}, func(ctx agent.Context, _ listArgs) (listResult, error) {
		us, err := s.List(ctx)
		if err != nil {
			return listResult{}, err
		}
		out := listResult{Users: []userOut{}, Roles: s.rules.Roles}
		for _, u := range us {
			out.Users = append(out.Users, userOut{Email: u.Email, Role: u.Role})
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	put, err := approval.Tool(approval.Spec[putArgs, *User]{
		Name: PutTool, Policy: pol,
		Description: "Add a person to the agent, or change their role. The person must also be in the Cloudflare Access policy.",
		Prepare: func(ctx agent.Context, a putArgs) (approval.Prep[*User], error) {
			email := Normalize(a.Email)
			if err := checkEmail(email); err != nil {
				return approval.Prep[*User]{Early: err.Error()}, nil
			}
			if !contains(s.rules.Roles, a.Role) {
				return approval.Prep[*User]{Early: fmt.Sprintf("%q is not a role. The roles are %s.", a.Role, strings.Join(s.rules.Roles, ", "))}, nil
			}
			cur, ok, err := s.Get(ctx, email)
			if err != nil {
				return approval.Prep[*User]{}, err
			}
			args := putArgs{Email: email, Role: a.Role}
			switch {
			case ok && cur.Role == a.Role:
				return approval.Prep[*User]{Early: fmt.Sprintf("%s already has the role %s.", email, a.Role)}, nil
			case ok:
				return approval.Prep[*User]{Summary: fmt.Sprintf("Change the role of %s from %s to %s", email, cur.Role, a.Role), Args: args}, nil
			}
			return approval.Prep[*User]{Summary: fmt.Sprintf("Add %s to the agent with the role %s", email, a.Role), Args: args}, nil
		},
		Run: func(ctx agent.Context, a putArgs, _ *User) (any, error) {
			u, err := s.Put(ctx, a.Email, a.Role)
			if err != nil {
				return nil, err
			}
			return map[string]any{"status": "done", "email": u.Email, "role": u.Role}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	remove, err := approval.Tool(approval.Spec[removeArgs, struct{}]{
		Name: RemoveTool, Policy: pol,
		Description: "Remove a person from the agent. Remove them from the Cloudflare Access policy too.",
		Prepare: func(ctx agent.Context, a removeArgs) (approval.Prep[struct{}], error) {
			email := Normalize(a.Email)
			cur, ok, err := s.Get(ctx, email)
			if err != nil {
				return approval.Prep[struct{}]{}, err
			}
			if !ok {
				return approval.Prep[struct{}]{Early: fmt.Sprintf("%s is not a user.", email)}, nil
			}
			return approval.Prep[struct{}]{Summary: fmt.Sprintf("Remove %s (role %s) from the agent", email, cur.Role), Args: removeArgs{Email: email}}, nil
		},
		Run: func(ctx agent.Context, a removeArgs, _ struct{}) (any, error) {
			if err := s.Remove(ctx, a.Email); err != nil {
				return nil, err
			}
			return map[string]any{"status": "removed", "email": Normalize(a.Email)}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return []tool.Tool{list, put, remove}, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
