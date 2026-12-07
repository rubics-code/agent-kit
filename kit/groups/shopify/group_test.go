package shopify

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rubics-code/agent-kit/kit/fakes"
	"github.com/rubics-code/agent-kit/kit/group"
	"github.com/rubics-code/agent-kit/kit/internal/kittest"
	"github.com/rubics-code/agent-kit/kit/policy"
	"github.com/rubics-code/agent-kit/kit/secrets"
)

const dev = "example-dev.myshopify.com"

func testPolicy(t *testing.T, stores ...string) policy.Policy {
	t.Helper()
	b := `{"agent":"Example","operator":"Sam","shopify":{"stores":[` + quoteAll(stores) + `]}}`
	p, err := policy.Parse([]byte(b))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func quoteAll(ss []string) string {
	q := make([]string, len(ss))
	for i, s := range ss {
		q[i] = `"` + s + `"`
	}
	return strings.Join(q, ",")
}

func client(f *fakes.Shopify, store string) *Client {
	return &Client{Store: store, ClientID: fakes.ShopifyClientID, ClientSecret: fakes.ShopifyClientSecret, HTTP: f.HTTPClient()}
}

func harness(t *testing.T, c *Client, pol policy.Policy, m *kittest.Model) *kittest.Harness {
	t.Helper()
	asm, err := group.Assemble([]group.Group{Group}, group.Services{"shopify": c}, secrets.None, pol, group.Enable{Has: func(string) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	return kittest.New(t, m, asm.Tools, kittest.Config{})
}

func TestReadsTheProductsWithNoApproval(t *testing.T) {
	f := fakes.NewShopify(t)
	h := harness(t, client(f, dev), testPolicy(t, dev),
		kittest.Script(kittest.Call(kittest.Fn("p", "shopify_list_products", map[string]any{"query": "title:Oasis"})), kittest.Text("ok")))
	evs := h.Say("what Oasis do we sell?")
	r := kittest.Responses(evs)["shopify_list_products"][0]
	ps, _ := r["products"].([]any)
	if len(kittest.Confirmations(evs)) != 0 || r["error"] != nil || len(ps) != 1 || !strings.Contains(kittest.AllText(evs), "OAS-16") {
		t.Fatalf("%v", r)
	}
	if got := f.Calls(); len(got) != 2 || got[0].Operation != "token" || got[1].Operation != "Products" || got[1].Store != dev {
		t.Fatalf("%+v", got)
	}
}

func TestRefusesAStoreThatIsNotInThePolicyBeforeAnyCall(t *testing.T) {
	for name, pol := range map[string]policy.Policy{
		"other store": testPolicy(t, dev),
		"empty list":  testPolicy(t),
	} {
		f := fakes.NewShopify(t)
		h := harness(t, client(f, "example-co.myshopify.com"), pol,
			kittest.Script(kittest.Call(kittest.Fn("p", "shopify_list_products", map[string]any{})), kittest.Text("ok")))
		all := kittest.AllText(h.Say("products?"))
		if len(f.Calls()) != 0 || !strings.Contains(all, "not in the agent's policy list of Shopify stores") {
			t.Fatalf("%s: %v %s", name, f.Calls(), all)
		}
	}
}

func TestTheGuardComparesTheStoreWithNoCaseOrSpace(t *testing.T) {
	c := (&Client{Store: " Example-Dev.myshopify.com "}).guarded([]string{dev})
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	c = (&Client{Store: dev + ".evil.example"}).guarded([]string{dev})
	if err := c.Check(); !errors.Is(err, ErrStoreNotAllowed) {
		t.Fatal(err)
	}
}

func TestGetsOneTokenForManyCallsAndANewOneWhenItExpires(t *testing.T) {
	f := fakes.NewShopify(t)
	api := NewAPI(client(f, dev), []string{dev})
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	api.c.now = func() time.Time { return now }
	for range 2 {
		if _, err := api.Locations(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(24 * time.Hour)
	if _, err := api.Locations(t.Context()); err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, c := range f.Calls() {
		ops = append(ops, c.Operation)
	}
	if want := []string{"token", "Locations", "Locations", "token", "Locations"}; !reflect.DeepEqual(ops, want) {
		t.Fatal(ops)
	}
}

func TestUsesAStaticTokenWithNoGrant(t *testing.T) {
	f := fakes.NewShopify(t)
	api := NewAPI(&Client{Store: dev, Token: fakes.ShopifyToken, HTTP: f.HTTPClient()}, []string{dev})
	if _, err := api.Locations(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.Calls(); len(got) != 1 || got[0].Operation != "Locations" {
		t.Fatalf("%+v", got)
	}
}

func TestShowsAShopifyErrorAndABadSecret(t *testing.T) {
	f := fakes.NewShopify(t)
	c := client(f, dev)
	c.ClientSecret = "wrong"
	if _, err := NewAPI(c, []string{dev}).Locations(t.Context()); err == nil || !strings.Contains(err.Error(), "token request failed") || strings.Contains(err.Error(), "wrong") {
		t.Fatal(err)
	}
	api := NewAPI(&Client{Store: dev, Token: "bad", HTTP: f.HTTPClient()}, []string{dev})
	if _, err := api.Locations(t.Context()); err == nil || !strings.Contains(err.Error(), "Shopify (401)") {
		t.Fatal(err)
	}
}

func TestGivesTheStockAtEachLocation(t *testing.T) {
	f := fakes.NewShopify(t)
	ss, _, err := NewAPI(client(f, dev), []string{dev}).Inventory(t.Context(), pageArgs{Query: "sku:OAS-16"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Level{{Location: "Taproom", Available: 3, OnHand: 3}, {Location: "Cold room", Available: 10, OnHand: 10}}
	if len(ss) != 1 || ss[0].SKU != "OAS-16" || !reflect.DeepEqual(ss[0].Levels, want) {
		t.Fatalf("%+v", ss)
	}
}

// The first order is at 00:30 on 1 November in Sydney, which is 31 October in
// UTC. The range must use the store's time zone.
func TestListsTheOrdersOfARangeInTheStoresTimeZone(t *testing.T) {
	f := fakes.NewShopify(t)
	api := NewAPI(client(f, dev), []string{dev})
	names := func(a ordersArgs) []string {
		t.Helper()
		os, _, err := api.Orders(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, o := range os {
			out = append(out, o.Name)
		}
		return out
	}
	if got := names(ordersArgs{From: "2026-11-01", To: "2026-11-30"}); !reflect.DeepEqual(got, []string{"#1001", "#1002"}) {
		t.Fatal(got)
	}
	if got := names(ordersArgs{From: "2026-11-01", To: "2026-12-01", Source: "pos"}); !reflect.DeepEqual(got, []string{"#1001", "#1003"}) {
		t.Fatal(got)
	}
	os, _, _ := api.Orders(t.Context(), ordersArgs{From: "2026-11-01", To: "2026-11-01"})
	if len(os) != 1 || os[0].Location != "Taproom" || os[0].Lines[0].Quantity != 2 || os[0].Total.Amount != "13.00" || os[0].Total.Currency != "AUD" {
		t.Fatalf("%+v", os)
	}
}

// OrdersBetween reads each page, with exact times: #1001 is at 00:30 on 1
// November in Sydney, so a start at 00:31 leaves it out.
func TestReadsEachOrderBetweenTwoTimes(t *testing.T) {
	f := fakes.NewShopify(t)
	syd, _ := time.LoadLocation("Australia/Sydney")
	for i := range 60 {
		f.Orders = append(f.Orders, fakes.ShopifyOrder{Name: fmt.Sprintf("#2%03d", i), CreatedAt: time.Date(2026, 11, 20, 12, i, 0, 0, syd), Source: "pos", Total: "6.50",
			Lines: []fakes.ShopifyLine{{Title: "Oasis", VariantTitle: "Schooner", Quantity: 1, Amount: "6.50"}}})
	}
	api := NewAPI(client(f, dev), []string{dev})
	os, err := api.OrdersBetween(t.Context(), time.Date(2026, 11, 1, 0, 31, 0, 0, syd), time.Date(2026, 12, 1, 0, 0, 0, 0, syd), "pos")
	if err != nil {
		t.Fatal(err)
	}
	if len(os) != 60 || os[0].Lines[0].VariantTitle != "Schooner" {
		t.Fatalf("%d orders: %+v", len(os), os[0])
	}
	if _, err := api.OrdersBetween(t.Context(), time.Date(2026, 12, 1, 0, 0, 0, 0, syd), time.Date(2026, 11, 1, 0, 0, 0, 0, syd), "pos"); err == nil {
		t.Fatal("want an error for an end before the start")
	}
}

func TestRefusesABadDateRange(t *testing.T) {
	syd, _ := time.LoadLocation("Australia/Sydney")
	for _, c := range [][3]string{{"2026-11-31", "2026-12-01", ""}, {"2026-12-02", "2026-12-01", ""}, {"2026-11-01", "2026-11-02", "phone"}} {
		if _, err := OrderSearch(c[0], c[1], c[2], syd); err == nil {
			t.Errorf("%v: want an error", c)
		}
	}
	q, err := OrderSearch("2026-11-01", "2026-11-30", "pos", syd)
	if err != nil || q != "created_at:>='2026-11-01T00:00:00+11:00' created_at:<'2026-12-01T00:00:00+11:00' source_name:pos" {
		t.Fatal(q, err)
	}
}

func TestPagesThroughALongList(t *testing.T) {
	f := fakes.NewShopify(t)
	api := NewAPI(client(f, dev), []string{dev})
	ss, page, err := api.Inventory(t.Context(), pageArgs{First: 2})
	if err != nil || len(ss) != 2 || !page.HasNextPage {
		t.Fatal(ss, page, err)
	}
	ss, page, err = api.Inventory(t.Context(), pageArgs{First: 2, After: page.EndCursor})
	if err != nil || len(ss) != 1 || ss[0].SKU != "HAZ-375" || page.HasNextPage {
		t.Fatal(ss, page, err)
	}
}

func TestIsOnWithTheStoreAndATokenOrTheAppKeys(t *testing.T) {
	for keys, want := range map[string]bool{
		"":                                  false,
		"SHOPIFY_STORE":                     false,
		"SHOPIFY_STORE SHOPIFY_CLIENT_ID":   false,
		"SHOPIFY_STORE SHOPIFY_ADMIN_TOKEN": true,
		"SHOPIFY_CLIENT_ID SHOPIFY_CLIENT_SECRET":               false,
		"SHOPIFY_STORE SHOPIFY_CLIENT_ID SHOPIFY_CLIENT_SECRET": true,
	} {
		held := strings.Fields(keys)
		st, err := group.ReviewGroup(Group, group.EnableEnv{Has: func(k string) bool { return slices.Contains(held, k) }}, "")
		if err != nil || st.Enabled != want {
			t.Errorf("%q: enabled %v, want %v (%v)", keys, st.Enabled, want, err)
		}
	}
}

func TestEachWriteNeedsApprovalAndNoReadDoes(t *testing.T) {
	cat, err := Group.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	writes := []string{SetStockTool, AddStockTool, CreateProductTool, PublishProductTool, CreateMetaobjectTool, PublishMetaobjectTool}
	for _, m := range cat {
		if want := slices.Contains(writes, m.Name); m.Approval != want {
			t.Errorf("%s: approval %v, want %v", m.Name, m.Approval, want)
		}
	}
	if len(cat) != 14 {
		t.Fatalf("%d tools", len(cat))
	}
}

func TestNamesTheMissingScopeOnAccessDenied(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"Access denied for metaobjectDefinitionByType field.","extensions":{"code":"ACCESS_DENIED"}}]}`))
	}))
	defer srv.Close()
	f := fakes.NewShopify(t)
	c := &Client{Store: dev, Token: "x", HTTP: f.HTTPClient()}
	c.HTTP = &http.Client{Transport: rewriteTo(srv.URL)}
	_, err := NewAPI(c, []string{dev}).Definition(t.Context(), "beer")
	if err == nil || !strings.Contains(err.Error(), "does not have the scope read_metaobject_definitions") || !strings.Contains(err.Error(), "Do not say that the data is not there") {
		t.Fatal(err)
	}
}

type rewriteTo string

func (u rewriteTo) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(string(u), "http://")
	return http.DefaultTransport.RoundTrip(r)
}
