package run

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/identity"
	"github.com/rubics-code/agent-kit/kit/internal/kittest"
)

// testDB is the database of one test: SQLite, or a new Postgres schema with
// KIT_TEST_POSTGRES.
func testDB(t *testing.T) string { return kittest.DSN(t) }

func TestOpensPostgresForAPostgresURL(t *testing.T) {
	for db, want := range map[string]bool{
		"postgres://u:p@h/d": true, "postgresql://h/d": true, "agent.db": false, "/tmp/postgres.db": false,
	} {
		if IsPostgres(db) != want {
			t.Fatalf("IsPostgres(%q) = %v", db, !want)
		}
	}
}

func TestAnErrorDoesNotShowThePostgresPassword(t *testing.T) {
	_, err := openDB("postgres://kit:very-secret-password@127.0.0.1:1/none?connect_timeout=1")
	if err == nil {
		t.Skip("a Postgres server answered on port 1")
	}
	if strings.Contains(err.Error(), "very-secret-password") {
		t.Fatalf("the error shows the password: %v", err)
	}
}

// A pending approval is in the database, so it survives a restart: a second
// agent on the same database runs the tool after the approval.
func TestAPendingApprovalSurvivesARestart(t *testing.T) {
	n := &notebook{}
	cfg := config(t, n)
	first, err := Build(t.Context(), cfg, credentials.Environ{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	const user = identity.OperatorID
	// The access guard needs a principal, as in Chat.
	ctx := identity.WithPrincipal(t.Context(), identity.LocalOperator(""))
	id := uuid.NewString()
	if _, err := first.Sessions.Create(ctx, &session.CreateRequest{AppName: first.appName, UserID: user, SessionID: id}); err != nil {
		t.Fatal(err)
	}
	var ask *genai.FunctionCall
	msg := genai.NewContentFromText("Write a note called Plants with the text: water on Friday.", genai.RoleUser)
	for ev, err := range first.Runner.Run(ctx, user, id, msg, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
		if ev.Content == nil {
			continue
		}
		for _, p := range ev.Content.Parts {
			if fc := p.FunctionCall; fc != nil && fc.Name == toolconfirmation.FunctionCallName {
				ask = fc
			}
		}
	}
	if ask == nil || len(n.writes) != 0 {
		t.Fatalf("want one pending approval and no write, got ask=%v writes=%v", ask, n.writes)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := Build(t.Context(), cfg, credentials.Environ{}, &strings.Builder{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	_, hash := approvalOf(ask)
	answer := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: ask.ID, Name: toolconfirmation.FunctionCallName, Response: map[string]any{"confirmed": true, "payload": map[string]any{"argsHash": hash}},
	}}}}
	for _, err := range second.Runner.Run(ctx, user, id, answer, agent.RunConfig{}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(n.writes) != 1 || n.writes[0].Title != "Plants" {
		t.Fatalf("after the restart and the approval, writes = %v", n.writes)
	}
}
