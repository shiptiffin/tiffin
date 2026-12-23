package llm

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelsAreComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range Models {
		if p, ok := ProviderOf(m.Provider); !ok || p.ask == nil || p.KeyName == "" {
			t.Errorf("%s has no provider", m.ID)
		}
		if seen[m.ID] || m.Name == "" || m.Good == "" || m.In <= 0 || m.Out <= m.In || m.CacheWrite <= 0 || m.CacheRead <= 0 || m.CacheRead >= m.In {
			t.Errorf("%+v", m)
		}
		seen[m.ID] = true
	}
	if m, ok := Find(""); !ok || m.ID != Default {
		t.Error("no default model")
	}
}

// Both makers get the same question and give the same reply.
func TestAsk(t *testing.T) {
	var status, calls int
	var answer string
	var got map[string]any
	var head http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls++
		got, head = map[string]any{"path": r.URL.Path}, r.Header
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	oldURL := openaiURL
	anthropicURL, openaiURL = srv.URL, srv.URL
	defer func() { anthropicURL, openaiURL = "", oldURL }()

	ask := func(id string) (Reply, error) {
		m, ok := Find(id)
		if !ok {
			t.Fatal(id)
		}
		return Ask(t.Context(), "sk-secret", Request{Model: m, System: "Be kind.", History: []Turn{{"Hi", "Hello"}}, Text: "How much?", Schema: map[string]any{"type": "object"}, MaxTokens: 3000})
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

	status = 200
	answer = `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-6","content":[{"type":"text","text":"{\"a\":1}"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":20,"cache_creation_input_tokens":1000,"cache_read_input_tokens":500}}`
	r, err := ask("claude-sonnet-5-6")
	if err != nil || r.Text != `{"a":1}` || !near(r.Micros, 10*2+20*10+1000*2.5+500*0.1) {
		t.Fatalf("Claude: %+v %v", r, err)
	}
	if got["path"] != "/v1/messages" || got["model"] != "claude-sonnet-5-6" || len(got["messages"].([]any)) != 3 || head.Get("Authorization") != "Bearer sk-secret" {
		t.Errorf("Claude was sent %v", got)
	}
	for _, stop := range []string{"schema_enforcement_failed", "max_tokens"} {
		answer = `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"{\"a\":1}"}],"stop_reason":"` + stop + `","usage":{"input_tokens":10,"output_tokens":20}}`
		if r, err := ask("claude-opus-5-6"); err == nil || r.Text != "" || r.Micros == 0 {
			t.Errorf("%s: %+v %v", stop, r, err)
		}
	}
	answer = `{"id":"m","type":"message","role":"assistant","content":[],"stop_reason":"refusal","usage":{"input_tokens":10,"output_tokens":0}}`
	if _, err := ask("claude-opus-5-6"); !errors.Is(err, ErrDeclined) {
		t.Errorf("refusal: %v", err)
	}

	answer = `{"status":"completed","error":null,"incomplete_details":null,"output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"{\"a\":1}"}]}],"usage":{"input_tokens":1510,"output_tokens":20,"input_tokens_details":{"cached_tokens":500,"cache_write_tokens":1000}}}`
	r, err = ask("gpt-6.2-sol")
	if err != nil || r.Text != `{"a":1}` || !near(r.Micros, 10*2+20*10+1000*2.5+500*0.1) {
		t.Fatalf("OpenAI: %+v %v", r, err)
	}
	if got["path"] != "/v1/responses" || got["model"] != "gpt-6.2-sol" || got["store"] != false || got["instructions"] != "Be kind." || len(got["input"].([]any)) != 3 || head.Get("Authorization") != "Bearer sk-secret" {
		t.Errorf("OpenAI was sent %v", got)
	}
	answer = `{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"no"}]}],"usage":{"input_tokens":10}}`
	if _, err := ask("gpt-6-luna"); !errors.Is(err, ErrDeclined) {
		t.Errorf("refusal: %v", err)
	}
	answer = `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"{\"a"}]}],"usage":{"input_tokens":10,"output_tokens":3000}}`
	if r, err := ask("gpt-6-luna"); err == nil || r.Text != "" || r.Micros == 0 {
		t.Errorf("cut off: %+v %v", r, err)
	}

	// The JSON is the last text, whatever is said before it.
	answer = `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"Let me look."},{"type":"text","text":"{\"a\":1}"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":20}}`
	if r, err := ask("claude-sonnet-5-5"); err != nil || r.Text != `{"a":1}` {
		t.Errorf("Claude, two texts: %+v %v", r, err)
	}
	answer = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Let me look."}]},{"type":"message","content":[{"type":"output_text","text":"{\"a\":1}"}]}],"usage":{"input_tokens":10,"output_tokens":20}}`
	if r, err := ask("gpt-6-luna"); err != nil || r.Text != `{"a":1}` {
		t.Errorf("OpenAI, two texts: %+v %v", r, err)
	}
	// What can't be used is asked for once more, and both tries are counted.
	answer, calls = `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"Sorry?"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":20}}`, 0
	if r, err := ask("claude-sonnet-5-5"); !errors.Is(err, ErrUnusable) || calls != 2 || r.Text != "" || !near(r.Micros, 2*(10*2+20*10)) {
		t.Errorf("not JSON: %+v %v after %d calls", r, err, calls)
	}

	// So is what the asker finds wrong with it.
	answer, calls = `{"id":"m","type":"message","role":"assistant","content":[{"type":"text","text":"{}"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":20}}`, 0
	m, _ := Find("")
	if _, err := Ask(t.Context(), "k", Request{Model: m, Text: "?", MaxTokens: 10, Check: func(string) error { return errors.New("it is empty") }}); !errors.Is(err, ErrUnusable) || calls != 2 || !strings.Contains(err.Error(), "it is empty") {
		t.Errorf("check: %v after %d calls", err, calls)
	}

	// What went wrong is told without the key or the question.
	status = 401
	for id, a := range map[string]string{
		"gpt-6-luna": `{"error":{"message":"Incorrect API key provided: sk-secret","type":"invalid_request_error","code":"invalid_api_key"}}`,
		Default:      `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key sk-secret"}}`,
	} {
		answer = a
		if _, err := ask(id); err == nil || strings.Contains(err.Error(), "sk-secret") || !strings.Contains(err.Error(), "401") {
			t.Errorf("%s: %v", id, err)
		}
	}
}
