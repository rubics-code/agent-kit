package inbox

import (
	"encoding/json"
	"log/slog"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"

	"github.com/rubics-code/agent-kit/kit/approval"
)

// Recorder is a runner plugin. It records each request that a gated tool
// makes, the decision on it, and the tool's answer after the decision.
func (s *Store) Recorder() (*plugin.Plugin, error) {
	return plugin.New(plugin.Config{
		Name: "kit-inbox",
		OnEventCallback: func(ic agent.InvocationContext, ev *session.Event) (*session.Event, error) {
			if ev == nil || ev.Content == nil {
				return nil, nil
			}
			for _, p := range ev.Content.Parts {
				switch {
				case p.FunctionCall != nil && p.FunctionCall.Name == toolconfirmation.FunctionCallName:
					s.record(ic, p.FunctionCall)
				case p.FunctionResponse != nil && p.FunctionResponse.Name != toolconfirmation.FunctionCallName:
					if text := resultText(p.FunctionResponse.Response); text != "" {
						if err := s.SetResult(ic, p.FunctionResponse.ID, text); err != nil {
							slog.Warn("inbox: the result was not kept", "err", err)
						}
					}
				}
			}
			return nil, nil
		},
		BeforeRunCallback: func(ic agent.InvocationContext) (*genai.Content, error) {
			c := ic.UserContent()
			if c == nil {
				return nil, nil
			}
			by, ok := DeciderFrom(ic)
			if !ok {
				by = Speaker(ic, ic.Session().UserID())
			}
			for _, p := range c.Parts {
				fr := p.FunctionResponse
				if fr == nil || fr.Name != toolconfirmation.FunctionCallName {
					continue
				}
				state, reason := Rejected, ""
				if ok, _ := fr.Response["confirmed"].(bool); ok {
					state = Approved
				}
				if pl, ok := fr.Response["payload"].(map[string]any); ok {
					reason, _ = pl["reason"].(string)
				}
				if err := s.Decide(ic, fr.ID, state, by, reason); err != nil && err != ErrDecided && err != ErrNotFound {
					slog.Warn("inbox: the decision was not kept", "err", err)
				}
			}
			return nil, nil
		},
	})
}

func (s *Store) record(ic agent.InvocationContext, fc *genai.FunctionCall) {
	b, err := json.Marshal(fc.Args["toolConfirmation"])
	if err != nil {
		return
	}
	var tc struct {
		Payload approval.Approval `json:"payload"`
	}
	if json.Unmarshal(b, &tc) != nil || tc.Payload.ArgsHash == "" {
		return
	}
	callID := ""
	if orig, err := toolconfirmation.OriginalCallFrom(fc); err == nil {
		callID = orig.ID
	}
	sess := ic.Session()
	asker := Speaker(ic, sess.UserID())
	q := Request{ID: fc.ID, CallID: callID, App: sess.AppName(), AskedBy: asker, SessionUser: sess.UserID(), SessionID: sess.ID(), Tool: tc.Payload.Tool,
		Title: tc.Payload.Title, Summary: tc.Payload.Summary, ArgsHash: tc.Payload.ArgsHash, Args: tc.Payload.Args}
	if err := s.Add(ic, q); err != nil {
		slog.Warn("inbox: the request was not kept", "err", err)
	}
}

// resultText gives the text of a tool's answer, or "" for the answer that
// says it waits.
func resultText(r map[string]any) string {
	if st, _ := r["status"].(string); st == "waiting for approval" {
		return ""
	}
	if t, ok := r["result"].(string); ok {
		return t
	}
	if e, ok := r["error"].(string); ok {
		return e
	}
	b, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	return string(b)
}
