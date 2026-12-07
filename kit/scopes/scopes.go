// Package scopes checks each tool call against the caller's scopes, and
// writes each call to the audit log.
//
// Each tool needs scopes. The default comes from where the tool is:
//
//   - A tool of a group needs "<group>:read", or "<group>:write" when a
//     person must approve it.
//   - An agent's own tool needs "agent:read" or "agent:write".
//   - A tool with a Scopes method needs those scopes.
//   - run.Config.ToolScopes replaces any of these, by tool name.
//
// The check runs before each call, also when the tool runs again with a
// person's answer. So the person who approves a write must hold the write
// scope too. A tool with no rule never runs.
package scopes

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/tool"

	"github.com/rubics-code/agent-kit/kit/approval"
	"github.com/rubics-code/agent-kit/kit/audit"
	"github.com/rubics-code/agent-kit/kit/identity"
)

// Scoped is a tool that names its own scopes.
type Scoped interface {
	Scopes() []string
}

// OwnGroup is the group name of an agent's own tools, in the default scopes.
const OwnGroup = "agent"

// Rules maps a tool name to the scopes that it needs. An empty list means
// that any caller who passed auth may use the tool.
type Rules map[string][]string

// Tool is one tool for Index.
type Tool struct {
	Tool  tool.Tool
	Group string // the group id, or "" for an agent's own tool
}

// Index gives the rules for a tool list. overrides replace the rules of the
// tools that they name. An override for a tool that is not in the list, or a
// scope that is not well formed, is an error.
func Index(tools []Tool, public []string, overrides map[string][]string) (Rules, error) {
	r := Rules{}
	for _, t := range tools {
		name := t.Tool.Name()
		if s, ok := t.Tool.(Scoped); ok && len(s.Scopes()) > 0 {
			r[name] = append([]string{}, s.Scopes()...)
			continue
		}
		g := t.Group
		if g == "" {
			g = OwnGroup
		}
		verb := "read"
		if a, ok := t.Tool.(interface{ RequiresApproval() bool }); ok && a.RequiresApproval() {
			verb = "write"
		}
		r[name] = []string{g + ":" + verb}
	}
	for _, name := range public {
		r[name] = []string{}
	}
	for _, name := range slices.Sorted(maps.Keys(overrides)) {
		if _, ok := r[name]; !ok {
			return nil, fmt.Errorf("ToolScopes names the tool %s, which the agent does not have", name)
		}
		r[name] = append([]string{}, overrides[name]...)
	}
	for name, scopes := range r {
		for _, s := range scopes {
			if err := identity.CheckScope(s); err != nil {
				return nil, fmt.Errorf("the tool %s: %w", name, err)
			}
		}
	}
	return r, nil
}

// Guard checks each tool call and writes it to the audit log.
type Guard struct {
	Agent string
	Rules Rules
	Audit *audit.Log
	// Allow, when it is set, is one more check after the scopes. It gives
	// the reason to refuse the call, or "" to let it run. The Cloudflare
	// Access sign-in uses it for the tools of each role.
	Allow func(p *identity.Principal, tool string) string
	// Delegate, when it is set, may let a person answer an approval in the
	// session of another user, as the Kit's approvals inbox does. It gives
	// the reason to refuse, or "" to let the answer through. Without it, a
	// person acts only in their own sessions.
	Delegate func(ctx agent.Context, p *identity.Principal, tool string) string
	// User gives the user who acts in a run. Default: the session's user.
	// In a shared session (a channel), the person who wrote the message
	// acts, not the session's owner.
	User func(ctx agent.Context) string

	denied sync.Map // invocation id + call id, for the calls that Before refused
}

// Plugin gives the runner plugin. Give the same plugin to every runner and
// server of the agent.
func (g *Guard) Plugin() (*plugin.Plugin, error) {
	return plugin.New(plugin.Config{
		Name:               "kit-access",
		BeforeToolCallback: g.before,
		AfterToolCallback:  g.after,
	})
}

func callKey(ctx agent.Context) string { return ctx.InvocationID() + "/" + ctx.FunctionCallID() }

func (g *Guard) entry(ctx agent.Context, t tool.Tool, args map[string]any, p *identity.Principal) audit.Entry {
	h, _ := approval.ArgsHash(t.Name(), args)
	e := audit.Entry{Agent: g.Agent, SessionID: ctx.SessionID(), Invocation: ctx.InvocationID(), CallID: ctx.FunctionCallID(), Tool: t.Name(), ArgsHash: h, UserID: ctx.UserID()}
	if p != nil {
		e.UserID, e.UserKind, e.Source = p.ID, string(p.Kind), p.Source
	}
	return e
}

// Refusal is the start of the answer that the model gets for a refused call.
const Refusal = "Not allowed"

func (g *Guard) deny(ctx agent.Context, t tool.Tool, args map[string]any, p *identity.Principal, reason string) (map[string]any, error) {
	e := g.entry(ctx, t, args, p)
	e.Outcome, e.Detail = audit.Denied, reason
	if g.Audit != nil {
		_ = g.Audit.Record(ctx, e)
	}
	g.denied.Store(callKey(ctx), true)
	return map[string]any{"error": fmt.Sprintf("%s: %s. The tool did not run. Do not try again; tell the user why.", Refusal, reason)}, nil
}

func (g *Guard) before(ctx agent.Context, t tool.Tool, args map[string]any) (map[string]any, error) {
	p, ok := identity.FromContext(ctx)
	if !ok {
		return g.deny(ctx, t, args, nil, "no signed-in user")
	}
	tc := ctx.ToolConfirmation()
	user := ctx.UserID()
	if g.User != nil {
		user = g.User(ctx)
	}
	delegated := !p.Local && user != p.ID
	if delegated {
		why := "this session belongs to another user"
		if tc != nil && g.Delegate != nil {
			why = g.Delegate(ctx, p, t.Name())
		}
		if why != "" {
			return g.deny(ctx, t, args, p, why)
		}
		if !tc.Confirmed {
			return nil, nil // a rejection runs no tool
		}
	}
	need, ok := g.Rules[t.Name()]
	if !ok {
		return g.deny(ctx, t, args, p, fmt.Sprintf("the tool %s has no access rule", t.Name()))
	}
	if missing := p.Missing(need...); len(missing) > 0 {
		who := "you do not"
		if tc != nil {
			who = "the person who answered the approval does not"
		}
		return g.deny(ctx, t, args, p, fmt.Sprintf("%s hold the scope %s for %s", who, strings.Join(missing, ", "), t.Name()))
	}
	if g.Allow != nil && !delegated {
		if why := g.Allow(p, t.Name()); why != "" {
			return g.deny(ctx, t, args, p, why)
		}
	}
	return nil, nil
}

func (g *Guard) after(ctx agent.Context, t tool.Tool, args, result map[string]any, err error) (map[string]any, error) {
	if _, was := g.denied.LoadAndDelete(callKey(ctx)); was {
		return nil, nil
	}
	if g.Audit == nil {
		return nil, nil
	}
	p, _ := identity.FromContext(ctx)
	e := g.entry(ctx, t, args, p)
	tc := ctx.ToolConfirmation()
	if tc != nil && p != nil {
		e.Approver = p.ID
	}
	text, _ := result["result"].(string)
	status, _ := result["status"].(string)
	switch {
	case err != nil:
		e.Outcome, e.Detail = audit.Failed, firstLine(err.Error())
	case tc != nil && !tc.Confirmed:
		e.Outcome = audit.Rejected
	case strings.HasPrefix(text, "Not done:"):
		e.Outcome, e.Detail = audit.Rejected, firstLine(text)
	case tc == nil && status == "waiting for approval":
		e.Outcome = audit.ApprovalRequested
	default:
		e.Outcome = audit.Done
		if errText, ok := result["error"]; ok {
			e.Outcome, e.Detail = audit.Failed, firstLine(fmt.Sprint(errText))
		}
	}
	_ = g.Audit.Record(ctx, e)
	return nil, nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}
