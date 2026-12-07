package shopify

import (
	"strings"
	"testing"

	"github.com/rubics-code/agent-kit/kit/fakes"
	"github.com/rubics-code/agent-kit/kit/internal/kittest"
)

func writer(t *testing.T, f *fakes.Shopify, name string, args map[string]any) *kittest.Harness {
	t.Helper()
	return harness(t, client(f, dev), testPolicy(t, dev), kittest.Script(kittest.Call(kittest.Fn("w", name, args)), kittest.Text("ok")))
}

func ops(f *fakes.Shopify) []string { return f.Ops() }

func TestAddsReceivedStockAfterApproval(t *testing.T) {
	f := fakes.NewShopify(t)
	h := writer(t, f, AddStockTool, map[string]any{"lines": []any{map[string]any{"sku": "OAS-375", "location": "cold room", "quantity": 96}}})
	evs := h.Say("96 cans of Oasis came in")
	cs := kittest.Confirmations(evs)
	if len(cs) != 1 {
		t.Fatal("want one approval: " + kittest.AllText(evs))
	}
	want := "Add received stock in Shopify:\n- Oasis - Can 375 mL (OAS-375) at Cold room: +96 (96 → 192)"
	if s := kittest.Summary(t, cs[0]); s != want || len(ops(f)) != 0 {
		t.Fatalf("%q %v", s, ops(f))
	}
	all := kittest.AllText(h.Approve(cs[0]))
	if f.Products[0].Variants[0].Stock["Cold room"] != 192 || !strings.Contains(all, "is now 192") {
		t.Fatal(all)
	}
}

func TestDoesNotSetStockThatChangedAfterTheRequest(t *testing.T) {
	f := fakes.NewShopify(t)
	h := writer(t, f, SetStockTool, map[string]any{"lines": []any{map[string]any{"sku": "OAS-375", "location": "Taproom", "quantity": 40}}})
	cs := kittest.Confirmations(h.Say("we counted 40"))
	if s := kittest.Summary(t, cs[0]); !strings.Contains(s, "Taproom: 48 → 40") || !strings.Contains(s, "reason: count") {
		t.Fatal(s)
	}
	f.Products[0].Variants[0].Stock["Taproom"] = 45 // a sale at the bar
	h.Approve(cs[0])
	if f.Products[0].Variants[0].Stock["Taproom"] != 45 || len(ops(f)) != 0 {
		t.Fatalf("a stale approval wrote: %v", ops(f))
	}
}

func TestSetsAStockCountAfterApproval(t *testing.T) {
	f := fakes.NewShopify(t)
	h := writer(t, f, SetStockTool, map[string]any{"reason": "count", "lines": []any{
		map[string]any{"sku": "OAS-375", "location": "Taproom", "quantity": 40},
		map[string]any{"sku": "HAZ-375", "location": "Taproom", "quantity": 20},
	}})
	cs := kittest.Confirmations(h.Say("counts"))
	h.Approve(cs[0])
	w := f.Writes()
	if f.Products[0].Variants[0].Stock["Taproom"] != 40 || f.Products[1].Variants[0].Stock["Taproom"] != 20 || len(w) != 1 || w[0].Op != "SetStock" {
		t.Fatalf("%v", w)
	}
	in, _ := w[0].Args["input"].(map[string]any)
	if in["reason"] != "cycle_count_available" || w[0].Args["key"] == "" {
		t.Fatalf("%v", w[0].Args)
	}
}

func TestExplainsAStockLineItCannotDoWithNoApproval(t *testing.T) {
	for _, c := range []struct {
		line map[string]any
		want string
	}{
		{map[string]any{"sku": "OAS-375", "location": "Garage", "quantity": 1}, "The locations are: Taproom, Cold room"},
		{map[string]any{"sku": "NOPE", "location": "Taproom", "quantity": 1}, "no variant with the SKU NOPE"},
		{map[string]any{"sku": "OAS-375", "location": "Taproom", "quantity": 0}, "must be more than 0"},
	} {
		f := fakes.NewShopify(t)
		evs := writer(t, f, AddStockTool, map[string]any{"lines": []any{c.line}}).Say("x")
		if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(kittest.AllText(evs), c.want) {
			t.Errorf("%v: %s", c.line, kittest.AllText(evs))
		}
	}
	f := fakes.NewShopify(t)
	f.Products[1].Variants[0].Untracked = true
	evs := writer(t, f, AddStockTool, map[string]any{"lines": []any{map[string]any{"sku": "HAZ-375", "location": "Taproom", "quantity": 1}}}).Say("x")
	if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(kittest.AllText(evs), "does not track the stock") {
		t.Fatal(kittest.AllText(evs))
	}
}

var cans = map[string]any{"title": "Night Swim Cans", "productType": "Beer", "optionName": "Format", "trackStock": true, "location": "Taproom",
	"variants": []any{map[string]any{"option": "Single can", "price": "7.00", "sku": "NS-375", "stock": 24}, map[string]any{"option": "4-pack", "price": "25.00"}}}

func TestMakesADraftProductAfterApproval(t *testing.T) {
	f := fakes.NewShopify(t)
	h := writer(t, f, CreateProductTool, cans)
	cs := kittest.Confirmations(h.Say("add the cans"))
	want := `Make the draft product "Night Swim Cans" (type Beer) in Shopify. It is on no sales channel until you publish it. Shopify counts its stock at Taproom.` +
		"\nFormat:\n- Single can: 7.00 AUD, SKU NS-375, stock 24\n- 4-pack: 25.00 AUD, stock 0"
	if s := kittest.Summary(t, cs[0]); s != want {
		t.Fatalf("%q", s)
	}
	h.Approve(cs[0])
	p := f.Products[len(f.Products)-1]
	if p.Title != "Night Swim Cans" || p.Status != "DRAFT" || len(p.Channels) != 0 || p.Variants[0].Stock["Taproom"] != 24 || p.Variants[1].Price != "25.00" {
		t.Fatalf("%+v", p)
	}
}

func TestAsksForAMissingPriceBeforeAnyApproval(t *testing.T) {
	f := fakes.NewShopify(t)
	evs := writer(t, f, CreateProductTool, map[string]any{"title": "Night Swim", "optionName": "Pour", "trackStock": false,
		"variants": []any{map[string]any{"option": "Pint", "price": ""}, map[string]any{"option": "Schooner", "price": "0"}}}).Say("x")
	all := kittest.AllText(evs)
	if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(all, "ask the person for the price of Pint") || !strings.Contains(all, "a price above 0 for Schooner") || len(ops(f)) != 0 {
		t.Fatal(all)
	}
	evs = writer(t, f, CreateProductTool, map[string]any{"title": "Cans", "optionName": "Format", "trackStock": true,
		"variants": []any{map[string]any{"option": "Can", "price": "7.00"}}}).Say("x")
	if !strings.Contains(kittest.AllText(evs), "the location of the stock") {
		t.Fatal(kittest.AllText(evs))
	}
}

func TestPublishesAProductToTheNamedChannels(t *testing.T) {
	f := fakes.NewShopify(t)
	f.Products = append(f.Products, fakes.ShopifyProduct{Title: "Night Swim", Status: "DRAFT", Variants: []fakes.ShopifyVariant{{Title: "Pint", Price: "12.00", Stock: map[string]int{}}}})
	id := "gid://shopify/Product/3"
	evs := writer(t, f, PublishProductTool, map[string]any{"productId": id, "channels": []any{"Shop app"}}).Say("x")
	if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(kittest.AllText(evs), "The channels are: Online Store, Point of Sale") {
		t.Fatal(kittest.AllText(evs))
	}
	h := writer(t, f, PublishProductTool, map[string]any{"productId": id, "channels": []any{"point of sale"}})
	cs := kittest.Confirmations(h.Say("put it on the POS"))
	if s := kittest.Summary(t, cs[0]); s != `Publish the product "Night Swim" to Point of Sale. Customers can buy it there. Its status changes from draft to active.` {
		t.Fatal(s)
	}
	h.Approve(cs[0])
	if p := f.Products[2]; p.Status != "ACTIVE" || len(p.Channels) != 1 || p.Channels[0] != "Point of Sale" {
		t.Fatalf("%+v", p)
	}
}

func TestAsksForEachRequiredFieldOfABeer(t *testing.T) {
	f := fakes.NewShopify(t)
	evs := writer(t, f, CreateMetaobjectTool, map[string]any{"type": "beer", "fields": map[string]any{"name": "Night Swim", "abv": "25"}}).Say("add Night Swim")
	all := kittest.AllText(evs)
	for _, want := range []string{"ask the person for Range number, Style, Liquid colour", "ABV (%): must be 20 or less", "Do not make up a value"} {
		if !strings.Contains(all, want) {
			t.Errorf("want %q in %s", want, all)
		}
	}
	if len(kittest.Confirmations(evs)) != 0 || len(ops(f)) != 0 {
		t.Fatal("no approval and no write for an incomplete beer")
	}
	evs = writer(t, f, CreateMetaobjectTool, map[string]any{"type": "beer", "fields": map[string]any{"name": "X", "number": "6", "style": "Sour", "abv": "4.2",
		"swatch": "#C2456E", "availability": "Online", "colour": "red"}}).Say("x")
	all = kittest.AllText(evs)
	if !strings.Contains(all, "Where to get it: must be one of: At the bar only, In the shop") || !strings.Contains(all, "colour is not a field of Beer") {
		t.Fatal(all)
	}
}

func TestMakesADraftBeerAndPublishesIt(t *testing.T) {
	f := fakes.NewShopify(t)
	h := writer(t, f, CreateMetaobjectTool, map[string]any{"type": "beer", "handle": "night-swim", "fields": map[string]any{
		"name": "Night Swim", "number": "6", "style": "Session Sour", "abv": "4.2%", "swatch": "#C2456E", "hops": "Galaxy, Citra", "pouring": "yes",
		"availability": "At the bar only"}})
	cs := kittest.Confirmations(h.Say("add Night Swim"))
	want := `Make the draft beer "night-swim" in Shopify. It is not on the website until you publish it.` +
		"\n- Name: Night Swim\n- Range number: 6\n- Style: Session Sour\n- ABV (%): 4.2\n- Hops: [\"Galaxy\",\"Citra\"]\n- Liquid colour: #C2456E\n- On tap now: true\n- Where to get it: At the bar only"
	if s := kittest.Summary(t, cs[0]); s != want {
		t.Fatalf("%q", s)
	}
	h.Approve(cs[0])
	m := f.Metaobjects[len(f.Metaobjects)-1]
	if m.Status != "DRAFT" || m.Fields["abv"] != "4.2" || m.Fields["hops"] != `["Galaxy","Citra"]` {
		t.Fatalf("%+v", m)
	}
	h = writer(t, f, PublishMetaobjectTool, map[string]any{"id": "gid://shopify/Metaobject/2"})
	cs = kittest.Confirmations(h.Say("publish it"))
	if s := kittest.Summary(t, cs[0]); s != `Publish the beer "Night Swim" (night-swim). The website shows it.` {
		t.Fatal(s)
	}
	h.Approve(cs[0])
	if f.Metaobjects[1].Status != "ACTIVE" {
		t.Fatal(f.Metaobjects[1])
	}
}

func TestDoesNotWriteWhenThePersonRejects(t *testing.T) {
	f := fakes.NewShopify(t)
	h := writer(t, f, CreateProductTool, cans)
	cs := kittest.Confirmations(h.Say("add the cans"))
	h.Reject(cs[0], "wrong price")
	if len(ops(f)) != 0 || len(f.Products) != 2 {
		t.Fatal(ops(f))
	}
}

func TestAnswersNothingToDoForAStockThatIsAlreadyRight(t *testing.T) {
	f := fakes.NewShopify(t)
	evs := writer(t, f, SetStockTool, map[string]any{"lines": []any{map[string]any{"sku": "OAS-375", "location": "Taproom", "quantity": 48}}}).Say("48")
	if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(kittest.AllText(evs), "Nothing to do: Oasis - Can 375 mL (OAS-375) at Taproom is already 48") {
		t.Fatal(kittest.AllText(evs))
	}
}

func TestDoesNotMakeABeerCardOrAProductThatIsThere(t *testing.T) {
	f := fakes.NewShopify(t)
	evs := writer(t, f, CreateMetaobjectTool, map[string]any{"type": "beer", "handle": "oasis", "fields": map[string]any{"name": "Oasis"}}).Say("x")
	if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(kittest.AllText(evs), "Already there: the beer") || !strings.Contains(kittest.AllText(evs), "Go on to the next step") {
		t.Fatal(kittest.AllText(evs))
	}
	evs = writer(t, f, CreateProductTool, map[string]any{"title": "oasis", "optionName": "Pour", "trackStock": false,
		"variants": []any{map[string]any{"option": "Pint", "price": "12.00"}}}).Say("x")
	if len(kittest.Confirmations(evs)) != 0 || !strings.Contains(kittest.AllText(evs), "Already there: the product") || len(ops(f)) != 0 {
		t.Fatal(kittest.AllText(evs))
	}
}
