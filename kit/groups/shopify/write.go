package shopify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// userErrors is the userErrors list of a Shopify mutation.
type userErrors []struct {
	Code    string   `json:"code"`
	Field   []string `json:"field"`
	Message string   `json:"message"`
}

func (u userErrors) err(what string) error {
	if len(u) == 0 {
		return nil
	}
	msgs := make([]string, len(u))
	for i, e := range u {
		msgs[i] = e.Message
		if len(e.Field) > 0 {
			msgs[i] += " (" + strings.Join(e.Field, ".") + ")"
		}
	}
	return fmt.Errorf("Shopify refused %s: %s", what, strings.Join(msgs, "; "))
}

// idempotencyKey is the same for the same approved arguments, so a retry of
// one approved write does not write twice.
func idempotencyKey(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

// StockLine is one stock change that a person asks for.
type StockLine struct {
	SKU       string `json:"sku,omitempty" jsonschema:"The variant's SKU. Give the SKU or the variant ID."`
	VariantID string `json:"variantId,omitempty" jsonschema:"The variant ID (gid://shopify/ProductVariant/...)."`
	Location  string `json:"location" jsonschema:"The location name, as shopify_list_locations gives it."`
	Quantity  int    `json:"quantity"`
}

// StockChange is a resolved stock change: what the approval shows and binds.
type StockChange struct {
	Name        string `json:"name"`
	SKU         string `json:"sku,omitempty"`
	Location    string `json:"location"`
	InventoryID string `json:"inventoryItemId"`
	LocationID  string `json:"locationId"`
	From        int    `json:"from"`
	To          int    `json:"to"`
}

func (c StockChange) label() string {
	if c.SKU != "" {
		return fmt.Sprintf("%s (%s) at %s", c.Name, c.SKU, c.Location)
	}
	return c.Name + " at " + c.Location
}

// locationID finds a location by its name, with no case.
func (a *API) locationID(ctx context.Context, name string) (string, string, error) {
	ls, err := a.Locations(ctx)
	if err != nil {
		return "", "", err
	}
	names := make([]string, 0, len(ls))
	for _, l := range ls {
		if strings.EqualFold(strings.TrimSpace(name), l.Name) {
			return l.ID, l.Name, nil
		}
		names = append(names, l.Name)
	}
	return "", "", userErr("there is no location %q. The locations are: %s", name, strings.Join(names, ", "))
}

// errUser is an error that the person can fix: the tool says it with no
// approval.
type errUser struct{ msg string }

func (e errUser) Error() string { return e.msg }

func userErr(format string, args ...any) error { return errUser{fmt.Sprintf(format, args...)} }

type variantRef struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	SKU         string `json:"sku"`
	Item        struct {
		ID string `json:"id"`
	} `json:"inventoryItem"`
}

func (a *API) variant(ctx context.Context, l StockLine) (variantRef, error) {
	switch {
	case l.VariantID != "":
		var out struct {
			V *variantRef `json:"productVariant"`
		}
		if err := a.c.Query(ctx, "VariantByID", variantByIDQuery, map[string]any{"id": l.VariantID}, &out); err != nil {
			return variantRef{}, err
		}
		if out.V == nil {
			return variantRef{}, userErr("there is no variant %s", l.VariantID)
		}
		return *out.V, nil
	case l.SKU != "":
		var out struct {
			V struct {
				Nodes []variantRef `json:"nodes"`
			} `json:"productVariants"`
		}
		q := "sku:" + strconv.Quote(l.SKU)
		if err := a.c.Query(ctx, "FindVariants", findVariantsQuery, map[string]any{"query": q}, &out); err != nil {
			return variantRef{}, err
		}
		var exact []variantRef
		for _, v := range out.V.Nodes {
			if strings.EqualFold(v.SKU, l.SKU) {
				exact = append(exact, v)
			}
		}
		switch len(exact) {
		case 0:
			return variantRef{}, userErr("there is no variant with the SKU %s", l.SKU)
		case 1:
			return exact[0], nil
		default:
			return variantRef{}, userErr("two or more variants have the SKU %s: give the variant ID", l.SKU)
		}
	default:
		return variantRef{}, userErr("each line needs a SKU or a variant ID")
	}
}

// available reads the available stock of a variant at a location.
func (a *API) available(ctx context.Context, variantID, locationID string) (int, bool, error) {
	var out struct {
		V *struct {
			Item struct {
				Tracked bool `json:"tracked"`
				Level   *struct {
					Quantities []struct {
						Name     string `json:"name"`
						Quantity int    `json:"quantity"`
					} `json:"quantities"`
				} `json:"inventoryLevel"`
			} `json:"inventoryItem"`
		} `json:"productVariant"`
	}
	if err := a.c.Query(ctx, "VariantStock", variantStockQuery, map[string]any{"id": variantID, "locationId": locationID}, &out); err != nil {
		return 0, false, err
	}
	if out.V == nil || out.V.Item.Level == nil {
		return 0, false, nil
	}
	for _, q := range out.V.Item.Level.Quantities {
		if q.Name == "available" {
			return q.Quantity, out.V.Item.Tracked, nil
		}
	}
	return 0, out.V.Item.Tracked, nil
}

// ResolveStock reads each line's variant, location and stock now. add says
// whether Quantity is a number to add (true) or the new count (false).
func (a *API) ResolveStock(ctx context.Context, lines []StockLine, add bool) ([]StockChange, error) {
	out := make([]StockChange, 0, len(lines))
	seen := map[string]bool{}
	for _, l := range lines {
		if add && l.Quantity <= 0 {
			return nil, userErr("received stock must be more than 0 (got %d)", l.Quantity)
		}
		if !add && l.Quantity < 0 {
			return nil, userErr("a stock count cannot be below 0 (got %d)", l.Quantity)
		}
		v, err := a.variant(ctx, l)
		if err != nil {
			return nil, err
		}
		locID, locName, err := a.locationID(ctx, l.Location)
		if err != nil {
			return nil, err
		}
		key := v.Item.ID + "@" + locID
		if seen[key] {
			return nil, userErr("%s at %s is in the list twice: give one line for it", v.DisplayName, locName)
		}
		seen[key] = true
		from, tracked, err := a.available(ctx, v.ID, locID)
		if err != nil {
			return nil, err
		}
		if !tracked {
			return nil, userErr("Shopify does not track the stock of %s. Turn on tracking in the Shopify admin first", v.DisplayName)
		}
		to := l.Quantity
		if add {
			to = from + l.Quantity
		}
		out = append(out, StockChange{Name: v.DisplayName, SKU: v.SKU, Location: locName, InventoryID: v.Item.ID, LocationID: locID, From: from, To: to})
	}
	return out, nil
}

// SetStock sets the available stock. Shopify refuses a line whose stock is
// no longer the From that the person approved.
func (a *API) SetStock(ctx context.Context, cs []StockChange, reason string) error {
	qs := make([]map[string]any, len(cs))
	for i, c := range cs {
		qs[i] = map[string]any{"inventoryItemId": c.InventoryID, "locationId": c.LocationID, "quantity": c.To, "changeFromQuantity": c.From}
	}
	var out struct {
		R struct {
			Errors userErrors `json:"userErrors"`
		} `json:"inventorySetQuantities"`
	}
	input := map[string]any{"name": "available", "reason": reason, "quantities": qs}
	if err := a.c.Query(ctx, "SetStock", setStockMutation, map[string]any{"input": input, "key": idempotencyKey(input)}, &out); err != nil {
		return err
	}
	return out.R.Errors.err("the stock change")
}

// AddStock adds received stock.
func (a *API) AddStock(ctx context.Context, cs []StockChange) error {
	ch := make([]map[string]any, len(cs))
	for i, c := range cs {
		ch[i] = map[string]any{"inventoryItemId": c.InventoryID, "locationId": c.LocationID, "delta": c.To - c.From, "changeFromQuantity": c.From}
	}
	var out struct {
		R struct {
			Errors userErrors `json:"userErrors"`
		} `json:"inventoryAdjustQuantities"`
	}
	input := map[string]any{"name": "available", "reason": "received", "changes": ch}
	if err := a.c.Query(ctx, "AdjustStock", adjustStockMutation, map[string]any{"input": input, "key": idempotencyKey(input)}, &out); err != nil {
		return err
	}
	return out.R.Errors.err("the received stock")
}

// NewVariant is one variant of a new product.
type NewVariant struct {
	Option string `json:"option" jsonschema:"The variant name, for example Pint, Single can or 4-pack."`
	Price  string `json:"price" jsonschema:"The price in the store's currency, for example 12.00."`
	SKU    string `json:"sku,omitempty"`
	Stock  *int   `json:"stock,omitempty" jsonschema:"The starting stock at the location. Only when trackStock is true."`
}

// NewProduct is a product to make as a draft.
type NewProduct struct {
	Title       string       `json:"title"`
	ProductType string       `json:"productType,omitempty" jsonschema:"For example Beer."`
	Vendor      string       `json:"vendor,omitempty"`
	Tags        []string     `json:"tags,omitempty"`
	Description string       `json:"description,omitempty" jsonschema:"Plain text. Each blank line starts a new paragraph."`
	OptionName  string       `json:"optionName" jsonschema:"The name of the variant choice, for example Format or Size."`
	Variants    []NewVariant `json:"variants"`
	TrackStock  bool         `json:"trackStock" jsonschema:"true when Shopify must count the stock (for cans). false for pours at the bar."`
	Location    string       `json:"location,omitempty" jsonschema:"The location of the starting stock. Needed when trackStock is true."`
}

var price = regexp.MustCompile(`^\d{1,6}(\.\d{1,2})?$`)

// CheckProduct finds what is missing or wrong in a new product, in words
// for the person. It gives "" when the product is complete.
func CheckProduct(p NewProduct) string {
	var miss []string
	if strings.TrimSpace(p.Title) == "" {
		miss = append(miss, "the product title")
	}
	if strings.TrimSpace(p.OptionName) == "" {
		miss = append(miss, "the name of the variant choice (for example Format)")
	}
	if len(p.Variants) == 0 {
		miss = append(miss, "at least one variant with its price")
	}
	seen := map[string]bool{}
	for _, v := range p.Variants {
		name := strings.TrimSpace(v.Option)
		if name == "" {
			miss = append(miss, "the name of each variant")
			continue
		}
		if seen[strings.ToLower(name)] {
			miss = append(miss, "a different name for each variant ("+name+" is there twice)")
		}
		seen[strings.ToLower(name)] = true
		if !price.MatchString(v.Price) {
			miss = append(miss, "the price of "+name+" (a number such as 12.00)")
		} else if f, _ := strconv.ParseFloat(v.Price, 64); f <= 0 {
			miss = append(miss, "a price above 0 for "+name)
		}
		if v.Stock != nil && !p.TrackStock {
			miss = append(miss, "trackStock true, because "+name+" has a starting stock")
		}
		if v.Stock != nil && *v.Stock < 0 {
			miss = append(miss, "a starting stock of 0 or more for "+name)
		}
	}
	if p.TrackStock && strings.TrimSpace(p.Location) == "" {
		miss = append(miss, "the location of the stock")
	}
	if len(miss) == 0 {
		return ""
	}
	return "Not done: ask the person for " + strings.Join(miss, "; ") + ". Then call again. Do not make up a value."
}

// CreatedProduct is a new draft product.
type CreatedProduct struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Handle string `json:"handle"`
	Status string `json:"status"`
}

func paragraphs(text string) string {
	var out []string
	for _, p := range regexp.MustCompile(`\n\s*\n`).Split(strings.TrimSpace(text), -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, "<p>"+strings.ReplaceAll(html.EscapeString(p), "\n", "<br>")+"</p>")
		}
	}
	return strings.Join(out, "")
}

// CreateProduct makes a draft product. locationID is "" when the product
// does not track stock.
func (a *API) CreateProduct(ctx context.Context, p NewProduct, locationID string) (CreatedProduct, error) {
	values := make([]map[string]any, len(p.Variants))
	variants := make([]map[string]any, len(p.Variants))
	for i, v := range p.Variants {
		values[i] = map[string]any{"name": v.Option}
		vi := map[string]any{
			"optionValues":    []any{map[string]any{"optionName": p.OptionName, "name": v.Option}},
			"price":           v.Price,
			"inventoryItem":   map[string]any{"tracked": p.TrackStock},
			"inventoryPolicy": "DENY",
		}
		if v.SKU != "" {
			vi["sku"] = v.SKU
		}
		if p.TrackStock && locationID != "" {
			q := 0
			if v.Stock != nil {
				q = *v.Stock
			}
			vi["inventoryQuantities"] = []any{map[string]any{"locationId": locationID, "name": "available", "quantity": q}}
		}
		variants[i] = vi
	}
	input := map[string]any{
		"title":          p.Title,
		"status":         "DRAFT",
		"productOptions": []any{map[string]any{"name": p.OptionName, "values": values}},
		"variants":       variants,
	}
	if p.ProductType != "" {
		input["productType"] = p.ProductType
	}
	if p.Vendor != "" {
		input["vendor"] = p.Vendor
	}
	if len(p.Tags) > 0 {
		input["tags"] = p.Tags
	}
	if p.Description != "" {
		input["descriptionHtml"] = paragraphs(p.Description)
	}
	var out struct {
		R struct {
			Product *CreatedProduct `json:"product"`
			Errors  userErrors      `json:"userErrors"`
		} `json:"productSet"`
	}
	if err := a.c.Query(ctx, "CreateProduct", createProductMutation, map[string]any{"input": input, "key": idempotencyKey(input)}, &out); err != nil {
		return CreatedProduct{}, err
	}
	if err := out.R.Errors.err("the product"); err != nil {
		return CreatedProduct{}, err
	}
	if out.R.Product == nil {
		return CreatedProduct{}, fmt.Errorf("Shopify made no product")
	}
	return *out.R.Product, nil
}

// Channel is a sales channel (a Shopify publication).
type Channel struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Channels lists the sales channels.
func (a *API) Channels(ctx context.Context) ([]Channel, error) {
	var out struct {
		P struct {
			Nodes []struct {
				ID      string `json:"id"`
				Catalog *struct {
					Title string `json:"title"`
				} `json:"catalog"`
			} `json:"nodes"`
		} `json:"publications"`
	}
	if err := a.c.Query(ctx, "Publications", publicationsQuery, nil, &out); err != nil {
		return nil, err
	}
	cs := make([]Channel, 0, len(out.P.Nodes))
	for _, n := range out.P.Nodes {
		t := n.ID
		if n.Catalog != nil && n.Catalog.Title != "" {
			t = plainChannel(n.Catalog.Title)
		}
		cs = append(cs, Channel{ID: n.ID, Title: t})
	}
	return cs, nil
}

// catalogTitle matches the catalog title that Shopify makes for a channel,
// for example "Channel Catalog 225091715293 for Point of Sale".
var catalogTitle = regexp.MustCompile(`^Channel Catalog \d+ for (.+)$`)

// plainChannel gives the channel name that a person sees in Shopify.
func plainChannel(t string) string {
	if m := catalogTitle.FindStringSubmatch(t); m != nil {
		return m[1]
	}
	return t
}

// MatchChannels finds each named channel, with no case.
func MatchChannels(all []Channel, names []string) ([]Channel, error) {
	var out []Channel
	titles := make([]string, len(all))
	for i, c := range all {
		titles[i] = c.Title
	}
	for _, n := range names {
		i := slices.IndexFunc(all, func(c Channel) bool { return strings.EqualFold(c.Title, strings.TrimSpace(n)) })
		if i < 0 {
			return nil, userErr("there is no sales channel %q. The channels are: %s", n, strings.Join(titles, ", "))
		}
		if !slices.Contains(out, all[i]) {
			out = append(out, all[i])
		}
	}
	if len(out) == 0 {
		return nil, userErr("name at least one sales channel. The channels are: %s", strings.Join(titles, ", "))
	}
	return out, nil
}

// Product reads a product's title and status.
func (a *API) Product(ctx context.Context, id string) (CreatedProduct, error) {
	var out struct {
		P *CreatedProduct `json:"product"`
	}
	if err := a.c.Query(ctx, "ProductByID", productByIDQuery, map[string]any{"id": id}, &out); err != nil {
		return CreatedProduct{}, err
	}
	if out.P == nil {
		return CreatedProduct{}, userErr("there is no product %s", id)
	}
	return *out.P, nil
}

// PublishProduct makes a product active and puts it on the channels.
func (a *API) PublishProduct(ctx context.Context, id string, channels []Channel) error {
	var act struct {
		R struct {
			Errors userErrors `json:"userErrors"`
		} `json:"productUpdate"`
	}
	if err := a.c.Query(ctx, "ActivateProduct", activateProductMutation, map[string]any{"product": map[string]any{"id": id, "status": "ACTIVE"}}, &act); err != nil {
		return err
	}
	if err := act.R.Errors.err("the product status"); err != nil {
		return err
	}
	in := make([]map[string]any, len(channels))
	for i, c := range channels {
		in[i] = map[string]any{"publicationId": c.ID}
	}
	var pub struct {
		R struct {
			Errors userErrors `json:"userErrors"`
		} `json:"publishablePublish"`
	}
	if err := a.c.Query(ctx, "Publish", publishMutation, map[string]any{"id": id, "input": in}, &pub); err != nil {
		return err
	}
	return pub.R.Errors.err("the publish")
}

// FieldDef is one field of a metaobject definition.
type FieldDef struct {
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	Required    bool     `json:"required"`
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Choices     []string `json:"choices,omitempty"`
	Min         string   `json:"min,omitempty"`
	Max         string   `json:"max,omitempty"`
}

// Definition is a metaobject definition.
type Definition struct {
	Type   string     `json:"type"`
	Name   string     `json:"name"`
	Fields []FieldDef `json:"fields"`
}

// Definition reads a metaobject definition.
func (a *API) Definition(ctx context.Context, typ string) (Definition, error) {
	var out struct {
		D *struct {
			Name   string `json:"name"`
			Fields []struct {
				Key         string `json:"key"`
				Name        string `json:"name"`
				Required    bool   `json:"required"`
				Description string `json:"description"`
				Type        struct {
					Name string `json:"name"`
				} `json:"type"`
				Validations []struct {
					Name  string `json:"name"`
					Value string `json:"value"`
				} `json:"validations"`
			} `json:"fieldDefinitions"`
		} `json:"metaobjectDefinitionByType"`
	}
	if err := a.c.Query(ctx, "Definition", definitionQuery, map[string]any{"type": typ}, &out); err != nil {
		return Definition{}, err
	}
	if out.D == nil {
		return Definition{}, userErr("Shopify gave no metaobject type %q. Either the store does not have it, or the app does not have the scope "+
			"read_metaobject_definitions. Tell the person both causes; do not say that the type is not there", typ)
	}
	d := Definition{Type: typ, Name: out.D.Name}
	for _, f := range out.D.Fields {
		fd := FieldDef{Key: f.Key, Name: f.Name, Required: f.Required, Type: f.Type.Name, Description: f.Description}
		for _, v := range f.Validations {
			switch v.Name {
			case "choices":
				_ = json.Unmarshal([]byte(v.Value), &fd.Choices)
			case "min":
				fd.Min = v.Value
			case "max":
				fd.Max = v.Value
			}
		}
		d.Fields = append(d.Fields, fd)
	}
	return d, nil
}

var (
	colour  = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	gid     = regexp.MustCompile(`^gid://shopify/\w+/\d+$`)
	handleR = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
)

// CheckFields checks the values of a new metaobject against its definition.
// It gives the values to send (a list type as a JSON list) and, when a value
// is missing or wrong, the words for the person.
func CheckFields(d Definition, values map[string]string) (map[string]string, string) {
	out := map[string]string{}
	var miss, bad []string
	byKey := map[string]FieldDef{}
	for _, f := range d.Fields {
		byKey[f.Key] = f
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if _, ok := byKey[k]; !ok {
			bad = append(bad, fmt.Sprintf("%s is not a field of %s", k, d.Name))
		}
	}
	for _, f := range d.Fields {
		v := strings.TrimSpace(values[f.Key])
		if v == "" {
			if f.Required {
				hint := ""
				if len(f.Choices) > 0 {
					hint = " (one of: " + strings.Join(f.Choices, ", ") + ")"
				}
				miss = append(miss, f.Name+hint)
			}
			continue
		}
		if msg := checkValue(f, &v); msg != "" {
			bad = append(bad, f.Name+": "+msg)
			continue
		}
		out[f.Key] = v
	}
	var parts []string
	if len(miss) > 0 {
		parts = append(parts, "ask the person for "+strings.Join(miss, ", "))
	}
	if len(bad) > 0 {
		parts = append(parts, "fix "+strings.Join(bad, "; "))
	}
	if len(parts) == 0 {
		return out, ""
	}
	return nil, "Not done: " + strings.Join(parts, ". Also ") + ". Then call again. Do not make up a value."
}

func checkValue(f FieldDef, v *string) string {
	inRange := func(n float64) string {
		if f.Min != "" {
			if m, err := strconv.ParseFloat(f.Min, 64); err == nil && n < m {
				return "must be " + f.Min + " or more"
			}
		}
		if f.Max != "" {
			if m, err := strconv.ParseFloat(f.Max, 64); err == nil && n > m {
				return "must be " + f.Max + " or less"
			}
		}
		return ""
	}
	switch {
	case f.Type == "number_integer":
		n, err := strconv.Atoi(*v)
		if err != nil {
			return "must be a whole number"
		}
		return inRange(float64(n))
	case f.Type == "number_decimal":
		n, err := strconv.ParseFloat(strings.TrimSuffix(*v, "%"), 64)
		if err != nil {
			return "must be a number"
		}
		*v = strconv.FormatFloat(n, 'f', -1, 64)
		return inRange(n)
	case f.Type == "boolean":
		switch strings.ToLower(*v) {
		case "true", "yes":
			*v = "true"
		case "false", "no":
			*v = "false"
		default:
			return "must be true or false"
		}
	case f.Type == "color":
		if !colour.MatchString(*v) {
			return "must be a colour such as #E9A93B"
		}
	case strings.HasSuffix(f.Type, "_reference") && !strings.HasPrefix(f.Type, "list."):
		if !gid.MatchString(*v) {
			return "must be a Shopify ID such as gid://shopify/Product/123"
		}
	case strings.HasPrefix(f.Type, "list."):
		if strings.HasPrefix(*v, "[") {
			var xs []string
			if json.Unmarshal([]byte(*v), &xs) != nil {
				return "must be a list"
			}
		} else {
			var xs []string
			for _, x := range strings.Split(*v, ",") {
				if x = strings.TrimSpace(x); x != "" {
					xs = append(xs, x)
				}
			}
			b, _ := json.Marshal(xs)
			*v = string(b)
		}
	}
	if len(f.Choices) > 0 && !slices.Contains(f.Choices, *v) {
		return "must be one of: " + strings.Join(f.Choices, ", ")
	}
	return ""
}

// Metaobject is a metaobject entry.
type Metaobject struct {
	ID          string            `json:"id"`
	Handle      string            `json:"handle"`
	Type        string            `json:"type,omitempty"`
	DisplayName string            `json:"displayName"`
	Status      string            `json:"status,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
}

type gqlMetaobject struct {
	ID           string `json:"id"`
	Handle       string `json:"handle"`
	Type         string `json:"type"`
	DisplayName  string `json:"displayName"`
	Capabilities struct {
		Publishable *struct {
			Status string `json:"status"`
		} `json:"publishable"`
	} `json:"capabilities"`
	Fields []struct {
		Key   string  `json:"key"`
		Value *string `json:"value"`
	} `json:"fields"`
}

func (g gqlMetaobject) value() Metaobject {
	m := Metaobject{ID: g.ID, Handle: g.Handle, Type: g.Type, DisplayName: g.DisplayName}
	if g.Capabilities.Publishable != nil {
		m.Status = g.Capabilities.Publishable.Status
	}
	if len(g.Fields) > 0 {
		m.Fields = map[string]string{}
		for _, f := range g.Fields {
			if f.Value != nil {
				m.Fields[f.Key] = *f.Value
			}
		}
	}
	return m
}

// Metaobjects lists the entries of a type.
func (a *API) Metaobjects(ctx context.Context, typ string, first int) ([]Metaobject, error) {
	var out struct {
		M struct {
			Nodes []gqlMetaobject `json:"nodes"`
		} `json:"metaobjects"`
	}
	if err := a.c.Query(ctx, "Metaobjects", metaobjectsQuery, map[string]any{"type": typ, "first": first}, &out); err != nil {
		return nil, err
	}
	ms := make([]Metaobject, len(out.M.Nodes))
	for i, n := range out.M.Nodes {
		ms[i] = n.value()
	}
	return ms, nil
}

// MetaobjectByID reads one entry.
func (a *API) MetaobjectByID(ctx context.Context, id string) (Metaobject, error) {
	var out struct {
		M *gqlMetaobject `json:"metaobject"`
	}
	if err := a.c.Query(ctx, "MetaobjectByID", metaobjectByIDQuery, map[string]any{"id": id}, &out); err != nil {
		return Metaobject{}, err
	}
	if out.M == nil {
		return Metaobject{}, userErr("there is no metaobject %s", id)
	}
	return out.M.value(), nil
}

// CreateMetaobject makes a draft entry.
func (a *API) CreateMetaobject(ctx context.Context, typ, handle string, fields map[string]string) (Metaobject, error) {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	fs := make([]map[string]any, len(keys))
	for i, k := range keys {
		fs[i] = map[string]any{"key": k, "value": fields[k]}
	}
	in := map[string]any{"type": typ, "fields": fs, "capabilities": map[string]any{"publishable": map[string]any{"status": "DRAFT"}}}
	if handle != "" {
		in["handle"] = handle
	}
	var out struct {
		R struct {
			M      *gqlMetaobject `json:"metaobject"`
			Errors userErrors     `json:"userErrors"`
		} `json:"metaobjectCreate"`
	}
	if err := a.c.Query(ctx, "CreateMetaobject", createMetaobjectMutation, map[string]any{"metaobject": in}, &out); err != nil {
		return Metaobject{}, err
	}
	if err := out.R.Errors.err("the " + typ); err != nil {
		return Metaobject{}, err
	}
	if out.R.M == nil {
		return Metaobject{}, fmt.Errorf("Shopify made no %s", typ)
	}
	m := out.R.M.value()
	m.Type, m.Status = typ, "DRAFT"
	return m, nil
}

// PublishMetaobject makes a draft entry active.
func (a *API) PublishMetaobject(ctx context.Context, id string) error {
	var out struct {
		R struct {
			Errors userErrors `json:"userErrors"`
		} `json:"metaobjectUpdate"`
	}
	in := map[string]any{"capabilities": map[string]any{"publishable": map[string]any{"status": "ACTIVE"}}}
	if err := a.c.Query(ctx, "UpdateMetaobject", publishMetaobjectMutation, map[string]any{"id": id, "metaobject": in}, &out); err != nil {
		return err
	}
	return out.R.Errors.err("the publish")
}

// MetaobjectByHandle finds an entry by its handle. ok is false when there is none.
func (a *API) MetaobjectByHandle(ctx context.Context, typ, handle string) (Metaobject, bool, error) {
	var out struct {
		M *gqlMetaobject `json:"metaobjectByHandle"`
	}
	if err := a.c.Query(ctx, "MetaobjectByHandle", metaobjectByHandleQuery, map[string]any{"type": typ, "handle": handle}, &out); err != nil {
		return Metaobject{}, false, err
	}
	if out.M == nil {
		return Metaobject{}, false, nil
	}
	return out.M.value(), true, nil
}

// ProductByTitle finds a product with exactly this title, with no case.
func (a *API) ProductByTitle(ctx context.Context, title string) (CreatedProduct, bool, error) {
	var out struct {
		P struct {
			Nodes []CreatedProduct `json:"nodes"`
		} `json:"products"`
	}
	if err := a.c.Query(ctx, "ProductsByTitle", productsByTitleQuery, map[string]any{"query": "title:" + strconv.Quote(title)}, &out); err != nil {
		return CreatedProduct{}, false, err
	}
	for _, p := range out.P.Nodes {
		if strings.EqualFold(strings.TrimSpace(p.Title), strings.TrimSpace(title)) {
			return p, true, nil
		}
	}
	return CreatedProduct{}, false, nil
}

// already is the answer for a request to make what is there.
func already(what, id, status string) string {
	return fmt.Sprintf("Already there: %s (%s, %s). Do not make it again. Go on to the next step.", what, strings.ToLower(status), id)
}
