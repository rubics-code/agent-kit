package identity

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// AccessData is the "access" part of policy.json. It is data, so a change to
// who may do what is a PR that a person reviews.
//
//	{
//	  "issuers": [{"name": "staff", "issuer": "https://team.cloudflareaccess.com",
//	               "audience": "…", "header": "Cf-Access-Jwt-Assertion",
//	               "userClaim": "email", "roles": ["staff"]}],
//	  "roles":   {"staff": ["inventory:read"], "manager": ["inventory:*", "xero:read"]},
//	  "users":   {"staff:sam@example.com": ["manager"]},
//	  "tokens":  [{"name": "stock-bot", "sha256": "…", "roles": ["staff"]}]
//	}
type AccessData struct {
	// Issuers are the OIDC issuers whose tokens the agent accepts.
	Issuers []IssuerData `json:"issuers,omitempty"`
	// Roles maps a role name to its scope patterns.
	Roles map[string][]string `json:"roles"`
	// Users gives more roles to a principal id.
	Users map[string][]string `json:"users,omitempty"`
	// Tokens are bearer tokens for programs. The file holds only the SHA-256
	// of each token, never the token.
	Tokens []TokenData `json:"tokens,omitempty"`
}

// IssuerData is one OIDC issuer.
type IssuerData struct {
	// Name starts the id of each principal from this issuer, for example
	// "staff" gives "staff:sam@example.com".
	Name string `json:"name"`
	// Issuer is the iss claim, for example https://securetoken.google.com/<project>.
	Issuer string `json:"issuer"`
	// Audience is the aud claim that a token must hold.
	Audience string `json:"audience"`
	// JWKS is the URL of the signing keys. Empty means OIDC discovery from
	// <issuer>/.well-known/openid-configuration.
	JWKS string `json:"jwks,omitempty"`
	// Header holds the token. Empty means "Authorization: Bearer <token>".
	Header string `json:"header,omitempty"`
	// UserClaim gives the user id. Default "sub".
	UserClaim string `json:"userClaim,omitempty"`
	// RolesClaim, when it is not empty, names a claim with a list of role
	// names. Only names in Roles count. Use it only when users cannot set
	// that claim themselves.
	RolesClaim string `json:"rolesClaim,omitempty"`
	// Roles go to every principal from this issuer.
	Roles []string `json:"roles,omitempty"`
}

// TokenData is a bearer token for a program.
type TokenData struct {
	Name   string   `json:"name"`
	SHA256 string   `json:"sha256"`
	Roles  []string `json:"roles"`
}

// Access is checked access data. A nil *Access is single-operator mode:
// every caller who passes auth holds every scope. That is the Kit's behaviour
// for one operator, and it is not for a team.
type Access struct {
	roles   map[string]Scopes
	users   map[string][]string
	tokens  []token
	Issuers []IssuerData
}

type token struct {
	name  string
	hash  []byte
	roles []string
}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// NewAccess checks the data. Unknown names and bad patterns are errors, so a
// typo cannot give or take a permission by accident.
func NewAccess(d AccessData) (*Access, error) {
	var errs []error
	a := &Access{roles: map[string]Scopes{}, users: map[string][]string{}}
	if len(d.Roles) == 0 {
		errs = append(errs, errors.New("access.roles is empty"))
	}
	for name, pats := range d.Roles {
		if !nameRe.MatchString(name) {
			errs = append(errs, fmt.Errorf("the role name %q is not a-z, 0-9, _ and -", name))
		}
		for _, p := range pats {
			errs = append(errs, CheckPattern(p))
		}
		a.roles[name] = union(nil, pats)
	}
	known := func(where string, roles []string) {
		for _, r := range roles {
			if _, ok := d.Roles[r]; !ok {
				errs = append(errs, fmt.Errorf("%s has the role %q, which is not in access.roles", where, r))
			}
		}
	}
	for id, roles := range d.Users {
		if strings.TrimSpace(id) == "" {
			errs = append(errs, errors.New("access.users has an empty user id"))
		}
		known("the user "+id, roles)
		a.users[id] = roles
	}
	seen := map[string]bool{}
	for _, t := range d.Tokens {
		if !nameRe.MatchString(t.Name) || seen["token:"+t.Name] {
			errs = append(errs, fmt.Errorf("the token name %q is not a-z, 0-9, _ and -, or is used two times", t.Name))
		}
		seen["token:"+t.Name] = true
		h, err := hex.DecodeString(t.SHA256)
		if err != nil || len(h) != 32 {
			errs = append(errs, fmt.Errorf("the token %s: sha256 must be 64 hex characters", t.Name))
		}
		known("the token "+t.Name, t.Roles)
		a.tokens = append(a.tokens, token{name: t.Name, hash: h, roles: t.Roles})
	}
	for _, is := range d.Issuers {
		if !nameRe.MatchString(is.Name) || seen["issuer:"+is.Name] || is.Name == "token" || is.Name == "local" || is.Name == "header" {
			errs = append(errs, fmt.Errorf("the issuer name %q is not a-z, 0-9, _ and -, is used two times, or is reserved", is.Name))
		}
		seen["issuer:"+is.Name] = true
		errs = append(errs, checkURL("the issuer "+is.Name, is.Issuer))
		if is.JWKS != "" {
			errs = append(errs, checkURL("the JWKS of "+is.Name, is.JWKS))
		}
		if strings.TrimSpace(is.Audience) == "" {
			errs = append(errs, fmt.Errorf("the issuer %s has no audience", is.Name))
		}
		if is.UserClaim == "" {
			is.UserClaim = "sub"
		}
		known("the issuer "+is.Name, is.Roles)
		a.Issuers = append(a.Issuers, is)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return a, nil
}

// checkURL allows https, and http only to a loopback host (for tests).
func checkURL(what, s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%s: %q is not a URL", what, s)
	}
	if u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
		return nil
	}
	return fmt.Errorf("%s: %q must use https", what, s)
}

// Resolve sets the principal's roles and scopes. The roles are the ones that
// the authenticator found, plus the ones in access.users for the id. A role
// name that is not in access.roles does not count. On a nil Access, every
// principal holds every scope.
func (a *Access) Resolve(p *Principal) *Principal {
	if p == nil {
		return nil
	}
	if a == nil {
		p.Scopes = Scopes{"*"}
		if p.Roles == nil {
			p.Roles = []string{}
		}
		return p
	}
	roles := []string{}
	for _, r := range append(append([]string{}, p.Roles...), a.users[p.ID]...) {
		if _, ok := a.roles[r]; ok && !slices.Contains(roles, r) {
			roles = append(roles, r)
		}
	}
	slices.Sort(roles)
	scopes := Scopes{}
	for _, r := range roles {
		scopes = union(scopes, a.roles[r])
	}
	p.Roles, p.Scopes = roles, scopes
	return p
}

// HasTokens reports whether the access data has program tokens.
func (a *Access) HasTokens() bool { return a != nil && len(a.tokens) > 0 }
