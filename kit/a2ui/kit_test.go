package a2ui

import (
	"testing"

	"github.com/rubics-code/agent-kit/kit/approval"
)

func TestShowsANestedArgumentAsJSON(t *testing.T) {
	es := Entries(map[string]any{"changes": []any{map[string]any{"from": 6, "to": 5}}, "fields": map[string]any{"where": "Shop & bar"}, "reason": "count"})
	if es[0].Value != `[{"from":6,"to":5}]` || es[1].Value != `{"where":"Shop & bar"}` || es[2].Value != "count" {
		t.Fatalf("%+v", es)
	}
}

func TestACardForAPersonWhoMayNotApproveSaysWhomItWaitsFor(t *testing.T) {
	ap := approval.Approval{Tool: "put_beer", Title: "Add a new beer: Night Swim", Summary: "Add the beer", ArgsHash: "sha256:x"}
	msgs := KitApprovalCard("c1", ap)
	annotate(msgs, CardView{MayApprove: false, WaitsFor: "an owner"})
	root := msgs[1].(M)["updateComponents"].(M)["components"].([]any)[0].(M)
	if root["mayApprove"] != false || root["waitsFor"] != "an owner" || root["title"] != "Add a new beer: Night Swim" {
		t.Fatalf("%v", root)
	}
	basic := BasicApprovalCard("c1", ap)
	annotate(basic, CardView{MayApprove: false})
	for _, c := range basic[1].(M)["updateComponents"].(M)["components"].([]any) {
		if c.(M)["id"] == "buttons" && len(c.(M)["children"].([]any)) != 1 {
			t.Fatalf("the basic card keeps only Reject: %v", c)
		}
	}
}
