package providers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// capture is a server that keeps the last request body and its headers.
func capture(t *testing.T) (*httptest.Server, *[]byte, *http.Header) {
	t.Helper()
	var body []byte
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		hdr = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &body, &hdr
}

func post(t *testing.T, c *http.Client, url, body string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret-key")
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
}

func provider(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("the body is not JSON: %v: %s", err, body)
	}
	p, _ := m["provider"].(map[string]any)
	return p
}

func TestTransportAddsRules(t *testing.T) {
	srv, body, hdr := capture(t)
	c := Client(srv.Client(), Rules{DenyDataCollection: true, ZeroRetention: true, Only: []string{"google-vertex"}})
	post(t, c, srv.URL+"/api/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true}`)

	p := provider(t, *body)
	if p["data_collection"] != "deny" || p["zdr"] != true {
		t.Fatalf("provider = %v, want data_collection deny and zdr true", p)
	}
	if only, _ := p["only"].([]any); len(only) != 1 || only[0] != "google-vertex" {
		t.Fatalf("only = %v", p["only"])
	}
	var m map[string]any
	_ = json.Unmarshal(*body, &m)
	if m["model"] != "m" || m["stream"] != true {
		t.Fatalf("other fields changed: %s", *body)
	}
	if hdr.Get("Authorization") != "Bearer secret-key" {
		t.Fatal("the transport changed the Authorization header")
	}
}

func TestTransportKeepsOtherProviderKeys(t *testing.T) {
	srv, body, _ := capture(t)
	c := Client(srv.Client(), Rules{DenyDataCollection: true})
	post(t, c, srv.URL+"/chat/completions", `{"model":"m","provider":{"sort":"price","data_collection":"allow"}}`)

	p := provider(t, *body)
	if p["sort"] != "price" {
		t.Fatalf("the transport dropped a provider key: %v", p)
	}
	if p["data_collection"] != "deny" {
		t.Fatalf("the rules must win: %v", p)
	}
}

func TestTransportLeavesOtherRequests(t *testing.T) {
	srv, body, _ := capture(t)
	c := Client(srv.Client(), Rules{ZeroRetention: true})
	post(t, c, srv.URL+"/api/v1/keys", `{"name":"x"}`)
	if provider(t, *body) != nil {
		t.Fatalf("the transport changed a request that is not a model call: %s", *body)
	}
}

func TestTransportRefusesBodyThatIsNotJSON(t *testing.T) {
	srv, _, _ := capture(t)
	c := Client(srv.Client(), Rules{ZeroRetention: true})
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/chat/completions", strings.NewReader("not json"))
	if _, err := c.Do(req); err == nil {
		t.Fatal("a body that is not JSON must fail, not go out with no rules")
	}
}

func TestClientWithEmptyRulesIsTheSame(t *testing.T) {
	c := &http.Client{}
	if Client(c, Rules{}) != c {
		t.Fatal("empty rules must return the same client")
	}
}
