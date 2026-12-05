package threads

import (
	"encoding/json"
	"fmt"
	"iter"
	"strings"
	"time"

	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool/toolconfirmation"
)

// Item is one entry of a thread as the console shows it. The kinds match the
// console's own items: user, agent, tool and approval.
type Item struct {
	Kind           string         `json:"kind"`
	ID             string         `json:"id"`
	At             int64          `json:"at"` // ms since 1970
	Text           string         `json:"text,omitempty"`
	Name           string         `json:"name,omitempty"`
	State          string         `json:"state,omitempty"`
	ConfirmationID string         `json:"confirmationId,omitempty"`
	Approval       map[string]any `json:"approval,omitempty"`
	Decision       string         `json:"decision,omitempty"`
}

// Items turns a session's events into console items.
func Items(events iter.Seq[*session.Event]) []Item {
	out := []Item{}
	callIndex := map[string]int{}     // tool call ID → item index
	approvalIndex := map[string]int{} // confirmation ID → item index
	for ev := range events {
		if ev == nil || ev.Content == nil || ev.Partial {
			continue
		}
		at := ev.Timestamp.UnixMilli()
		if ev.Timestamp.IsZero() {
			at = time.Now().UnixMilli()
		}
		for i, p := range ev.Content.Parts {
			id := fmt.Sprintf("%s-%d", ev.ID, i)
			switch {
			case p.Thought:
			case p.FunctionCall != nil && p.FunctionCall.Name == toolconfirmation.FunctionCallName:
				var tc struct {
					Payload map[string]any `json:"payload"`
				}
				b, _ := json.Marshal(p.FunctionCall.Args["toolConfirmation"])
				_ = json.Unmarshal(b, &tc)
				approvalIndex[p.FunctionCall.ID] = len(out)
				out = append(out, Item{Kind: "approval", ID: id, At: at, ConfirmationID: p.FunctionCall.ID, Approval: tc.Payload})
			case p.FunctionCall != nil:
				callIndex[p.FunctionCall.ID] = len(out)
				out = append(out, Item{Kind: "tool", ID: id, At: at, Name: p.FunctionCall.Name, State: "running"})
			case p.FunctionResponse != nil && p.FunctionResponse.Name == toolconfirmation.FunctionCallName:
				if n, ok := approvalIndex[p.FunctionResponse.ID]; ok {
					d := "rejected"
					if c, _ := p.FunctionResponse.Response["confirmed"].(bool); c {
						d = "approved"
					}
					out[n].Decision = d
				}
			case p.FunctionResponse != nil:
				if n, ok := callIndex[p.FunctionResponse.ID]; ok {
					out[n].State = toolState(p.FunctionResponse.Response)
				}
			case p.Text != "" && ev.Author == "user":
				out = append(out, Item{Kind: "user", ID: id, At: at, Text: p.Text})
			case p.Text != "":
				// One agent item for consecutive text of one reply.
				if l := len(out) - 1; l >= 0 && out[l].Kind == "agent" && strings.HasPrefix(out[l].ID, ev.ID+"-") {
					out[l].Text += p.Text
					continue
				}
				out = append(out, Item{Kind: "agent", ID: id, At: at, Text: p.Text})
			}
		}
	}
	return out
}

func toolState(r map[string]any) string {
	if st, _ := r["status"].(string); strings.HasPrefix(st, "waiting") {
		return "waiting"
	}
	if _, ok := r["error"]; ok {
		return "failed"
	}
	if res, _ := r["result"].(string); strings.HasPrefix(res, "Not done") {
		return "rejected"
	}
	return "done"
}
