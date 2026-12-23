package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

var openaiURL = "https://api.openai.com" // another address in tests

// askOpenAI uses the Responses API. store is off: OpenAI is not asked to
// keep the conversation.
func askOpenAI(ctx context.Context, key string, r Request) (Reply, error) {
	type turn struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	var input []turn
	for _, h := range r.History {
		input = append(input, turn{"user", h.User}, turn{"assistant", h.Assistant})
	}
	input = append(input, turn{"user", r.Text})
	body, err := json.Marshal(map[string]any{
		"model":             r.Model.ID,
		"instructions":      r.System,
		"input":             input,
		"max_output_tokens": r.MaxTokens,
		"store":             false,
		"reasoning":         map[string]any{"effort": "low"},
		"text":              map[string]any{"format": map[string]any{"type": "json_schema", "name": "answer", "strict": true, "schema": r.Schema}},
	})
	if err != nil {
		return Reply{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openaiURL+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		return Reply{}, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return Reply{}, fmt.Errorf("%s: %w", r.Model.Name, err)
	}
	defer res.Body.Close()
	var d struct {
		Status string `json:"status"`
		Error  *struct {
			Type string `json:"type"`
			Code string `json:"code"`
		} `json:"error"`
		Incomplete *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			In      int64 `json:"input_tokens"`
			Out     int64 `json:"output_tokens"`
			Details struct {
				Read  int64 `json:"cached_tokens"`
				Write int64 `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&d)
	if res.StatusCode != http.StatusOK {
		// Its message can repeat the request or part of the key; the code says enough.
		what := http.StatusText(res.StatusCode)
		if d.Error != nil && d.Error.Type+d.Error.Code != "" {
			what = strings.TrimSpace(d.Error.Type + " " + d.Error.Code)
		}
		return Reply{}, fmt.Errorf("%s: %d %s", r.Model.Name, res.StatusCode, what)
	}
	if err != nil {
		return Reply{}, fmt.Errorf("%s: %w", r.Model.Name, err)
	}
	u := d.Usage // its input counts the cached tokens too
	out := Reply{Micros: r.Model.cost(max(0, u.In-u.Details.Read-u.Details.Write), u.Out, u.Details.Write, u.Details.Read)}
	// The JSON is the last text; a model may say something before it.
	for _, o := range d.Output {
		for _, c := range o.Content {
			switch c.Type {
			case "refusal":
				return out, ErrDeclined
			case "output_text":
				if strings.TrimSpace(c.Text) != "" {
					out.Text = c.Text
				}
			}
		}
	}
	if d.Status != "completed" {
		why := d.Status
		if d.Incomplete != nil {
			why = d.Incomplete.Reason
		}
		if why == "content_filter" {
			return out, ErrDeclined
		}
		return out, fmt.Errorf("%s: %w (stopped: %s)", r.Model.Name, ErrUnusable, why)
	}
	return out, nil
}
