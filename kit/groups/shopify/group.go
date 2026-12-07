package shopify

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"

	"github.com/rubics-code/agent-kit/kit/group"
	"github.com/rubics-code/agent-kit/kit/registry"
	"github.com/rubics-code/agent-kit/kit/schema"
)

//go:embed guidance.md
var guidance string

// The env keys of the group. The group needs the store, and either a static
// Admin API token or the client ID and secret of a Dev Dashboard app.
const (
	StoreKey        = "SHOPIFY_STORE"
	ClientIDKey     = "SHOPIFY_CLIENT_ID"
	ClientSecretKey = "SHOPIFY_CLIENT_SECRET"
	TokenKey        = "SHOPIFY_ADMIN_TOKEN"
)

const setup = "Add SHOPIFY_STORE, and SHOPIFY_CLIENT_ID with SHOPIFY_CLIENT_SECRET (or SHOPIFY_ADMIN_TOKEN), to the agent's secrets, " +
	"add the store to shopify.stores in policy.json, then restart the agent."

// Group is the Shopify tool group. Each write is behind the approval gate.
var Group = group.New(group.Def[*Client]{
	ID:       "shopify",
	Name:     "Shopify",
	Keys:     []string{StoreKey, ClientIDKey, ClientSecretKey, TokenKey},
	Setup:    setup,
	Guidance: guidance,
	Review: func(env group.EnableEnv) group.Review {
		has := func(k string) bool { return env.Has != nil && env.Has(k) }
		var missing []string
		if !has(StoreKey) {
			missing = append(missing, StoreKey)
		}
		if !has(TokenKey) && !(has(ClientIDKey) && has(ClientSecretKey)) {
			missing = append(missing, ClientIDKey+" and "+ClientSecretKey+" (or "+TokenKey+")")
		}
		return group.Review{Enabled: len(missing) == 0, Missing: missing}
	},
	Connect: func(c group.ConnectContext) (*Client, bool) {
		if !c.Holds(StoreKey) {
			return nil, false
		}
		cl := &Client{Store: c.Get(StoreKey), HTTP: c.Client()}
		switch {
		case c.Holds(TokenKey):
			cl.Token = c.Get(TokenKey)
		case c.HoldsAll(ClientIDKey, ClientSecretKey):
			cl.ClientID, cl.ClientSecret = c.Get(ClientIDKey), c.Get(ClientSecretKey)
		default:
			return nil, false
		}
		return cl, true
	},
	Tools: tools,
})

// Date is a calendar day, YYYY-MM-DD.
type Date string

var types = schema.Types{
	schema.Of[Date](): {Type: "string", Pattern: `^\d{4}-\d{2}-\d{2}$`, Description: "A day, YYYY-MM-DD, in the store's time zone"},
}

type pageArgs struct {
	Query string `json:"query,omitempty" jsonschema:"Shopify search syntax, for example title:Oasis or sku:OAS-50. Empty gives all."`
	First int    `json:"first,omitempty" jsonschema:"How many to give. Default 25."`
	After string `json:"after,omitempty" jsonschema:"The endCursor of the previous page, for the next page."`
}

type ordersArgs struct {
	From   Date   `json:"from"`
	To     Date   `json:"to" jsonschema:"The last day, included."`
	Source string `json:"source,omitempty" jsonschema:"pos for the point of sale only, web for the online store only, or all. Default all."`
	First  int    `json:"first,omitempty" jsonschema:"How many orders to give. Default 25."`
	After  string `json:"after,omitempty" jsonschema:"The endCursor of the previous page, for the next page."`
}

// Page tells whether more results exist.
type Page struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor,omitempty"`
}

// Shop is the store.
type Shop struct {
	Name     string `json:"name"`
	Domain   string `json:"myshopifyDomain"`
	Timezone string `json:"ianaTimezone"`
	Currency string `json:"currencyCode"`
}

// Variant is a product variant.
type Variant struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	SKU               string `json:"sku"`
	Price             string `json:"price"`
	InventoryQuantity *int   `json:"inventoryQuantity"`
}

// Product is a product with its variants.
type Product struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Handle      string    `json:"handle"`
	Status      string    `json:"status"`
	ProductType string    `json:"productType"`
	Vendor      string    `json:"vendor"`
	Tags        []string  `json:"tags"`
	Variants    []Variant `json:"variants"`
}

// Location is a place that holds stock.
type Location struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	IsActive bool   `json:"isActive"`
}

// Level is the stock of one variant at one location.
type Level struct {
	Location  string `json:"location"`
	Available int    `json:"available"`
	OnHand    int    `json:"onHand"`
	Committed int    `json:"committed"`
}

// Stock is the stock of one variant.
type Stock struct {
	VariantID string  `json:"variantId"`
	Name      string  `json:"name"`
	SKU       string  `json:"sku"`
	Tracked   bool    `json:"tracked"`
	Levels    []Level `json:"levels"`
}

// Money is an amount in a currency.
type Money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// Line is one line of an order.
type Line struct {
	Title           string `json:"title"`
	VariantTitle    string `json:"variantTitle,omitempty"`
	VariantID       string `json:"variantId,omitempty"`
	SKU             string `json:"sku,omitempty"`
	Quantity        int    `json:"quantity"`
	CurrentQuantity int    `json:"currentQuantity"`
	Total           Money  `json:"total"`
}

// Order is an order with its lines.
type Order struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CreatedAt      string `json:"createdAt"`
	Source         string `json:"source"`
	Location       string `json:"location,omitempty"`
	Cancelled      bool   `json:"cancelled"`
	FinancialState string `json:"financialStatus"`
	Total          Money  `json:"total"`
	Lines          []Line `json:"lines"`
}

type gqlMoney struct {
	ShopMoney struct {
		Amount       string `json:"amount"`
		CurrencyCode string `json:"currencyCode"`
	} `json:"shopMoney"`
}

func (m gqlMoney) money() Money {
	return Money{Amount: m.ShopMoney.Amount, Currency: m.ShopMoney.CurrencyCode}
}

func vars(a pageArgs) map[string]any {
	v := map[string]any{"first": first(a.First)}
	if a.After != "" {
		v["after"] = a.After
	}
	if a.Query != "" {
		v["query"] = a.Query
	}
	return v
}

func first(n int) int {
	if n <= 0 {
		return 25
	}
	return min(n, 50)
}

// API is the read calls of the group, on one guarded client.
type API struct {
	c    *Client
	mu   sync.Mutex
	shop *Shop
}

// NewAPI gives the read calls for a client. The client may call only the
// stores in allowed.
func NewAPI(c *Client, allowed []string) *API { return &API{c: c.guarded(allowed)} }

// Shop gives the store's name, time zone and currency.
func (a *API) Shop(ctx context.Context) (Shop, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shop != nil {
		return *a.shop, nil
	}
	var out struct {
		Shop Shop `json:"shop"`
	}
	if err := a.c.Query(ctx, "Shop", shopQuery, nil, &out); err != nil {
		return Shop{}, err
	}
	a.shop = &out.Shop
	return out.Shop, nil
}

// Products lists products with their variants.
func (a *API) Products(ctx context.Context, args pageArgs) ([]Product, Page, error) {
	var out struct {
		Products struct {
			PageInfo Page `json:"pageInfo"`
			Nodes    []struct {
				Product
				Variants struct {
					Nodes []Variant `json:"nodes"`
				} `json:"variants"`
			} `json:"nodes"`
		} `json:"products"`
	}
	if err := a.c.Query(ctx, "Products", productsQuery, vars(args), &out); err != nil {
		return nil, Page{}, err
	}
	ps := make([]Product, 0, len(out.Products.Nodes))
	for _, n := range out.Products.Nodes {
		p := n.Product
		p.Variants = n.Variants.Nodes
		ps = append(ps, p)
	}
	return ps, out.Products.PageInfo, nil
}

// Locations lists the store's locations.
func (a *API) Locations(ctx context.Context) ([]Location, error) {
	var out struct {
		Locations struct {
			Nodes []Location `json:"nodes"`
		} `json:"locations"`
	}
	err := a.c.Query(ctx, "Locations", locationsQuery, nil, &out)
	return out.Locations.Nodes, err
}

// Inventory gives the stock of each variant at each location.
func (a *API) Inventory(ctx context.Context, args pageArgs) ([]Stock, Page, error) {
	var out struct {
		Variants struct {
			PageInfo Page `json:"pageInfo"`
			Nodes    []struct {
				ID            string `json:"id"`
				SKU           string `json:"sku"`
				DisplayName   string `json:"displayName"`
				InventoryItem struct {
					Tracked bool `json:"tracked"`
					Levels  struct {
						Nodes []struct {
							Location struct {
								Name string `json:"name"`
							} `json:"location"`
							Quantities []struct {
								Name     string `json:"name"`
								Quantity int    `json:"quantity"`
							} `json:"quantities"`
						} `json:"nodes"`
					} `json:"inventoryLevels"`
				} `json:"inventoryItem"`
			} `json:"nodes"`
		} `json:"productVariants"`
	}
	if err := a.c.Query(ctx, "Inventory", inventoryQuery, vars(args), &out); err != nil {
		return nil, Page{}, err
	}
	ss := make([]Stock, 0, len(out.Variants.Nodes))
	for _, n := range out.Variants.Nodes {
		s := Stock{VariantID: n.ID, Name: n.DisplayName, SKU: n.SKU, Tracked: n.InventoryItem.Tracked, Levels: []Level{}}
		for _, l := range n.InventoryItem.Levels.Nodes {
			lv := Level{Location: l.Location.Name}
			for _, q := range l.Quantities {
				switch q.Name {
				case "available":
					lv.Available = q.Quantity
				case "on_hand":
					lv.OnHand = q.Quantity
				case "committed":
					lv.Committed = q.Quantity
				}
			}
			s.Levels = append(s.Levels, lv)
		}
		ss = append(ss, s)
	}
	return ss, out.Variants.PageInfo, nil
}

// OrderSearch is the Shopify search text for the orders of a date range, in
// the store's time zone. to is included.
func OrderSearch(from, to, source string, loc *time.Location) (string, error) {
	f, err := time.ParseInLocation(time.DateOnly, from, loc)
	if err != nil {
		return "", fmt.Errorf("from: %q is not a day (YYYY-MM-DD)", from)
	}
	t, err := time.ParseInLocation(time.DateOnly, to, loc)
	if err != nil {
		return "", fmt.Errorf("to: %q is not a day (YYYY-MM-DD)", to)
	}
	if t.Before(f) {
		return "", fmt.Errorf("to (%s) is before from (%s)", to, from)
	}
	return OrderSearchBetween(f, t.AddDate(0, 0, 1), source)
}

// OrderSearchBetween is the Shopify search text for the orders from from
// (included) to to (not included). source is pos, web or all.
func OrderSearchBetween(from, to time.Time, source string) (string, error) {
	if !to.After(from) {
		return "", fmt.Errorf("the end (%s) is not after the start (%s)", to.Format(time.RFC3339), from.Format(time.RFC3339))
	}
	q := fmt.Sprintf("created_at:>='%s' created_at:<'%s'", from.Format(time.RFC3339), to.Format(time.RFC3339))
	switch strings.ToLower(source) {
	case "", "all":
	case "pos":
		q += " source_name:pos"
	case "web":
		q += " source_name:web"
	default:
		return "", fmt.Errorf("source: %q is not pos, web or all", source)
	}
	return q, nil
}

// MaxOrders is the most orders that OrdersBetween reads.
const MaxOrders = 10000

// OrdersBetween gives each order from from (included) to to (not included),
// with its lines, page by page. source is pos, web or all. It fails when
// more than MaxOrders orders match, so that a report is never short.
func (a *API) OrdersBetween(ctx context.Context, from, to time.Time, source string) ([]Order, error) {
	q, err := OrderSearchBetween(from, to, source)
	if err != nil {
		return nil, err
	}
	var all []Order
	after := ""
	for {
		os, page, err := a.orders(ctx, q, 50, after)
		if err != nil {
			return nil, err
		}
		all = append(all, os...)
		if !page.HasNextPage || page.EndCursor == "" {
			return all, nil
		}
		if len(all) >= MaxOrders {
			return nil, fmt.Errorf("more than %d orders from %s to %s: use a shorter range", MaxOrders, from.Format(time.DateOnly), to.Format(time.DateOnly))
		}
		after = page.EndCursor
	}
}

// Orders lists the orders of a date range, with their lines.
func (a *API) Orders(ctx context.Context, args ordersArgs) ([]Order, Page, error) {
	shop, err := a.Shop(ctx)
	if err != nil {
		return nil, Page{}, err
	}
	loc, err := time.LoadLocation(shop.Timezone)
	if err != nil {
		loc = time.UTC
	}
	q, err := OrderSearch(string(args.From), string(args.To), args.Source, loc)
	if err != nil {
		return nil, Page{}, err
	}
	return a.orders(ctx, q, args.First, args.After)
}

func (a *API) orders(ctx context.Context, q string, first int, after string) ([]Order, Page, error) {
	var out struct {
		Orders struct {
			PageInfo Page `json:"pageInfo"`
			Nodes    []struct {
				ID                     string   `json:"id"`
				Name                   string   `json:"name"`
				CreatedAt              string   `json:"createdAt"`
				SourceName             string   `json:"sourceName"`
				CancelledAt            *string  `json:"cancelledAt"`
				DisplayFinancialStatus string   `json:"displayFinancialStatus"`
				TotalPriceSet          gqlMoney `json:"totalPriceSet"`
				RetailLocation         *struct {
					Name string `json:"name"`
				} `json:"retailLocation"`
				LineItems struct {
					Nodes []struct {
						Title           string  `json:"title"`
						VariantTitle    *string `json:"variantTitle"`
						SKU             *string `json:"sku"`
						Quantity        int     `json:"quantity"`
						CurrentQuantity int     `json:"currentQuantity"`
						Variant         *struct {
							ID string `json:"id"`
						} `json:"variant"`
						OriginalTotalSet gqlMoney `json:"originalTotalSet"`
					} `json:"nodes"`
				} `json:"lineItems"`
			} `json:"nodes"`
		} `json:"orders"`
	}
	if err := a.c.Query(ctx, "Orders", ordersQuery, vars(pageArgs{Query: q, First: first, After: after}), &out); err != nil {
		return nil, Page{}, err
	}
	list := make([]Order, 0, len(out.Orders.Nodes))
	for _, n := range out.Orders.Nodes {
		o := Order{ID: n.ID, Name: n.Name, CreatedAt: n.CreatedAt, Source: n.SourceName, Cancelled: n.CancelledAt != nil,
			FinancialState: n.DisplayFinancialStatus, Total: n.TotalPriceSet.money(), Lines: []Line{}}
		if n.RetailLocation != nil {
			o.Location = n.RetailLocation.Name
		}
		for _, l := range n.LineItems.Nodes {
			ln := Line{Title: l.Title, Quantity: l.Quantity, CurrentQuantity: l.CurrentQuantity, Total: l.OriginalTotalSet.money()}
			if l.VariantTitle != nil {
				ln.VariantTitle = *l.VariantTitle
			}
			if l.SKU != nil {
				ln.SKU = *l.SKU
			}
			if l.Variant != nil {
				ln.VariantID = l.Variant.ID
			}
			o.Lines = append(o.Lines, ln)
		}
		list = append(list, o)
	}
	return list, out.Orders.PageInfo, nil
}

func read[A any, R any](name, desc string, patch func(map[string]*jsonschema.Schema), run func(agent.Context, A) (R, error)) (tool.Tool, error) {
	s, err := schema.For[A](types, patch)
	if err != nil {
		return nil, err
	}
	return functiontool.New(functiontool.Config{Name: name, Description: desc, InputSchema: s}, run)
}

func pagePatch(p map[string]*jsonschema.Schema) {
	p["first"].Minimum, p["first"].Maximum = schema.Num(1), schema.Num(50)
}

func tools(c *Client, shared group.Shared) ([]tool.Tool, error) {
	if c == nil {
		c = &Client{}
	}
	api := NewAPI(c, shared.Policy.ShopifyStores)

	shop, err := read("shopify_get_shop", "Get the Shopify store's name, domain, time zone and currency.", nil,
		func(ctx agent.Context, _ struct{}) (Shop, error) { return api.Shop(ctx) })
	if err != nil {
		return nil, err
	}
	products, err := read("shopify_list_products", "List the Shopify products with their variants, SKUs, prices and total stock.", pagePatch,
		func(ctx agent.Context, a pageArgs) (map[string]any, error) {
			ps, page, err := api.Products(ctx, a)
			return map[string]any{"products": ps, "page": page}, err
		})
	if err != nil {
		return nil, err
	}
	locations, err := read("shopify_list_locations", "List the Shopify locations that hold stock.", nil,
		func(ctx agent.Context, _ struct{}) (map[string]any, error) {
			ls, err := api.Locations(ctx)
			return map[string]any{"locations": ls}, err
		})
	if err != nil {
		return nil, err
	}
	inventory, err := read("shopify_get_inventory",
		"Get the Shopify stock of each variant at each location: available, on hand and committed. The query searches variants, for example sku:OAS-50 or title:Oasis.",
		pagePatch,
		func(ctx agent.Context, a pageArgs) (map[string]any, error) {
			ss, page, err := api.Inventory(ctx, a)
			return map[string]any{"variants": ss, "page": page}, err
		})
	if err != nil {
		return nil, err
	}
	orders, err := read("shopify_list_orders",
		"List the Shopify orders of a date range (both days included, in the store's time zone), with their lines. source pos gives the point of sale orders only.",
		func(p map[string]*jsonschema.Schema) {
			p["first"].Minimum, p["first"].Maximum = schema.Num(1), schema.Num(50)
			p["source"].Enum = schema.Enum("all", "pos", "web")
		},
		func(ctx agent.Context, a ordersArgs) (map[string]any, error) {
			list, page, err := api.Orders(ctx, a)
			return map[string]any{"orders": list, "page": page}, err
		})
	if err != nil {
		return nil, err
	}
	channels, err := read("shopify_list_channels", "List the sales channels (for example Point of Sale and the online store).", nil,
		func(ctx agent.Context, _ struct{}) (map[string]any, error) {
			cs, err := api.Channels(ctx)
			return map[string]any{"channels": cs}, err
		})
	if err != nil {
		return nil, err
	}
	definition, err := read("shopify_get_metaobject_definition",
		"Get the fields of a metaobject type (for example beer): each key, name, type, whether it is required, and its allowed values.", nil,
		func(ctx agent.Context, a typeArgs) (Definition, error) { return api.Definition(ctx, a.Type) })
	if err != nil {
		return nil, err
	}
	metaobjects, err := read("shopify_list_metaobjects", "List the entries of a metaobject type (for example beer), with their status and values.", nil,
		func(ctx agent.Context, a typeArgs) (map[string]any, error) {
			ms, err := api.Metaobjects(ctx, a.Type, 50)
			return map[string]any{"entries": ms}, err
		})
	if err != nil {
		return nil, err
	}
	writes, err := writeTools(api, shared)
	if err != nil {
		return nil, err
	}
	return append([]tool.Tool{shop, products, locations, inventory, orders, channels, definition, metaobjects}, writes...), nil
}

type typeArgs struct {
	Type string `json:"type" jsonschema:"The metaobject type, for example beer."`
}

func init() { registry.Register(Group) }
