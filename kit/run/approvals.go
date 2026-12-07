package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/server/authn"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/rubics-code/agent-kit/kit/a2ui"
	"github.com/rubics-code/agent-kit/kit/approval"
	"github.com/rubics-code/agent-kit/kit/identity"
	"github.com/rubics-code/agent-kit/kit/inbox"
)

// DefaultApprovalTTL is how long a request waits before it expires.
const DefaultApprovalTTL = 7 * 24 * time.Hour

// caller gives the signed-in person's email, or "" on a laptop.
func caller(ctx context.Context) string {
	if c, ok := authn.CallerFromContext(ctx); ok {
		return c.UserID
	}
	return ""
}

// checked is true when the agent checks roles.
func (a *Agent) checked() bool { return a.access != nil && a.access.on }

// waitsFor names the roles that may approve a tool, for the words "waits
// for an owner". It is "" when the person who asks approves.
func (a *Agent) waitsFor(tool string) string {
	if a.access == nil {
		return ""
	}
	roles := a.access.rules.Approvers(tool, a.access.groupOf[tool])
	if len(roles) == 0 {
		return ""
	}
	return "an " + strings.Join(roles, " or an ")
}

// mayDecide returns nil when the person may approve (or reject) the request.
// The person who asked may always reject (withdraw) it.
func (a *Agent) mayDecide(ctx context.Context, who string, q inbox.Request, approve bool) error {
	if !a.checked() {
		// Without roles, only the person who asked decides, or the local
		// operator on a laptop.
		if p, ok := identity.FromContext(ctx); ok && !p.Local && who != q.AskedBy {
			return errors.New("only the person who asked may decide this request")
		}
		return nil
	}
	role := a.access.role(ctx, who)
	if a.access.rules.MayApprove(role, q.Tool, a.access.groupOf[q.Tool]) {
		return nil
	}
	if !approve && who == q.AskedBy {
		return nil
	}
	if w := a.waitsFor(q.Tool); w != "" {
		return fmt.Errorf("only %s may approve this request. It waits in Approvals", w)
	}
	return errors.New("you may not decide this request")
}

// approvalRights is an A2A interceptor. It refuses an answer to a request
// from a person who may not give it, before the answer reaches the session,
// so the request stays open for the person who may.
type approvalRights struct {
	a2asrv.PassthroughCallInterceptor
	a *Agent
}

func (r approvalRights) Before(ctx context.Context, _ *a2asrv.CallContext, req *a2asrv.Request) (context.Context, any, error) {
	if !r.a.checked() || req == nil {
		return ctx, nil, nil
	}
	m, ok := req.Payload.(*a2a.SendMessageRequest)
	if !ok || m == nil || m.Message == nil {
		return ctx, nil, nil
	}
	who := caller(ctx)
	for _, p := range m.Message.Parts {
		for _, d := range a2ui.Decisions(p) {
			q, err := r.a.inbox.Get(ctx, d.ID)
			if errors.Is(err, inbox.ErrNotFound) {
				continue
			}
			if err != nil {
				return ctx, nil, err
			}
			if err := r.a.mayDecide(ctx, who, q, d.Approve); err != nil {
				return ctx, nil, fmt.Errorf("%w: %s", a2a.ErrUnauthorized, err.Error())
			}
		}
	}
	return ctx, nil, nil
}

// delegate is the scope guard's check for an answer in the session of
// another user. Only the approvals inbox starts such a run (decide). The
// check runs when the tool runs, so a role that changed after the request
// counts.
func (a *Agent) delegate(ctx agent.Context, p *identity.Principal, tool string) string {
	by, ok := inbox.DeciderFrom(ctx)
	if !ok {
		return "this session belongs to another user"
	}
	if tc := ctx.ToolConfirmation(); tc == nil || !tc.Confirmed {
		return "" // a rejection runs no tool; the Kit also rejects expired requests
	}
	if by != p.ID {
		return "the person who answered is not the person who decided"
	}
	if !a.checked() {
		return "only the person who asked may approve this request"
	}
	if !a.access.rules.MayApprove(a.access.role(ctx, p.ID), tool, a.access.groupOf[tool]) {
		return fmt.Sprintf("the role of %s may not approve %s", p.ID, tool)
	}
	asker := inbox.Speaker(ctx, ctx.UserID())
	if !a.access.allows(a.access.role(ctx, asker), tool) {
		return fmt.Sprintf("the role of %s, who asked, may not use %s", asker, tool)
	}
	return ""
}

// ApprovalView is one request as a person sees it in the inbox.
type ApprovalView struct {
	inbox.Request
	MayApprove bool   `json:"mayApprove"`
	Mine       bool   `json:"mine"`
	WaitsFor   string `json:"waitsFor,omitempty"`
}

// decide sends a decision into the session of the person who asked, as the
// answer to the confirmation. The gated tool runs there.
func (a *Agent) decide(ctx context.Context, q inbox.Request, approve bool, who, reason string) (string, error) {
	if who == "" {
		who = "operator"
	}
	payload := map[string]any{"argsHash": q.ArgsHash, "decidedBy": who}
	if reason != "" {
		payload["reason"] = reason
	}
	msg := &genai.Content{Role: genai.RoleUser, Parts: []*genai.Part{{FunctionResponse: &genai.FunctionResponse{
		ID: q.ID, Name: toolconfirmation.FunctionCallName, Response: map[string]any{"confirmed": approve, "payload": payload},
	}}}}
	var reply strings.Builder
	// The tool runs as the person who asked, in the session of the request.
	run := inbox.WithSpeaker(inbox.WithDecider(ctx, who), q.AskedBy)
	for ev, err := range a.Runner.Run(run, q.RunUser(), q.SessionID, msg, agent.RunConfig{}) {
		if err != nil {
			return reply.String(), err
		}
		if ev == nil || ev.Content == nil || ev.Partial || ev.Author == "user" {
			continue
		}
		for _, p := range ev.Content.Parts {
			if p.Text != "" && !p.Thought {
				reply.WriteString(p.Text)
			}
		}
	}
	return reply.String(), nil
}

// expire rejects each request that waited longer than the TTL, so that the
// session of the person who asked gets the answer.
func (a *Agent) expire(ctx context.Context) {
	ttl := a.cfg.ApprovalTTL
	if ttl <= 0 {
		ttl = DefaultApprovalTTL
	}
	old, err := a.inbox.Older(ctx, a.now().Add(-ttl))
	if err != nil {
		return
	}
	days := int(ttl.Hours() / 24)
	reason := fmt.Sprintf("the request expired after %d days", days)
	for _, q := range old {
		if a.inbox.Decide(ctx, q.ID, inbox.Expired, "kit", reason) == nil {
			_, _ = a.decide(ctx, q, false, "kit", reason)
		}
	}
}

func (a *Agent) now() time.Time {
	if a.cfg.Now != nil {
		return a.cfg.Now()
	}
	return time.Now()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// listApprovals answers GET /kit/approvals: the open requests that the
// person may decide or asked for, and the ones decided in the last week.
func (a *Agent) listApprovals(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a.expire(ctx)
	who := caller(ctx)
	all, err := a.inbox.List(ctx, a.now().Add(-7*24*time.Hour))
	if err != nil {
		http.Error(w, "the requests could not be read", http.StatusInternalServerError)
		return
	}
	out := []ApprovalView{}
	waiting := 0
	for _, q := range all {
		v := ApprovalView{Request: q, Mine: q.AskedBy == who || !a.checked(), WaitsFor: a.waitsFor(q.Tool)}
		if !a.checked() {
			// On a laptop the session user is ADK's own name, not a person.
			v.AskedBy, v.DecidedBy = "", ""
		}
		v.MayApprove = a.mayDecide(ctx, who, q, true) == nil
		if !v.Mine && !v.MayApprove {
			continue
		}
		if q.State == inbox.Pending && v.MayApprove {
			waiting++
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": out, "waiting": waiting})
}

// decideApproval answers POST /kit/approvals/{id} with {"approve": bool,
// "reason": "..."}.
func (a *Agent) decideApproval(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var body struct {
		Approve bool   `json:"approve"`
		Reason  string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "send {\"approve\": true or false}", http.StatusBadRequest)
		return
	}
	a.expire(ctx)
	q, err := a.inbox.Get(ctx, r.PathValue("id"))
	if errors.Is(err, inbox.ErrNotFound) {
		http.Error(w, "there is no such request", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "the request could not be read", http.StatusInternalServerError)
		return
	}
	if q.State != inbox.Pending {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "the request was decided already", "request": q})
		return
	}
	who := caller(ctx)
	if err := a.mayDecide(ctx, who, q, body.Approve); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	reply, err := a.decide(ctx, q, body.Approve, who, strings.TrimSpace(body.Reason))
	if err != nil {
		http.Error(w, "the agent failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	q, _ = a.inbox.Get(ctx, q.ID)
	writeJSON(w, http.StatusOK, map[string]any{"request": q, "reply": reply})
}

// cardView tells the approval card whether the person who sees it may
// approve it, and whom it waits for.
func (a *Agent) cardView(ctx context.Context, ap approval.Approval) a2ui.CardView {
	who := caller(ctx)
	if c, ok := a2asrv.CallContextFrom(ctx); ok && who == "" && c.User != nil {
		who = c.User.Name
	}
	// The card shows in the viewer's own session, so the viewer asked.
	q := inbox.Request{Tool: ap.Tool, AskedBy: who}
	return a2ui.CardView{MayApprove: a.mayDecide(ctx, who, q, true) == nil, WaitsFor: a.waitsFor(ap.Tool)}
}
