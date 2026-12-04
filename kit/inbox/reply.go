package inbox

import (
	"fmt"
	"strings"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"
)

// DecisionReply is a model callback. In a run that the Kit starts for a
// decision in the inbox, it gives a short fixed reply in place of the model.
// The model does not run there: after a rejection it could ask for the same
// change again, in the thread of a person who is not there.
func DecisionReply() llmagent.BeforeModelCallback {
	return func(ctx agent.Context, req *model.LLMRequest) (*model.LLMResponse, error) {
		who, ok := DeciderFrom(ctx)
		if !ok {
			return nil, nil
		}
		result := ""
		for i := len(req.Contents) - 1; i >= 0 && result == ""; i-- {
			for _, p := range req.Contents[i].Parts {
				if fr := p.FunctionResponse; fr != nil && fr.Name != toolconfirmation.FunctionCallName {
					result = resultText(fr.Response)
				}
			}
		}
		text := fmt.Sprintf("%s decided this request in Approvals.", who)
		if result != "" {
			text += " " + strings.TrimSpace(result)
		}
		return &model.LLMResponse{Content: genai.NewContentFromText(text, genai.RoleModel), TurnComplete: true}, nil
	}
}
