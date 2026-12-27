// Package llm asks a language model a question, whoever makes it. The list
// of models below is the only place that names them: to offer a new one,
// add a line; to offer another maker, add a Provider and its ask function.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Provider is a company whose models can be used with an API key.
type Provider struct {
	ID      string
	Name    string // its models, to the people they answer
	Company string
	KeyName string // what the key is called, as a secret and in an app's env
	KeysURL string
	ask     func(ctx context.Context, key string, r Request) (Reply, error)
}

// Model is one to choose. Prices are dollars per million tokens, which is
// also millionths of a dollar per token.
type Model struct {
	ID       string
	Name     string
	Provider string
	Good     string // what it is good for, in a few words

	In, Out, CacheWrite, CacheRead float64
}

// Default answers when nothing else was chosen: quick, and a small fraction
// of a cent.
const Default = "claude-haiku-5-5"

// Models are offered in this order. Checked against the makers' price pages
// on 2026-12-23, for prompts up to 100,000 tokens.
var Models = []Model{
	{Default, "Claude Haiku 5.5", "anthropic", "Fast and cheapest", 0.10, 0.50, 0.125, 0.01},
	{"claude-sonnet-5-6", "Claude Sonnet 5.6", "anthropic", "Harder questions", 2, 10, 2.50, 0.10},
	{"claude-sonnet-5-5", "Claude Sonnet 5.5", "anthropic", "The Sonnet before", 2, 10, 2.50, 0.10},
	{"claude-opus-5-6", "Claude Opus 5.6", "anthropic", "The hardest questions", 4, 20, 5, 0.20},
	{"gpt-6-luna", "GPT-6 Luna", "openai", "Fast and cheapest", 0.10, 0.50, 0.125, 0.01},
	{"gpt-6.1-terra", "GPT-6.1 Terra", "openai", "Fast, writes clearly", 1, 5, 1.25, 0.05},
	{"gpt-6.2-sol", "GPT-6.2 Sol", "openai", "Harder questions", 2, 10, 2.50, 0.10},
	{"gpt-6.3-astra", "GPT-6.3 Astra", "openai", "The hardest questions", 8, 40, 10, 0.40},
}

// Providers make the models above.
var Providers = []Provider{
	{"anthropic", "Claude", "Anthropic", "ANTHROPIC_API_KEY", "https://platform.claude.com/settings/keys", askAnthropic},
	{"openai", "GPT", "OpenAI", "OPENAI_API_KEY", "https://platform.openai.com/api-keys", askOpenAI},
}

// Find returns a model by its ID; empty is the default one.
func Find(id string) (Model, bool) {
	if id == "" {
		id = Default
	}
	for _, m := range Models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// ProviderOf returns a provider by its ID.
func ProviderOf(id string) (Provider, bool) {
	for _, p := range Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// ProviderOfKey tells whose key it is from how it starts.
func ProviderOfKey(key string) (Provider, bool) {
	switch {
	case strings.HasPrefix(key, "sk-ant-"):
		return ProviderOf("anthropic")
	case strings.HasPrefix(key, "sk-"):
		return ProviderOf("openai")
	}
	return Provider{}, false
}

// Turn is one earlier exchange.
type Turn struct{ User, Assistant string }

// Request is a question with everything around it.
type Request struct {
	Model     Model
	System    string // kept in the maker's cache between questions
	History   []Turn
	Text      string
	Schema    map[string]any          // the JSON the reply must be
	Check     func(text string) error // what else must be right about it; optional
	MaxTokens int
}

// Reply is the JSON it wrote and what it cost.
type Reply struct {
	Text   string
	Micros float64 // millionths of a dollar, at list prices
}

// ErrDeclined means the model refused to answer.
var ErrDeclined = errors.New("the model declined to answer")

// ErrUnusable means it answered with something other than the JSON asked
// for, twice.
var ErrUnusable = errors.New("the answer was not usable")

// Ask puts a question to the request's model, and once more when the answer
// can't be used. A Reply comes with an error too when the answer cost
// something.
func Ask(ctx context.Context, key string, r Request) (Reply, error) {
	p, ok := ProviderOf(r.Model.Provider)
	if !ok {
		return Reply{}, fmt.Errorf("no provider for the model %q", r.Model.ID)
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var micros float64
	for try := 1; ; try++ {
		out, err := p.ask(ctx, key, r)
		if err == nil && !json.Valid([]byte(out.Text)) {
			err = fmt.Errorf("%s: %w (%d characters that are not JSON)", r.Model.Name, ErrUnusable, len(out.Text))
		}
		if err == nil && r.Check != nil {
			if bad := r.Check(out.Text); bad != nil {
				err = fmt.Errorf("%s: %w (%v)", r.Model.Name, ErrUnusable, bad)
			}
		}
		micros += out.Micros
		if err != nil {
			out.Text = ""
		}
		if out.Micros = micros; try == 2 || !errors.Is(err, ErrUnusable) {
			return out, err
		}
	}
}

// cost adds up tokens: in are those neither read from the cache nor written
// to it.
func (m Model) cost(in, out, cacheWrite, cacheRead int64) float64 {
	return float64(in)*m.In + float64(out)*m.Out + float64(cacheWrite)*m.CacheWrite + float64(cacheRead)*m.CacheRead
}

// Estimate is roughly what one short answer costs in dollars when the
// system prompt has this many characters and isn't in the cache yet.
func (m Model) Estimate(chars int) float64 {
	return m.cost(100, 400, int64(chars)/3, 0) / 1e6
}
