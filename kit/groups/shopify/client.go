// Package shopify is the Shopify tool group. It reads and changes a store
// through the Admin GraphQL API. Each write is behind the approval gate, a new
// product or metaobject starts as a draft, and a call goes only to a store in
// the policy's list of Shopify stores.
package shopify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// APIVersion is the Admin API version of each call.
const APIVersion = "2026-10"

// ErrStoreNotAllowed is the error for a store that is not in the policy list.
var ErrStoreNotAllowed = errors.New("the store is not in the agent's policy list of Shopify stores")

// Error is an error from Shopify.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("Shopify (%d): %s", e.Status, e.Message) }

// Client is the Shopify Admin GraphQL API for one store. It uses a static
// Admin API token when Token is set. Otherwise it gets a token with the
// client credentials grant of a Dev Dashboard app, and gets a new one before
// the token expires.
type Client struct {
	Store                  string // the myshopify.com domain
	ClientID, ClientSecret string
	Token                  string
	HTTP                   *http.Client
	// Allowed are the stores that the client may call. The tools set it from
	// the policy. A client with an empty list calls no store.
	Allowed []string

	mu      sync.Mutex
	token   string
	expires time.Time
	now     func() time.Time
}

// guarded gives a copy of the client that may call only the allowed stores.
func (c *Client) guarded(allowed []string) *Client {
	return &Client{Store: c.Store, ClientID: c.ClientID, ClientSecret: c.ClientSecret, Token: c.Token, HTTP: c.HTTP, Allowed: slices.Clone(allowed)}
}

func (c *Client) store() string { return strings.ToLower(strings.TrimSpace(c.Store)) }

// Check returns an error when the client may not call its store.
func (c *Client) Check() error {
	s := c.store()
	if s == "" || !slices.Contains(c.Allowed, s) {
		allowed := "none"
		if len(c.Allowed) > 0 {
			allowed = strings.Join(c.Allowed, ", ")
		}
		return fmt.Errorf("%w: %s (the list: %s). The agent does not call it", ErrStoreNotAllowed, c.Store, allowed)
	}
	return nil
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// accessToken gives the static token, or a token from the grant.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	if c.Token != "" {
		return c.Token, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.clock().Before(c.expires) {
		return c.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.ClientID}, "client_secret": {c.ClientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+c.store()+"/admin/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode >= 300 {
		return "", &Error{Status: res.StatusCode, Message: "the token request failed: " + string(raw[:min(len(raw), 200)])}
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" {
		return "", &Error{Status: res.StatusCode, Message: "the token response has no access_token"}
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	// Get a new token 5 minutes before the old one expires.
	c.token, c.expires = out.AccessToken, c.clock().Add(time.Duration(out.ExpiresIn)*time.Second-5*time.Minute)
	return c.token, nil
}

// Query runs one GraphQL operation and decodes its data into out.
func (c *Client) Query(ctx context.Context, operation, query string, vars map[string]any, out any) error {
	if err := c.Check(); err != nil {
		return err
	}
	tok, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"query": query, "operationName": operation, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+c.store()+"/admin/api/"+APIVersion+"/graphql.json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Shopify-Access-Token", tok)
	res, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return &Error{Status: res.StatusCode, Message: http.StatusText(res.StatusCode) + ": " + string(raw[:min(len(raw), 200)])}
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return &Error{Status: res.StatusCode, Message: "not JSON"}
	}
	if len(env.Errors) > 0 {
		msgs := make([]string, len(env.Errors))
		denied := false
		for i, e := range env.Errors {
			msgs[i] = e.Message
			if e.Extensions.Code != "" {
				msgs[i] += " (" + e.Extensions.Code + ")"
			}
			if e.Extensions.Code == "ACCESS_DENIED" || strings.Contains(strings.ToLower(e.Message), "access denied") {
				denied = true
			}
		}
		msg := strings.Join(msgs, "; ")
		if denied {
			msg += ". " + ScopeHint(operation)
		}
		return &Error{Status: res.StatusCode, Message: msg}
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return &Error{Status: res.StatusCode, Message: "unexpected data: " + err.Error()}
		}
	}
	return nil
}

// scopes are the Shopify scopes that each operation needs.
var scopes = map[string]string{
	"Products": "read_products", "FindVariants": "read_products", "VariantByID": "read_products", "ProductByID": "read_products",
	"Locations": "read_locations", "Inventory": "read_inventory", "VariantStock": "read_inventory",
	"Orders":       "read_orders (and read_all_orders for orders older than 60 days)",
	"Publications": "read_publications", "Publish": "write_publications",
	"Definition": "read_metaobject_definitions", "Metaobjects": "read_metaobjects", "MetaobjectByID": "read_metaobjects",
	"MetaobjectByHandle": "read_metaobjects", "ProductsByTitle": "read_products",
	"CreateMetaobject": "write_metaobjects", "UpdateMetaobject": "write_metaobjects",
	"SetStock": "write_inventory", "AdjustStock": "write_inventory",
	"CreateProduct": "write_products", "ActivateProduct": "write_products",
}

// ScopeHint tells the model what an "access denied" means, so it does not
// say that the data is not there.
func ScopeHint(operation string) string {
	sc := scopes[operation]
	if sc == "" {
		sc = "a scope that this call needs"
	}
	return "The Shopify app does not have the scope " + sc + ". Tell the person that the app needs this scope in the Dev Dashboard. " +
		"Do not say that the data is not there"
}
