package fakes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The credentials that the Shopify fake accepts.
const (
	ShopifyClientID     = "test-shopify-client-id"
	ShopifyClientSecret = "test-shopify-client-secret"
	ShopifyToken        = "shpat_test-shopify-token"
)

// ShopifyVariant is a variant in the Shopify fake. Stock is the on hand
// count at each location, by location name.
type ShopifyVariant struct {
	Title     string
	SKU       string
	Price     string
	Stock     map[string]int
	Untracked bool
}

// ShopifyProduct is a product in the Shopify fake.
type ShopifyProduct struct {
	Title, Handle, Status, ProductType string
	Variants                           []ShopifyVariant
	Channels                           []string
}

// ShopifyField is a field of a metaobject definition in the fake.
type ShopifyField struct {
	Key, Name, Type string
	Required        bool
	Choices         []string
	Min, Max        string
}

// ShopifyMetaobject is a metaobject entry in the fake.
type ShopifyMetaobject struct {
	Type, Handle, Status string
	Fields               map[string]string
}

// ShopifyLine is an order line in the Shopify fake.
type ShopifyLine struct {
	Title, SKU   string
	VariantTitle string
	Quantity     int
	// Refunded is the quantity that a refund took back.
	Refunded int
	Amount   string
}

// ShopifyOrder is an order in the Shopify fake.
type ShopifyOrder struct {
	Name      string
	CreatedAt time.Time
	Source    string // pos or web
	Location  string
	Total     string
	Cancelled bool
	Lines     []ShopifyLine
}

// ShopifyCall is one call that the Shopify fake got.
type ShopifyCall struct {
	Store     string // the host that the client asked for
	Operation string // the GraphQL operation name, or "token"
	Query     string // the search text, when the operation has one
}

// Shopify is the Shopify Admin API for one store. It reads only, and it
// answers the operations of kit/groups/shopify by their names.
type Shopify struct {
	*httptest.Server
	log
	Name      string
	Domain    string
	Timezone  string
	Currency  string
	Locations []string
	Products  []ShopifyProduct
	Orders    []ShopifyOrder
	Channels  []string
	// Definitions are the metaobject definitions, by type. Names are the
	// display names of the types.
	Definitions map[string][]ShopifyField
	Names       map[string]string
	Metaobjects []ShopifyMetaobject
	calls       []ShopifyCall
}

// NewShopify starts a fake store with sample data: two beers, two locations
// and three orders in November 2026.
func NewShopify(t testing.TB) *Shopify {
	f := &Shopify{Name: "Example Brewing Dev", Domain: "example-dev.myshopify.com", Timezone: "Australia/Sydney", Currency: "AUD",
		Locations: []string{"Taproom", "Cold room"},
		Products: []ShopifyProduct{
			{Title: "Oasis", Handle: "oasis", Status: "ACTIVE", ProductType: "Beer", Variants: []ShopifyVariant{
				{Title: "Can 375 mL", SKU: "OAS-375", Price: "6.50", Stock: map[string]int{"Taproom": 48, "Cold room": 96}},
				{Title: "Carton 16 x 375 mL", SKU: "OAS-16", Price: "90.00", Stock: map[string]int{"Taproom": 3, "Cold room": 10}},
			}},
			{Title: "Hazy Giant", Handle: "hazy-giant", Status: "ACTIVE", ProductType: "Beer", Variants: []ShopifyVariant{
				{Title: "Can 375 mL", SKU: "HAZ-375", Price: "7.50", Stock: map[string]int{"Taproom": 24}},
			}},
		},
	}
	f.Channels = []string{"Online Store", "Point of Sale"}
	f.Names = map[string]string{"beer": "Beer"}
	f.Definitions = map[string][]ShopifyField{"beer": {
		{Key: "name", Name: "Name", Type: "single_line_text_field", Required: true},
		{Key: "number", Name: "Range number", Type: "number_integer", Required: true, Min: "1"},
		{Key: "style", Name: "Style", Type: "single_line_text_field", Required: true},
		{Key: "abv", Name: "ABV (%)", Type: "number_decimal", Required: true, Min: "0", Max: "20"},
		{Key: "hops", Name: "Hops", Type: "list.single_line_text_field"},
		{Key: "swatch", Name: "Liquid colour", Type: "color", Required: true},
		{Key: "pouring", Name: "On tap now", Type: "boolean"},
		{Key: "availability", Name: "Where to get it", Type: "single_line_text_field", Choices: []string{"At the bar only", "In the shop & at the bar"}},
		{Key: "product", Name: "Product", Type: "product_reference"},
	}}
	f.Metaobjects = []ShopifyMetaobject{{Type: "beer", Handle: "oasis", Status: "ACTIVE", Fields: map[string]string{"name": "Oasis", "number": "1", "style": "West Coast Pilsner", "abv": "4.8", "swatch": "#E9A93B"}}}
	syd, _ := time.LoadLocation(f.Timezone)
	f.Orders = []ShopifyOrder{
		{Name: "#1001", CreatedAt: time.Date(2026, 11, 1, 0, 30, 0, 0, syd), Source: "pos", Location: "Taproom", Total: "13.00",
			Lines: []ShopifyLine{{Title: "Oasis", SKU: "OAS-375", Quantity: 2, Amount: "13.00"}}},
		{Name: "#1002", CreatedAt: time.Date(2026, 11, 15, 18, 0, 0, 0, syd), Source: "web", Total: "90.00",
			Lines: []ShopifyLine{{Title: "Oasis", SKU: "OAS-16", Quantity: 1, Amount: "90.00"}}},
		{Name: "#1003", CreatedAt: time.Date(2026, 12, 1, 0, 10, 0, 0, syd), Source: "pos", Location: "Taproom", Total: "7.50",
			Lines: []ShopifyLine{{Title: "Hazy Giant", SKU: "HAZ-375", Quantity: 1, Amount: "7.50"}}},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

// HTTPClient gives a client that sends each request, for any store host, to
// the fake. The fake records the host that the client asked for.
func (f *Shopify) HTTPClient() *http.Client {
	target, _ := url.Parse(f.URL)
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("X-Fake-Store", r.URL.Host)
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (rt roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

// Calls gives the calls so far.
func (f *Shopify) Calls() []ShopifyCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func gqlErr(w http.ResponseWriter, status int, msg string) {
	send(w, status, map[string]any{"errors": []any{map[string]any{"message": msg}}})
}

func (f *Shopify) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	store := r.Header.Get("X-Fake-Store")
	switch r.URL.Path {
	case "/admin/oauth/access_token":
		f.calls = append(f.calls, ShopifyCall{Store: store, Operation: "token"})
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("client_id") != ShopifyClientID || r.PostForm.Get("client_secret") != ShopifyClientSecret {
			send(w, 400, map[string]any{"error": "invalid_client"})
			return
		}
		send(w, 200, map[string]any{"access_token": ShopifyToken, "scope": "read_products,read_inventory,read_locations,read_orders", "expires_in": 86399})
		return
	case "/admin/api/2026-10/graphql.json":
	default:
		gqlErr(w, 404, "no route")
		return
	}
	if r.Header.Get("X-Shopify-Access-Token") != ShopifyToken {
		gqlErr(w, 401, "[API] Invalid API key or access token (unrecognized login or wrong password)")
		return
	}
	var req struct {
		OperationName string         `json:"operationName"`
		Variables     map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	q, _ := req.Variables["query"].(string)
	f.calls = append(f.calls, ShopifyCall{Store: store, Operation: req.OperationName, Query: q})
	n, _ := req.Variables["first"].(float64)
	after, _ := req.Variables["after"].(string)
	switch req.OperationName {
	case "Shop":
		send(w, 200, map[string]any{"data": map[string]any{"shop": map[string]any{"name": f.Name, "myshopifyDomain": f.Domain, "ianaTimezone": f.Timezone, "currencyCode": f.Currency}}})
	case "Locations":
		nodes := []any{}
		for i, l := range f.Locations {
			nodes = append(nodes, map[string]any{"id": "gid://shopify/Location/" + strconv.Itoa(i+1), "name": l, "isActive": true})
		}
		send(w, 200, map[string]any{"data": map[string]any{"locations": map[string]any{"nodes": nodes}}})
	case "Products":
		var all []any
		for i, p := range f.Products {
			if !matches(q, p.Title, "") {
				continue
			}
			vs := []any{}
			for j, v := range p.Variants {
				total := 0
				for _, s := range v.Stock {
					total += s
				}
				vs = append(vs, map[string]any{"id": variantID(i, j), "title": v.Title, "sku": v.SKU, "price": v.Price, "inventoryQuantity": total})
			}
			all = append(all, map[string]any{"id": "gid://shopify/Product/" + strconv.Itoa(i+1), "title": p.Title, "handle": p.Handle, "status": p.Status,
				"productType": p.ProductType, "vendor": f.Name, "tags": []string{}, "variants": map[string]any{"nodes": vs}})
		}
		send(w, 200, map[string]any{"data": map[string]any{"products": paged(all, int(n), after)}})
	case "Inventory":
		var all []any
		for i, p := range f.Products {
			for j, v := range p.Variants {
				if !matches(q, p.Title, v.SKU) {
					continue
				}
				levels := []any{}
				for _, l := range f.Locations {
					if s, ok := v.Stock[l]; ok {
						levels = append(levels, map[string]any{"location": map[string]any{"name": l}, "quantities": []any{
							map[string]any{"name": "available", "quantity": s}, map[string]any{"name": "on_hand", "quantity": s}, map[string]any{"name": "committed", "quantity": 0}}})
					}
				}
				all = append(all, map[string]any{"id": variantID(i, j), "title": v.Title, "sku": v.SKU, "displayName": p.Title + " - " + v.Title,
					"inventoryItem": map[string]any{"tracked": !v.Untracked, "inventoryLevels": map[string]any{"nodes": levels}}})
			}
		}
		send(w, 200, map[string]any{"data": map[string]any{"productVariants": paged(all, int(n), after)}})
	case "Orders":
		var all []any
		for i, o := range f.Orders {
			if !orderMatches(q, o) {
				continue
			}
			lines := []any{}
			for _, l := range o.Lines {
				var vt any
				if l.VariantTitle != "" {
					vt = l.VariantTitle
				}
				lines = append(lines, map[string]any{"title": l.Title, "variantTitle": vt, "sku": l.SKU, "quantity": l.Quantity, "currentQuantity": l.Quantity - l.Refunded,
					"variant": nil, "originalTotalSet": money(l.Amount, f.Currency)})
			}
			var loc any
			if o.Location != "" {
				loc = map[string]any{"name": o.Location}
			}
			all = append(all, map[string]any{"id": "gid://shopify/Order/" + strconv.Itoa(i+1), "name": o.Name, "createdAt": o.CreatedAt.UTC().Format(time.RFC3339),
				"sourceName": o.Source, "cancelledAt": cancelledAt(o), "displayFinancialStatus": "PAID", "retailLocation": loc,
				"totalPriceSet": money(o.Total, f.Currency), "lineItems": map[string]any{"nodes": lines}})
		}
		send(w, 200, map[string]any{"data": map[string]any{"orders": paged(all, int(n), after)}})
	default:
		if !f.write(w, req.OperationName, req.Variables) {
			gqlErr(w, 200, "the fake does not know the operation "+req.OperationName)
		}
	}
}

func cancelledAt(o ShopifyOrder) any {
	if !o.Cancelled {
		return nil
	}
	return o.CreatedAt.UTC().Format(time.RFC3339)
}

func variantID(i, j int) string { return "gid://shopify/ProductVariant/" + strconv.Itoa((i+1)*100+j+1) }

func money(amount, currency string) map[string]any {
	return map[string]any{"shopMoney": map[string]any{"amount": amount, "currencyCode": currency}}
}

// matches is a small part of the Shopify search syntax: title:<text>,
// sku:<text>, or free text in the title.
func matches(q, title, sku string) bool {
	q = strings.TrimSpace(q)
	switch {
	case q == "":
		return true
	case strings.HasPrefix(q, "sku:"):
		return strings.EqualFold(strings.Trim(q[4:], `'"`), sku)
	case strings.HasPrefix(q, "title:"):
		return strings.Contains(strings.ToLower(title), strings.ToLower(strings.Trim(q[6:], `'"`)))
	default:
		return strings.Contains(strings.ToLower(title), strings.ToLower(q))
	}
}

var (
	fromRe   = regexp.MustCompile(`created_at:>='([^']+)'`)
	toRe     = regexp.MustCompile(`created_at:<'([^']+)'`)
	sourceRe = regexp.MustCompile(`source_name:(\w+)`)
)

func orderMatches(q string, o ShopifyOrder) bool {
	if m := fromRe.FindStringSubmatch(q); m != nil {
		if t, err := time.Parse(time.RFC3339, m[1]); err == nil && o.CreatedAt.Before(t) {
			return false
		}
	}
	if m := toRe.FindStringSubmatch(q); m != nil {
		if t, err := time.Parse(time.RFC3339, m[1]); err == nil && !o.CreatedAt.Before(t) {
			return false
		}
	}
	if m := sourceRe.FindStringSubmatch(q); m != nil && m[1] != o.Source {
		return false
	}
	return true
}

func paged(all []any, n int, after string) map[string]any {
	start := 0
	if after != "" {
		start, _ = strconv.Atoi(after)
	}
	if n <= 0 {
		n = 25
	}
	start = min(start, len(all))
	end := min(start+n, len(all))
	nodes := all[start:end]
	if nodes == nil {
		nodes = []any{}
	}
	page := map[string]any{"hasNextPage": end < len(all), "endCursor": nil}
	if end > start {
		page["endCursor"] = strconv.Itoa(end)
	}
	return map[string]any{"pageInfo": page, "nodes": nodes}
}
