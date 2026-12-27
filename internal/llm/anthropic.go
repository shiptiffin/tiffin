package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

var anthropicURL = "" // another address in tests

func askAnthropic(ctx context.Context, key string, r Request) (Reply, error) {
	opts := []option.RequestOption{option.WithAPIKey(key)}
	if anthropicURL != "" {
		opts = append(opts, option.WithBaseURL(anthropicURL), option.WithMaxRetries(0))
	}
	client := anthropic.NewClient(opts...)
	var msgs []anthropic.MessageParam
	for _, h := range r.History {
		msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(h.User)), anthropic.NewAssistantMessage(anthropic.NewTextBlock(h.Assistant)))
	}
	msgs = append(msgs, anthropic.NewUserMessage(anthropic.NewTextBlock(r.Text)))
	res, err := client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:        anthropic.Model(r.Model.ID),
		MaxTokens:    int64(r.MaxTokens),
		System:       []anthropic.TextBlockParam{{Text: r.System, CacheControl: anthropic.NewCacheControlEphemeralParam()}},
		Messages:     msgs,
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow, Format: anthropic.JSONOutputFormatParam{Schema: r.Schema}},
	})
	if err != nil {
		var ae *anthropic.Error
		if errors.As(err, &ae) {
			// Its text repeats the request; the status says enough.
			return Reply{}, fmt.Errorf("%s: %d %s", r.Model.Name, ae.StatusCode, ae.Type())
		}
		return Reply{}, fmt.Errorf("%s: %w", r.Model.Name, err)
	}
	u := res.Usage
	out := Reply{Micros: r.Model.cost(u.InputTokens, u.OutputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens)}
	switch res.StopReason {
	case anthropic.StopReasonEndTurn:
	case anthropic.StopReasonRefusal:
		return out, ErrDeclined
	default: // cut off, or not the JSON that was asked for
		return out, fmt.Errorf("%s: %w (stopped: %s)", r.Model.Name, ErrUnusable, res.StopReason)
	}
	// The JSON is the last text; a model may say something before it.
	for _, b := range res.Content {
		if t, ok := b.AsAny().(anthropic.TextBlock); ok && strings.TrimSpace(t.Text) != "" {
			out.Text = t.Text
		}
	}
	return out, nil
}
