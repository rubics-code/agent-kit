// Package providers controls which OpenRouter providers may get the agent's
// model calls. OpenRouter routes one model id to many providers, and each
// provider has its own data policy. An agent that sees business data sets
// Rules, and the Transport adds them to each Chat Completions request.
//
// When no provider matches the rules, OpenRouter refuses the call. The Kit
// does not fall back to a provider outside the rules.
package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Rules are the provider rules for each model call.
type Rules struct {
	// DenyDataCollection sends data_collection "deny": only providers that
	// do not store or train on the prompts.
	DenyDataCollection bool
	// ZeroRetention sends zdr true: only providers with zero data retention.
	ZeroRetention bool
	// Only, when it is not empty, is the list of provider slugs that may get
	// the calls, for example "google-vertex" or "anthropic".
	Only []string
}

// Empty is true when the rules change nothing.
func (r Rules) Empty() bool {
	return !r.DenyDataCollection && !r.ZeroRetention && len(r.Only) == 0
}

// apply sets the rules on a provider object. The rules win over the same keys
// in the request; other keys stay.
func (r Rules) apply(p map[string]any) {
	if r.DenyDataCollection {
		p["data_collection"] = "deny"
	}
	if r.ZeroRetention {
		p["zdr"] = true
	}
	if len(r.Only) > 0 {
		p["only"] = r.Only
	}
}

// maxBody is the largest request body that the Transport changes. A
// recording for speech to text is the largest body the Kit sends.
const maxBody = 32 << 20

// Transport adds the rules to each POST to a .../chat/completions endpoint.
// It never reads or changes a header, so it never sees a key.
type Transport struct {
	Base  http.RoundTripper
	Rules Rules
}

func (t *Transport) base() http.RoundTripper {
	if t.Base != nil {
		return t.Base
	}
	return http.DefaultTransport
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.Rules.Empty() || req.Method != http.MethodPost || req.Body == nil ||
		!strings.HasSuffix(req.URL.Path, "/chat/completions") {
		return t.base().RoundTrip(req)
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, maxBody+1))
	_ = req.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("read the model request: %w", err)
	}
	if len(raw) > maxBody {
		return nil, fmt.Errorf("the model request is larger than %d bytes, so the provider rules cannot be added", maxBody)
	}
	body, err := withRules(raw, t.Rules)
	if err != nil {
		return nil, err
	}
	out := req.Clone(req.Context())
	out.Body = io.NopCloser(bytes.NewReader(body))
	out.ContentLength = int64(len(body))
	out.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	return t.base().RoundTrip(out)
}

// withRules returns the JSON body with the rules in its "provider" object.
func withRules(raw []byte, r Rules) ([]byte, error) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("the model request is not a JSON object, so the provider rules cannot be added: %w", err)
	}
	p := map[string]any{}
	if old, ok := body["provider"]; ok && string(old) != "null" {
		if err := json.Unmarshal(old, &p); err != nil {
			return nil, fmt.Errorf("the model request has a provider field that is not an object: %w", err)
		}
	}
	r.apply(p)
	enc, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	body["provider"] = enc
	return json.Marshal(body)
}

// Client returns a copy of c whose transport adds the rules. With empty rules
// it returns c.
func Client(c *http.Client, r Rules) *http.Client {
	if r.Empty() {
		return c
	}
	if c == nil {
		c = http.DefaultClient
	}
	cp := *c
	cp.Transport = &Transport{Base: c.Transport, Rules: r}
	return &cp
}
