package approval

import (
	"encoding/json"
	"testing"

	"google.golang.org/adk/v2/tool/toolconfirmation"
	"google.golang.org/genai"
)

func call(id, name string) *genai.Part {
	return &genai.Part{FunctionCall: &genai.FunctionCall{ID: id, Name: name}}
}

func answer(id, name, result string) *genai.Part {
	return &genai.Part{FunctionResponse: &genai.FunctionResponse{ID: id, Name: name, Response: map[string]any{"result": result}}}
}

func shape(cs []*genai.Content) string {
	var out []string
	for _, c := range cs {
		for _, p := range c.Parts {
			switch {
			case p.FunctionCall != nil:
				out = append(out, c.Role+":call "+p.FunctionCall.ID)
			case p.FunctionResponse != nil:
				r, _ := p.FunctionResponse.Response["result"].(string)
				out = append(out, c.Role+":answer "+p.FunctionResponse.ID+" "+r)
			default:
				out = append(out, c.Role+":"+p.Text)
			}
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

const confirm = toolconfirmation.FunctionCallName

func TestKeepsTheLastAnswerOfAGatedCallRightAfterTheCall(t *testing.T) {
	in := []*genai.Content{
		{Role: "user", Parts: []*genai.Part{{Text: "we counted 5"}}},
		{Role: "model", Parts: []*genai.Part{{Text: "ok"}, call("c1", "set_stock")}},
		{Role: "user", Parts: []*genai.Part{answer("c1", "set_stock", "waiting for approval")}},
		{Role: "model", Parts: []*genai.Part{call("k1", confirm)}},
		{Role: "user", Parts: []*genai.Part{answer("k1", confirm, ""), {Text: "and 3 more came in"}}},
		{Role: "user", Parts: []*genai.Part{answer("c1", "set_stock", "Done. It is now 5.")}},
	}
	want := `["user:we counted 5","model:ok","model:call c1","user:answer c1 Done. It is now 5.","user:and 3 more came in"]`
	if got := shape(cleanHistory(in)); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}

func TestKeepsAnAnswerThatWaitsAndOrdinaryCalls(t *testing.T) {
	in := []*genai.Content{
		{Role: "model", Parts: []*genai.Part{call("r1", "list"), call("c1", "set_stock")}},
		{Role: "user", Parts: []*genai.Part{answer("r1", "list", "two"), answer("c1", "set_stock", "waiting for approval")}},
		{Role: "model", Parts: []*genai.Part{call("k1", confirm)}},
	}
	want := `["model:call r1","model:call c1","user:answer r1 two","user:answer c1 waiting for approval"]`
	if got := shape(cleanHistory(in)); got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
}
