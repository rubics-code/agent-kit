package a2ui

import "testing"

func TestShowsANestedArgumentAsJSON(t *testing.T) {
	es := Entries(map[string]any{"changes": []any{map[string]any{"from": 6, "to": 5}}, "fields": map[string]any{"where": "Shop & bar"}, "reason": "count"})
	if es[0].Value != `[{"from":6,"to":5}]` || es[1].Value != `{"where":"Shop & bar"}` || es[2].Value != "count" {
		t.Fatalf("%+v", es)
	}
}
