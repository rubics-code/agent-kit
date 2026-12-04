package inbox

import (
	"errors"
	"testing"
	"time"

	"github.com/rubics-code/agent-kit/kit/internal/kittest"
)

func TestARequestIsDecidedOnce(t *testing.T) {
	s, err := New(kittest.Open(t, kittest.DSN(t)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	q := Request{ID: "c1", CallID: "call-1", AskedBy: "brewer@example.com", SessionID: "s1", Tool: "put_beer", Title: "Add a new beer: X", Summary: "Add X", ArgsHash: "sha256:a", Args: map[string]any{"name": "X"}}
	if err := s.Add(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(t.Context(), q); err != nil {
		t.Fatalf("a second Add of the same request: %v", err)
	}
	if err := s.SetResult(t.Context(), "call-1", "early"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(t.Context(), "c1"); got.State != Pending || got.Result != "" || got.Args["name"] != "X" {
		t.Fatalf("a pending request keeps no result: %+v", got)
	}
	if old, _ := s.Older(t.Context(), now.Add(time.Hour)); len(old) != 1 {
		t.Fatalf("%v", old)
	}
	if err := s.Decide(t.Context(), "c1", Approved, "owner@example.com", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Decide(t.Context(), "c1", Rejected, "owner@example.com", ""); !errors.Is(err, ErrDecided) {
		t.Fatalf("a second decision: %v", err)
	}
	if err := s.Decide(t.Context(), "nope", Approved, "x", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown request: %v", err)
	}
	_ = s.SetResult(t.Context(), "call-1", "Done.")
	got, _ := s.Get(t.Context(), "c1")
	if got.State != Approved || got.DecidedBy != "owner@example.com" || got.Result != "Done." {
		t.Fatalf("%+v", got)
	}
	if l, _ := s.List(t.Context(), now.Add(-time.Hour)); len(l) != 1 {
		t.Fatalf("a request decided in the window is listed: %v", l)
	}
	if l, _ := s.List(t.Context(), now.Add(time.Hour)); len(l) != 0 {
		t.Fatalf("an older decision is not listed: %v", l)
	}
}
