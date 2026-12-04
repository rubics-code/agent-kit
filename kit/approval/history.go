package approval

import (
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"
)

// CleanHistory is a model callback that gives the model one answer for each
// tool call, right after the call.
//
// A tool behind the gate answers twice in the session: "waiting for
// approval" first, and the real result after the person answers. Between
// them are the confirmation call and its answer, and maybe the person's next
// text. Some providers (an OpenAI style chat API) read only the first answer
// for a call ID, so the model saw "waiting" and asked for the same change
// again. This callback keeps the last answer of each call, puts it right
// after the call, and takes out the confirmation messages, which are for the
// client and not for the model.
func CleanHistory() llmagent.BeforeModelCallback {
	return func(_ agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
		req.Contents = cleanHistory(req.Contents)
		return nil, nil
	}
}

func isConfirmation(p *genai.Part) bool {
	return (p.FunctionCall != nil && p.FunctionCall.Name == toolconfirmation.FunctionCallName) ||
		(p.FunctionResponse != nil && p.FunctionResponse.Name == toolconfirmation.FunctionCallName)
}

func cleanHistory(contents []*genai.Content) []*genai.Content {
	// The last answer of each call ID.
	last := map[string]*genai.Part{}
	for _, c := range contents {
		for _, p := range c.Parts {
			if fr := p.FunctionResponse; fr != nil && fr.ID != "" && !isConfirmation(p) {
				last[fr.ID] = p
			}
		}
	}
	out := make([]*genai.Content, 0, len(contents))
	placed := map[string]bool{}
	for _, c := range contents {
		var keep, answers []*genai.Part
		for _, p := range c.Parts {
			switch {
			case isConfirmation(p):
			case p.FunctionResponse != nil && p.FunctionResponse.ID != "":
				// Each answer goes after its call. An answer whose call is
				// not in the history stays where it is, once.
				id := p.FunctionResponse.ID
				if !placed[id] && last[id] == p && !hasCall(contents, id) {
					keep = append(keep, p)
					placed[id] = true
				}
			default:
				keep = append(keep, p)
				if fc := p.FunctionCall; fc != nil && fc.ID != "" {
					if a, ok := last[fc.ID]; ok && !placed[fc.ID] {
						answers = append(answers, a)
						placed[fc.ID] = true
					}
				}
			}
		}
		if len(keep) > 0 {
			out = append(out, &genai.Content{Role: c.Role, Parts: keep})
		}
		if len(answers) > 0 {
			out = append(out, &genai.Content{Role: genai.RoleUser, Parts: answers})
		}
	}
	return out
}

func hasCall(contents []*genai.Content, id string) bool {
	for _, c := range contents {
		for _, p := range c.Parts {
			if p.FunctionCall != nil && p.FunctionCall.ID == id {
				return true
			}
		}
	}
	return false
}
