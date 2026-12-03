package run

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/rubics-code/agent-kit/kit/credentials"
	"github.com/rubics-code/agent-kit/kit/providers"
)

// The test model server keeps the provider object of each request. No call
// leaves this machine.
func TestSendsTheProviderRulesWithEachModelCall(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Provider map[string]any `json:"provider"`
		}
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		got = append(got, body.Provider)
		mu.Unlock()
		if strings.Contains(string(b), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"id":"x","object":"chat.completion.chunk","model":"test/model","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello."},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","model":"test/model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hello."}}]}`)
	}))
	defer model.Close()

	cfg := config(t, &notebook{})
	cfg.LLM = nil
	cfg.BaseURL = model.URL
	cfg.Providers = providers.Rules{DenyDataCollection: true, ZeroRetention: true}
	a, _ := build(t, cfg, credentials.Environ{"OPENROUTER_API_KEY": "test-key"})
	if reply := a2aSend(t, a.Handler, "hi"); !strings.Contains(reply, "Hello.") {
		t.Fatal(reply)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("the model got no call")
	}
	for _, p := range got {
		if p["data_collection"] != "deny" || p["zdr"] != true {
			t.Fatalf("a model call had the provider object %v", p)
		}
	}
}
