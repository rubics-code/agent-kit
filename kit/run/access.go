package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/server/authn"
	"google.golang.org/adk/v2/server/authz"
	"google.golang.org/adk/v2/tool"

	"github.com/rubics-code/agent-kit/kit/access"
	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/inbox"
	"github.com/rubics-code/agent-kit/kit/policy"
	"github.com/rubics-code/agent-kit/kit/tokens"
	"github.com/rubics-code/agent-kit/kit/users"
)

// Access turns on sign-in with Cloudflare Access for a small team. Access
// proves each person's email; the agent keeps its own users, each with one
// role, and each role sees only its tools.
//
// The sign-in and the role filter apply when the agent listens on an
// address that is not loopback. On a laptop (loopback) the agent has no
// auth and every tool, as before.
type Access struct {
	// TeamDomain is the Access team domain, for example
	// "example.cloudflareaccess.com". <PREFIX>_ACCESS_TEAM replaces it.
	TeamDomain string
	// Audience is the AUD tag of the Access application.
	// <PREFIX>_ACCESS_AUD replaces it.
	Audience string
	// Rules are the roles and the tools of each role.
	Rules users.Rules
	// Admin is the email of the first admin. At start, when the agent has no
	// admin, the Kit adds this email as an admin. <PREFIX>_ADMIN_EMAIL
	// replaces it.
	Admin string
}

// kitEveryone are the Kit's own tools that each role may use.
var kitEveryone = []string{"put_dashboard_card", "search_tools"}

// teamAccess is the Access of a built agent.
type teamAccess struct {
	verifier *access.Verifier
	users    *users.Store
	rules    users.Rules
	groupOf  map[string]string
	// on is true when the agent checks sign-in and roles: Access is set and
	// the address is not loopback.
	on bool
}

// accessFrom reads the Access config and the environment.
func accessFrom(cfg Config, e credentials.Environ) (*Access, error) {
	if cfg.Access == nil {
		return nil, nil
	}
	a := *cfg.Access
	if v := cfg.env(e, "ACCESS_TEAM"); v != "" {
		a.TeamDomain = v
	}
	if v := cfg.env(e, "ACCESS_AUD"); v != "" {
		a.Audience = v
	}
	if v := cfg.env(e, "ADMIN_EMAIL"); v != "" {
		a.Admin = v
	}
	a.Rules.Everyone = append(append([]string{}, a.Rules.Everyone...), kitEveryone...)
	if err := a.Rules.Check(); err != nil {
		return nil, err
	}
	return &a, nil
}

// role gives the role of a user, or "" when the user is not in the list.
func (t *teamAccess) role(ctx context.Context, user string) string {
	u, ok, err := t.users.Get(ctx, user)
	if err != nil || !ok {
		return ""
	}
	return u.Role
}

func (t *teamAccess) allows(role, name string) bool {
	return t.rules.Allows(role, name, t.groupOf[name])
}

// authenticator verifies the Access token, then finds the user. A person
// whom Access let in, but who is not in the agent's list, gets 403.
func (t *teamAccess) authenticator() authn.Authenticator {
	return authn.NewCustom(func(r *http.Request) (*authn.Caller, error) {
		id, err := t.verifier.FromRequest(r)
		if err != nil {
			if errors.Is(err, access.ErrInvalid) {
				return nil, fmt.Errorf("%w: %v", authn.ErrUnauthenticated, err)
			}
			return nil, err
		}
		u, ok, err := t.users.Get(r.Context(), id.Name())
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: %s may not use this agent; ask an admin to add you", authn.ErrForbidden, id.Name())
		}
		return &authn.Caller{UserID: u.Email, Claims: map[string]any{"email": u.Email, "role": u.Role}}, nil
	})
}

// roleToolsets gives one toolset for each role, built at start. The model
// gets the toolset of the caller's role on each call.
func (t *teamAccess) roleToolsets(all []tool.Tool, core []string, search bool) (tool.Toolset, error) {
	sets := map[string][]tool.Toolset{}
	for _, role := range t.rules.Roles {
		var mine []tool.Tool
		for _, tl := range all {
			if t.allows(role, tl.Name()) {
				mine = append(mine, tl)
			}
		}
		var myCore []string
		for _, n := range core {
			if t.allows(role, n) {
				myCore = append(myCore, n)
			}
		}
		ts, err := tokens.OnDemand(mine, myCore, search)
		if err != nil {
			return nil, fmt.Errorf("the tools of the role %s: %w", role, err)
		}
		sets[role] = ts
	}
	return &byRole{access: t, sets: sets}, nil
}

// byRole is a toolset that gives the tools of the caller's role.
type byRole struct {
	access *teamAccess
	sets   map[string][]tool.Toolset
}

func (b *byRole) Name() string { return "kit_role_tools" }

func (b *byRole) Tools(ctx agent.ReadonlyContext) ([]tool.Tool, error) {
	var out []tool.Tool
	for _, ts := range b.sets[b.access.role(ctx, inbox.Speaker(ctx, ctx.UserID()))] {
		tl, err := ts.Tools(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, tl...)
	}
	return out, nil
}

// guard refuses a call to a tool that the caller's role may not use, also
// when the model names a tool that it did not get.
func (t *teamAccess) guard(ctx agent.Context, tl tool.Tool, _ map[string]any) (map[string]any, error) {
	who := inbox.Speaker(ctx, ctx.UserID())
	if role := t.role(ctx, who); !t.allows(role, tl.Name()) {
		return map[string]any{"error": fmt.Sprintf("Not done: the role of %s may not use %s.", who, tl.Name())}, nil
	}
	return nil, nil
}

// callerUser puts the signed-in user on each A2A call, so that ADK keeps a
// user's sessions apart from another user's sessions.
type callerUser struct {
	a2asrv.PassthroughCallInterceptor
}

func (callerUser) Before(ctx context.Context, callCtx *a2asrv.CallContext, _ *a2asrv.Request) (context.Context, any, error) {
	if c, ok := authn.CallerFromContext(ctx); ok {
		callCtx.User = a2asrv.NewAuthenticatedUser(c.UserID, c.Claims)
	}
	return ctx, nil, nil
}

// taskUser is the A2A task store's user: the signed-in user, or "" on a laptop.
func taskUser(ctx context.Context) (string, error) {
	if c, ok := authn.CallerFromContext(ctx); ok {
		return c.UserID, nil
	}
	return "", nil
}

// bootstrap adds the first admin.
func (t *teamAccess) bootstrap(ctx context.Context, email string, stderr io.Writer) error {
	added, err := t.users.Bootstrap(ctx, email)
	if added {
		fmt.Fprintf(stderr, "Access: %s is the first admin.\n", users.Normalize(email))
	}
	return err
}

// newAccess makes the user store and the verifier, and adds the first admin.
func (a *Agent) newAccess(ctx context.Context, acc *Access, _ policy.Policy, client *http.Client) (*teamAccess, error) {
	store, err := users.New(a.db, acc.Rules)
	if err != nil {
		return nil, err
	}
	t := &teamAccess{users: store, rules: acc.Rules, groupOf: map[string]string{}, on: !isLoopback(a.cfg.Addr)}
	if t.on {
		if t.verifier, err = access.New(access.Config{TeamDomain: acc.TeamDomain, Audience: acc.Audience, Client: client, Now: a.cfg.Now}); err != nil {
			return nil, fmt.Errorf("Access: %w (set %s_ACCESS_TEAM and %s_ACCESS_AUD)", err, a.cfg.EnvPrefix, a.cfg.EnvPrefix)
		}
	}
	if err := t.bootstrap(ctx, acc.Admin, a.stderr); err != nil {
		return nil, err
	}
	if t.on {
		admins := 0
		us, err := store.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, u := range us {
			if u.Role == acc.Rules.Admin() {
				admins++
			}
		}
		if admins == 0 {
			return nil, fmt.Errorf("Access: the agent has no admin; set %s_ADMIN_EMAIL to the first admin's email", a.cfg.EnvPrefix)
		}
	}
	return t, nil
}

// authorizer makes the ADK REST API refuse the sessions of another user.
func (a *Agent) authorizer() authz.Authorizer {
	if a.access != nil && a.access.on {
		return authz.NewStrict()
	}
	return nil
}

// outerCaller gives ADK's REST API the caller that the Kit's own sign-in
// put on the request. Without it, adkrest's default authenticator replaces
// the caller with an empty one.
var outerCaller = authn.NewCustom(func(r *http.Request) (*authn.Caller, error) {
	if c, ok := authn.CallerFromContext(r.Context()); ok {
		return c, nil
	}
	return &authn.Caller{}, nil
})

// middleware signs each request in. It answers 401 for a missing or bad
// Access token, and 403 with a short message for a person who is not a user.
func (t *teamAccess) middleware(next http.Handler) http.Handler {
	auth := t.authenticator()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := auth.Authenticate(r)
		switch {
		case errors.Is(err, authn.ErrForbidden):
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, strings.TrimPrefix(err.Error(), authn.ErrForbidden.Error()+": ")+"\n")
			return
		case errors.Is(err, authn.ErrUnauthenticated):
			http.Error(w, "sign in through Cloudflare Access", http.StatusUnauthorized)
			return
		case err != nil:
			http.Error(w, "the sign-in check failed", http.StatusInternalServerError)
			return
		}
		next.ServeHTTP(w, r.WithContext(authn.WithCaller(r.Context(), c)))
	})
}
