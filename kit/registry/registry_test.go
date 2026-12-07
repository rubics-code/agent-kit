package registry_test

import (
	"strings"
	"testing"

	"github.com/rubics-code/agent-kit/kit/group"
	_ "github.com/rubics-code/agent-kit/kit/groups/all"
	"github.com/rubics-code/agent-kit/kit/registry"
)

func TestTheKitGroupsAreRegistered(t *testing.T) {
	var ids []string
	for _, g := range registry.All() {
		ids = append(ids, g.ID)
	}
	got := strings.Join(ids, ",")
	if got != "cloudflare,infisical,mxroute,openrouter,registrar,shopify" {
		t.Fatalf("registered: %s", got)
	}
}

func TestPickKeepsTheOrderOfTheIds(t *testing.T) {
	gs, err := registry.Pick("shopify", "mxroute")
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 2 || gs[0].ID != "shopify" || gs[1].ID != "mxroute" {
		t.Fatalf("%+v", gs)
	}
}

func TestPickRefusesAnUnknownId(t *testing.T) {
	_, err := registry.Pick("shopify", "shopfy")
	if err == nil || !strings.Contains(err.Error(), `"shopfy"`) || !strings.Contains(err.Error(), "shopify") {
		t.Fatalf("got %v", err)
	}
}

func TestPickRefusesAnIdTwoTimes(t *testing.T) {
	if _, err := registry.Pick("shopify", "shopify"); err == nil {
		t.Fatal("no error")
	}
}

func TestRegisterRefusesASecondGroupWithTheSameId(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	registry.Register(group.Group{ID: "shopify"})
}

func TestACompanyGroupIsListedNextToTheKitGroups(t *testing.T) {
	registry.Register(group.New(group.Def[struct{}]{ID: "zz-test-inventory", Name: "Inventory"}))
	all := registry.All()
	if all[len(all)-1].ID != "zz-test-inventory" {
		t.Fatalf("last: %s", all[len(all)-1].ID)
	}
}
