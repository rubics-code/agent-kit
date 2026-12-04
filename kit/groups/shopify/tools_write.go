package shopify

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/tool"

	"github.com/rubics-code/agent-kit/kit/approval"
	"github.com/rubics-code/agent-kit/kit/group"
	"github.com/rubics-code/agent-kit/kit/schema"
)

// The names of the write tools. Each one is behind the approval gate.
const (
	SetStockTool          = "shopify_set_stock"
	AddStockTool          = "shopify_add_stock"
	CreateProductTool     = "shopify_create_product"
	PublishProductTool    = "shopify_publish_product"
	CreateMetaobjectTool  = "shopify_create_metaobject"
	PublishMetaobjectTool = "shopify_publish_metaobject"
)

type setStockArgs struct {
	Lines  []StockLine `json:"lines"`
	Reason string      `json:"reason,omitempty" jsonschema:"count for a stock count, correction for a fix, damaged or shrinkage for a loss. Default count."`
}

type addStockArgs struct {
	Lines []StockLine `json:"lines" jsonschema:"quantity is the number received, above 0."`
}

type publishProductArgs struct {
	ProductID string   `json:"productId" jsonschema:"The product ID (gid://shopify/Product/...)."`
	Channels  []string `json:"channels" jsonschema:"The sales channel names, as shopify_list_channels gives them."`
}

type createMetaobjectArgs struct {
	Type   string            `json:"type" jsonschema:"The metaobject type, for example beer."`
	Handle string            `json:"handle,omitempty" jsonschema:"The URL name, lower case with -, for example night-swim. Empty: Shopify makes one."`
	Fields map[string]string `json:"fields" jsonschema:"The value of each field, by field key. Give a list as items with commas."`
}

type idArgs struct {
	ID string `json:"id" jsonschema:"The metaobject ID (gid://shopify/Metaobject/...)."`
}

var reasons = map[string]string{"count": "cycle_count_available", "correction": "correction", "damaged": "damaged", "shrinkage": "shrinkage"}

// early turns an error that the person can fix into the tool's answer with
// no approval.
func early[D any](err error) (approval.Prep[D], error) {
	var u errUser
	if errors.As(err, &u) {
		return approval.Prep[D]{Early: "Not done: " + u.msg + "."}, nil
	}
	return approval.Prep[D]{}, err
}

func stockSummary(title string, cs []StockChange, add bool) string {
	var b strings.Builder
	b.WriteString(title)
	for _, c := range cs {
		if add {
			fmt.Fprintf(&b, "\n- %s: +%d (%d → %d)", c.label(), c.To-c.From, c.From, c.To)
		} else {
			fmt.Fprintf(&b, "\n- %s: %d → %d", c.label(), c.From, c.To)
		}
	}
	return b.String()
}

// unchanged gives the words for a request that changes nothing, or "".
func unchanged(cs []StockChange) string {
	for _, c := range cs {
		if c.From != c.To {
			return ""
		}
	}
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = fmt.Sprintf("%s is already %d", c.label(), c.To)
	}
	return "Nothing to do: " + strings.Join(parts, "; ") + ". Do not ask for this change again."
}

// stockTitle is the plain line for a stock request.
func stockTitle(verb string, cs []StockChange, add bool) string {
	if len(cs) == 1 {
		c := cs[0]
		if add {
			return fmt.Sprintf("%s: +%d %s", verb, c.To-c.From, c.Name)
		}
		return fmt.Sprintf("%s: %s to %d", verb, c.Name, c.To)
	}
	return fmt.Sprintf("%s for %d variants", verb, len(cs))
}

func stockDone(cs []StockChange) string {
	parts := make([]string, len(cs))
	for i, c := range cs {
		parts[i] = fmt.Sprintf("%s is now %d", c.label(), c.To)
	}
	return "Done. " + strings.Join(parts, "; ") + "."
}

func writeTools(api *API, shared group.Shared) ([]tool.Tool, error) {
	pol := shared.Policy
	op := pol.Operator
	stockPatch := func(p map[string]*jsonschema.Schema) {
		p["lines"].MinItems, p["lines"].MaxItems = schema.Int(1), schema.Int(50)
	}

	setSchema, err := schema.For[setStockArgs](types, func(p map[string]*jsonschema.Schema) {
		stockPatch(p)
		p["reason"].Enum = schema.Enum("count", "correction", "damaged", "shrinkage")
	})
	if err != nil {
		return nil, err
	}
	setStock, err := approval.Tool(approval.Spec[setStockArgs, []StockChange]{
		Name: SetStockTool,
		Description: fmt.Sprintf("Set the available stock of variants at a location in Shopify, for example after a count. "+
			"Shopify refuses the change if the stock changes before the approval. %s must approve this action.", op),
		InputSchema: setSchema,
		Policy:      pol,
		Prepare: func(ctx agent.Context, a setStockArgs) (approval.Prep[[]StockChange], error) {
			cs, err := api.ResolveStock(ctx, a.Lines, false)
			if err != nil {
				return early[[]StockChange](err)
			}
			if msg := unchanged(cs); msg != "" {
				return approval.Prep[[]StockChange]{Early: msg}, nil
			}
			reason := a.Reason
			if reason == "" {
				reason = "count"
			}
			return approval.Prep[[]StockChange]{
				Title:   stockTitle("Set Shopify stock", cs, false),
				Summary: stockSummary(fmt.Sprintf("Set the Shopify stock (available, reason: %s):", reason), cs, false),
				Args:    map[string]any{"changes": cs, "reason": reason},
				Data:    cs,
			}, nil
		},
		Run: func(ctx agent.Context, a setStockArgs, cs []StockChange) (any, error) {
			r := reasons[a.Reason]
			if r == "" {
				r = reasons["count"]
			}
			if err := api.SetStock(ctx, cs, r); err != nil {
				return nil, err
			}
			return stockDone(cs), nil
		},
	})
	if err != nil {
		return nil, err
	}

	addSchema, err := schema.For[addStockArgs](types, stockPatch)
	if err != nil {
		return nil, err
	}
	addStock, err := approval.Tool(approval.Spec[addStockArgs, []StockChange]{
		Name:        AddStockTool,
		Description: fmt.Sprintf("Add received stock (for example a new batch of cans) to variants at a location in Shopify. %s must approve this action.", op),
		InputSchema: addSchema,
		Policy:      pol,
		Prepare: func(ctx agent.Context, a addStockArgs) (approval.Prep[[]StockChange], error) {
			cs, err := api.ResolveStock(ctx, a.Lines, true)
			if err != nil {
				return early[[]StockChange](err)
			}
			return approval.Prep[[]StockChange]{Title: stockTitle("Add received stock", cs, true), Summary: stockSummary("Add received stock in Shopify:", cs, true), Args: map[string]any{"changes": cs}, Data: cs}, nil
		},
		Run: func(ctx agent.Context, _ addStockArgs, cs []StockChange) (any, error) {
			if err := api.AddStock(ctx, cs); err != nil {
				return nil, err
			}
			return stockDone(cs), nil
		},
	})
	if err != nil {
		return nil, err
	}

	productSchema, err := schema.For[NewProduct](types, func(p map[string]*jsonschema.Schema) {
		p["variants"].MinItems, p["variants"].MaxItems = schema.Int(1), schema.Int(20)
	})
	if err != nil {
		return nil, err
	}
	createProduct, err := approval.Tool(approval.Spec[NewProduct, string]{
		Name: CreateProductTool,
		Description: fmt.Sprintf("Make a new product in Shopify as a DRAFT, with its variants and prices. It is on no sales channel until "+
			"shopify_publish_product. Ask the person for each price; never make one up. %s must approve this action.", op),
		InputSchema: productSchema,
		Policy:      pol,
		Prepare: func(ctx agent.Context, p NewProduct) (approval.Prep[string], error) {
			if msg := CheckProduct(p); msg != "" {
				return approval.Prep[string]{Early: msg}, nil
			}
			if old, ok, err := api.ProductByTitle(ctx, p.Title); err != nil {
				return approval.Prep[string]{}, err
			} else if ok {
				return approval.Prep[string]{Early: already(fmt.Sprintf("the product %q", old.Title), old.ID, old.Status)}, nil
			}
			shop, err := api.Shop(ctx)
			if err != nil {
				return approval.Prep[string]{}, err
			}
			locID, locName := "", ""
			if p.TrackStock {
				if locID, locName, err = api.locationID(ctx, p.Location); err != nil {
					return early[string](err)
				}
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Make the draft product %q", p.Title)
			var about []string
			if p.ProductType != "" {
				about = append(about, "type "+p.ProductType)
			}
			if p.Vendor != "" {
				about = append(about, "vendor "+p.Vendor)
			}
			if len(p.Tags) > 0 {
				about = append(about, "tags "+strings.Join(p.Tags, ", "))
			}
			if len(about) > 0 {
				b.WriteString(" (" + strings.Join(about, "; ") + ")")
			}
			b.WriteString(" in Shopify. It is on no sales channel until you publish it.")
			if p.TrackStock {
				fmt.Fprintf(&b, " Shopify counts its stock at %s.", locName)
			} else {
				b.WriteString(" Shopify does not count its stock.")
			}
			fmt.Fprintf(&b, "\n%s:", p.OptionName)
			for _, v := range p.Variants {
				fmt.Fprintf(&b, "\n- %s: %s %s", v.Option, v.Price, shop.Currency)
				if v.SKU != "" {
					b.WriteString(", SKU " + v.SKU)
				}
				if p.TrackStock {
					n := 0
					if v.Stock != nil {
						n = *v.Stock
					}
					fmt.Fprintf(&b, ", stock %d", n)
				}
			}
			if p.Description != "" {
				b.WriteString("\nDescription: " + p.Description)
			}
			return approval.Prep[string]{Title: "New draft product: " + p.Title, Summary: b.String(), Args: map[string]any{"product": p, "locationId": locID}, Data: locID}, nil
		},
		Run: func(ctx agent.Context, p NewProduct, locID string) (any, error) {
			c, err := api.CreateProduct(ctx, p, locID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"product": c, "next": "It is a draft. Publish it with shopify_publish_product when the person names the channels."}, nil
		},
	})
	if err != nil {
		return nil, err
	}

	pubSchema, err := schema.For[publishProductArgs](types, func(p map[string]*jsonschema.Schema) {
		p["channels"].MinItems = schema.Int(1)
	})
	if err != nil {
		return nil, err
	}
	type pubData struct {
		Product  CreatedProduct `json:"product"`
		Channels []Channel      `json:"channels"`
	}
	publishProduct, err := approval.Tool(approval.Spec[publishProductArgs, pubData]{
		Name: PublishProductTool,
		Description: fmt.Sprintf("Make a product active and put it on sales channels (for example Point of Sale, or the online store). "+
			"Customers can then buy it. %s must approve this action.", op),
		InputSchema: pubSchema,
		Policy:      pol,
		Prepare: func(ctx agent.Context, a publishProductArgs) (approval.Prep[pubData], error) {
			p, err := api.Product(ctx, a.ProductID)
			if err != nil {
				return early[pubData](err)
			}
			all, err := api.Channels(ctx)
			if err != nil {
				return approval.Prep[pubData]{}, err
			}
			cs, err := MatchChannels(all, a.Channels)
			if err != nil {
				return early[pubData](err)
			}
			names := make([]string, len(cs))
			for i, c := range cs {
				names[i] = c.Title
			}
			sum := fmt.Sprintf("Publish the product %q to %s. Customers can buy it there.", p.Title, strings.Join(names, ", "))
			if p.Status != "ACTIVE" {
				sum += fmt.Sprintf(" Its status changes from %s to ACTIVE.", strings.ToLower(p.Status))
			}
			d := pubData{Product: p, Channels: cs}
			return approval.Prep[pubData]{Title: fmt.Sprintf("Publish %s to %s", p.Title, strings.Join(names, ", ")), Summary: sum, Args: d, Data: d}, nil
		},
		Run: func(ctx agent.Context, _ publishProductArgs, d pubData) (any, error) {
			if err := api.PublishProduct(ctx, d.Product.ID, d.Channels); err != nil {
				return nil, err
			}
			names := make([]string, len(d.Channels))
			for i, c := range d.Channels {
				names[i] = c.Title
			}
			return fmt.Sprintf("Done. %s is active on %s.", d.Product.Title, strings.Join(names, ", ")), nil
		},
	})
	if err != nil {
		return nil, err
	}

	moSchema, err := schema.For[createMetaobjectArgs](types, func(p map[string]*jsonschema.Schema) {
		p["handle"].Pattern = handleR.String()
	})
	if err != nil {
		return nil, err
	}
	type moData struct {
		Fields map[string]string `json:"fields"`
	}
	createMetaobject, err := approval.Tool(approval.Spec[createMetaobjectArgs, moData]{
		Name: CreateMetaobjectTool,
		Description: fmt.Sprintf("Make a new metaobject entry (for example a beer for the website) as a DRAFT. Read its fields first with "+
			"shopify_get_metaobject_definition, and ask the person for each required value. %s must approve this action.", op),
		InputSchema: moSchema,
		Policy:      pol,
		Prepare: func(ctx agent.Context, a createMetaobjectArgs) (approval.Prep[moData], error) {
			d, err := api.Definition(ctx, a.Type)
			if err != nil {
				return early[moData](err)
			}
			if a.Handle != "" {
				if old, ok, err := api.MetaobjectByHandle(ctx, a.Type, a.Handle); err != nil {
					return approval.Prep[moData]{}, err
				} else if ok {
					return approval.Prep[moData]{Early: already(fmt.Sprintf("the %s %q", a.Type, old.Handle), old.ID, old.Status)}, nil
				}
			}
			values, msg := CheckFields(d, a.Fields)
			if msg != "" {
				return approval.Prep[moData]{Early: msg}, nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Make the draft %s", strings.ToLower(d.Name))
			if a.Handle != "" {
				fmt.Fprintf(&b, " %q", a.Handle)
			}
			b.WriteString(" in Shopify. It is not on the website until you publish it.")
			for _, f := range d.Fields {
				if v, ok := values[f.Key]; ok {
					fmt.Fprintf(&b, "\n- %s: %s", f.Name, v)
				}
			}
			md := moData{Fields: values}
			name := values["name"]
			if name == "" {
				name = a.Handle
			}
			return approval.Prep[moData]{Title: fmt.Sprintf("New draft %s: %s", strings.ToLower(d.Name), name), Summary: b.String(), Args: map[string]any{"type": a.Type, "handle": a.Handle, "fields": values}, Data: md}, nil
		},
		Run: func(ctx agent.Context, a createMetaobjectArgs, md moData) (any, error) {
			m, err := api.CreateMetaobject(ctx, a.Type, a.Handle, md.Fields)
			if err != nil {
				return nil, err
			}
			return map[string]any{"metaobject": m, "next": "It is a draft. Publish it with shopify_publish_metaobject when the person asks."}, nil
		},
	})
	if err != nil {
		return nil, err
	}

	idSchema, err := schema.For[idArgs](types, nil)
	if err != nil {
		return nil, err
	}
	publishMetaobject, err := approval.Tool(approval.Spec[idArgs, Metaobject]{
		Name:        PublishMetaobjectTool,
		Description: fmt.Sprintf("Make a draft metaobject entry active, so the website shows it. %s must approve this action.", op),
		InputSchema: idSchema,
		Policy:      pol,
		Prepare: func(ctx agent.Context, a idArgs) (approval.Prep[Metaobject], error) {
			m, err := api.MetaobjectByID(ctx, a.ID)
			if err != nil {
				return early[Metaobject](err)
			}
			if m.Status == "ACTIVE" {
				return approval.Prep[Metaobject]{Early: fmt.Sprintf("Nothing to do: %s is already active.", m.DisplayName)}, nil
			}
			return approval.Prep[Metaobject]{Title: fmt.Sprintf("Publish the %s %s on the website", m.Type, m.DisplayName), Summary: fmt.Sprintf("Publish the %s %q (%s). The website shows it.", m.Type, m.DisplayName, m.Handle), Args: m, Data: m}, nil
		},
		Run: func(ctx agent.Context, _ idArgs, m Metaobject) (any, error) {
			if err := api.PublishMetaobject(ctx, m.ID); err != nil {
				return nil, err
			}
			return fmt.Sprintf("Done. %s is active.", m.DisplayName), nil
		},
	})
	if err != nil {
		return nil, err
	}

	return []tool.Tool{setStock, addStock, createProduct, publishProduct, createMetaobject, publishMetaobject}, nil
}
