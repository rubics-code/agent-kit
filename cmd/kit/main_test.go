package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write docs/catalog.md")

const docPath = "../../docs/catalog.md"

// The catalog in the docs must match the code. Run
// `go test ./cmd/kit -update` to write it again.
func TestTheCatalogDocIsCurrent(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"catalog"}, &out); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(docPath, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(doc, out.Bytes()) {
		t.Fatal("docs/catalog.md is not current. Run: go run ./cmd/kit catalog > docs/catalog.md")
	}
}

func TestTheJSONCatalogNamesEachToolsScopes(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"catalog", "-json"}, &out); err != nil {
		t.Fatal(err)
	}
	var c Catalog
	if err := json.Unmarshal(out.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range c.Groups {
		for _, tm := range g.Tools {
			if len(tm.Scopes) == 0 || tm.Group != g.ID {
				t.Fatalf("%s: %+v", g.ID, tm)
			}
			found = found || (g.ID == "shopify" && tm.Approval && tm.Access == "write")
		}
	}
	if !found {
		t.Fatal("no Shopify write tool")
	}
}

func TestAnUnknownCommandIsAnError(t *testing.T) {
	if err := run([]string{"nope"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "Usage") {
		t.Fatalf("got %v", err)
	}
}
