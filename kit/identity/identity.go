// Package identity says who calls an agent, and what that caller may do.
//
// An authenticator turns a request into a Principal: a person or a program,
// with roles. The access rules (Access) turn the roles into scopes. A tool
// needs scopes, and the Kit refuses a tool call when the principal does not
// hold them (see kit/access).
//
// The rule: an agent never has more permission than the user who asks.
package identity

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Kind says what a principal is.
type Kind string

const (
	// Person is a person who signed in.
	Person Kind = "person"
	// Service is a program with a token, for example another agent or a script.
	Service Kind = "service"
)

// Principal is the caller of one request.
type Principal struct {
	// ID is the stable id of the caller. The ADK sessions and the A2A tasks
	// belong to this id. An id from an OIDC issuer starts with the issuer's
	// name, for example "staff:sam@example.com", so that two issuers cannot
	// give the same id.
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Kind Kind   `json:"kind"`
	// Source names the authenticator: "local", "token", "header", or the
	// name of an OIDC issuer.
	Source string   `json:"source"`
	Roles  []string `json:"roles"`
	Scopes Scopes   `json:"scopes"`
	// Local is true for the operator on this machine: a loopback address, or
	// the terminal chat. The local operator holds every scope, and may act as
	// any user id.
	Local bool `json:"local,omitempty"`
}

// Allows reports whether the principal holds every scope in the list.
func (p *Principal) Allows(scopes ...string) bool {
	if p == nil {
		return false
	}
	for _, s := range scopes {
		if !p.Scopes.Allows(s) {
			return false
		}
	}
	return true
}

// Missing gives the scopes in the list that the principal does not hold.
func (p *Principal) Missing(scopes ...string) []string {
	var out []string
	for _, s := range scopes {
		if p == nil || !p.Scopes.Allows(s) {
			out = append(out, s)
		}
	}
	return out
}

// LocalOperator is the principal of the operator on this machine.
func LocalOperator(name string) *Principal {
	if name == "" {
		name = "operator"
	}
	return &Principal{ID: OperatorID, Name: name, Kind: Person, Source: "local", Roles: []string{}, Scopes: Scopes{"*"}, Local: true}
}

// OperatorID is the user id of the local operator, and of the caller with the
// agent's own bearer token (<PREFIX>_TOKEN).
const OperatorID = "operator"

type principalKey struct{}

// WithPrincipal gives a copy of ctx that carries p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext gives the principal that ctx carries.
func FromContext(ctx context.Context) (*Principal, bool) {
	if ctx == nil {
		return nil, false
	}
	p, ok := ctx.Value(principalKey{}).(*Principal)
	return p, ok && p != nil
}

// Scopes is a set of scope patterns. A scope is words with ":" between them,
// for example "inventory:write". A pattern can end in "*": "inventory:*"
// allows "inventory:read" and "inventory:batch:write". The pattern "*" allows
// every scope.
type Scopes []string

var (
	scopeRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*(:[a-z0-9][a-z0-9_-]*)*$`)
	patternRe = regexp.MustCompile(`^(\*|[a-z0-9][a-z0-9_-]*(:[a-z0-9][a-z0-9_-]*)*(:\*)?)$`)
)

// CheckScope returns an error for a scope that is not well formed.
func CheckScope(s string) error {
	if !scopeRe.MatchString(s) {
		return fmt.Errorf("the scope %q is not words of a-z, 0-9, _ and - with : between them", s)
	}
	return nil
}

// CheckPattern returns an error for a scope pattern that is not well formed.
func CheckPattern(s string) error {
	if !patternRe.MatchString(s) {
		return fmt.Errorf("the scope pattern %q is not a scope, a scope that ends in :*, or *", s)
	}
	return nil
}

// Allows reports whether one of the patterns allows the scope.
func (ss Scopes) Allows(scope string) bool {
	for _, p := range ss {
		if p == "*" || p == scope {
			return true
		}
		if pre, ok := strings.CutSuffix(p, ":*"); ok && strings.HasPrefix(scope, pre+":") {
			return true
		}
	}
	return false
}

// union gives the patterns of both sets, once each, sorted.
func union(a, b Scopes) Scopes {
	out := append(Scopes{}, a...)
	for _, s := range b {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}
