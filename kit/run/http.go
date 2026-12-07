package run

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"google.golang.org/adk/v2/server/authn"

	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/group"
	"github.com/rubics-code/agent-kit/kit/identity"
	"github.com/rubics-code/agent-kit/kit/policy"
)

// protect puts the Kit's checks in front of every endpoint:
//
//   - A browser request from another origin is refused, unless the origin is
//     in Config.Origins (then it gets CORS headers).
//   - On a loopback address, a request for another host name is refused, so a
//     page cannot reach the agent by DNS rebinding.
//   - A form post is refused, because a browser sends one across sites with
//     no preflight.
//   - On an address that is not loopback, every request needs auth: the
//     Cloudflare Access token when Config.Access is set, else the checks of
//     authenticator. With no way to sign in, the agent does not start.
//
// Each request then carries an identity.Principal. On a loopback address it
// is the local operator, who holds every scope.
func protect(ctx context.Context, next http.Handler, cfg Config, e credentials.Environ, pol policy.Policy, client *http.Client, acc *teamAccess) (http.Handler, error) {
	loop := isLoopback(cfg.Addr)
	allowed := map[string]bool{}
	allowedHosts := map[string]bool{}
	for _, o := range cfg.Origins {
		u, err := url.Parse(o)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("the origin %q is not scheme://host[:port]", o)
		}
		allowed[u.Scheme+"://"+u.Host] = true
		allowedHosts[u.Hostname()] = true
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" {
			if allowed[o] {
				hd := w.Header()
				hd.Set("Access-Control-Allow-Origin", o)
				hd.Add("Vary", "Origin")
				hd.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
				hd.Set("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, A2A-Version, X-A2A-Extensions")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			} else if !sameOrigin(o, r.Host) {
				http.Error(w, "this origin may not call the agent", http.StatusForbidden)
				return
			}
		}
		if loop && !loopbackHost(r.Host) && !allowedHosts[hostOnly(r.Host)] {
			http.Error(w, "this host name may not call the agent", http.StatusForbidden)
			return
		}
		if isForm(r) {
			http.Error(w, "send JSON, not a form", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
	if loop {
		return identity.Middleware(nil, nil, identity.LocalOperator(pol.Operator))(h), nil
	}
	if acc != nil && acc.on {
		return acc.middleware(h), nil
	}
	a, err := authenticator(ctx, cfg, e, pol, client)
	if err != nil {
		return nil, err
	}
	return identity.Middleware(a, pol.Access, nil)(h), nil
}

// authenticator gives the sign-in checks for an address that is not
// loopback:
//
//   - <PREFIX>_TRUSTED_HEADER: a header that a trusted proxy sets with the
//     user's name. When it is set, it is the only check.
//   - The OIDC issuers in the policy's access.issuers.
//   - The program tokens in the policy's access.tokens.
//   - <PREFIX>_TOKEN (32 characters or more): the operator's bearer token.
func authenticator(ctx context.Context, cfg Config, e credentials.Environ, pol policy.Policy, client *http.Client) (identity.Authenticator, error) {
	if hdr := cfg.env(e, "TRUSTED_HEADER"); hdr != "" {
		return identity.Header{Name: hdr}, nil
	}
	var chain identity.Chain
	if pol.Access != nil {
		for _, is := range pol.Access.Issuers {
			o, err := identity.NewOIDC(ctx, is, client)
			if err != nil {
				return nil, err
			}
			chain = append(chain, o)
		}
		if pol.Access.HasTokens() {
			chain = append(chain, pol.Access.Tokens())
		}
	}
	token := cfg.env(e, "TOKEN")
	switch {
	case len(token) >= 32:
		chain = append(chain, identity.OperatorToken{Token: token, Name: pol.Operator})
	case token != "":
		return nil, fmt.Errorf("%s_TOKEN must be 32 characters or more", cfg.EnvPrefix)
	}
	if len(chain) == 0 {
		return nil, fmt.Errorf("the agent listens on %s, which is not loopback, so it needs auth: set %s_TOKEN (32 characters or more) or %s_TRUSTED_HEADER, or add access.issuers or access.tokens to the policy",
			cfg.Addr, cfg.EnvPrefix, cfg.EnvPrefix)
	}
	return chain, nil
}

// a2aUser gives the A2A server the caller's id, so that the A2A tasks and
// the ADK session belong to that user. For the local operator it gives
// nothing, and ADK keeps one user for each A2A context, as before.
type a2aUser struct {
	a2asrv.PassthroughCallInterceptor
}

func (a2aUser) Before(ctx context.Context, callCtx *a2asrv.CallContext, _ *a2asrv.Request) (context.Context, any, error) {
	if p, ok := identity.FromContext(ctx); ok && !p.Local {
		callCtx.User = a2asrv.NewAuthenticatedUser(p.ID, nil)
	}
	return ctx, nil, nil
}

// whoami answers GET /kit/whoami: the caller's id, roles and scopes.
func whoami(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	p, ok := identity.FromContext(r.Context())
	if !ok {
		http.Error(w, "no principal", http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(p)
}

func sameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func loopbackHost(hostport string) bool {
	h := hostOnly(hostport)
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	return ip != nil && ip.IsLoopback()
}

func isForm(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return false
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return slices.Contains([]string{"application/x-www-form-urlencoded", "multipart/form-data", "text/plain"}, ct)
}

// info answers GET /kit/info: the agent's name, model, key mode, groups and
// tools. It holds no key.
// toolCatalog lists each tool of the agent, with its group, its access and
// the scopes that a caller needs. The scopes include run.Config.ToolScopes.
func (a *Agent) toolCatalog(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"agent": a.Name, "tools": a.catalog})
}

func (a *Agent) info(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	groups := a.Statuses
	if groups == nil {
		groups = []group.Status{}
	}
	out := map[string]any{
		"name": a.Name, "model": a.Model, "keys": a.Mode, "headless": a.Headless, "groups": groups, "tools": a.Tools,
		"console": map[string]any{"singleAgent": a.cfg.SingleAgentConsole},
	}
	if a.access != nil && !a.access.on {
		// On a laptop the person at the keyboard is the admin.
		out["admin"] = true
	}
	if a.access != nil && a.access.on {
		c, _ := authn.CallerFromContext(r.Context())
		role := ""
		if c != nil {
			role = a.access.role(r.Context(), c.UserID)
			out["user"] = c.UserID
		}
		mine := []string{}
		for _, t := range a.Tools {
			if a.access.allows(role, t) {
				mine = append(mine, t)
			}
		}
		out["tools"], out["role"] = mine, role
		out["admin"] = role == a.access.rules.Admin()
		// Cloudflare Access ends the session on this path of the agent's host.
		out["signOut"] = "/cdn-cgi/access/logout"
	}
	_ = json.NewEncoder(w).Encode(out)
}
