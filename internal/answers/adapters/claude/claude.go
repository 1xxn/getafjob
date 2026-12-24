// Package claude asks Claude for answers to form questions (answers.Model) over the Messages API.
package claude

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Options configure the client. Key, HTTP and Model are required.
type Options struct {
	Key       string // from the configuration, never from the SDK's environment variables
	Model     string
	Effort    string // low, medium, high, xhigh or max
	Fallbacks bool   // let the API answer with another model when the first one's safety check declines
	HTTP      *http.Client
	Logger    *slog.Logger
	BaseURL   string // tests; empty: the public API
}

// Timeouts: the runner waits for the answer of the page, and the server ends a request after a minute.
const (
	attemptTimeout = 40 * time.Second
	totalTimeout   = 50 * time.Second
)

// maxTokens bounds one reply with its thinking; a page of answers needs a fraction of it.
const maxTokens = 16_000

// schemaFailed is the stop reason of a reply that never matched the schema; this release of the SDK has no name for it.
const schemaFailed = "schema_enforcement_failed"

// Client implements answers.Model.
type Client struct {
	api    anthropic.Client
	opts   Options
	logger *slog.Logger
}

// New returns a client that sends nothing until it is asked.
func New(o Options) (*Client, error) {
	if o.Key == "" || o.Model == "" || o.HTTP == nil {
		return nil, errors.New("claude: key, model and HTTP client are required")
	}
	logger := o.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(o.Key), option.WithHTTPClient(o.HTTP),
		option.WithMaxRetries(1), option.WithRequestTimeout(attemptTimeout)}
	if o.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(o.BaseURL))
	}
	return &Client{api: anthropic.NewClient(opts...), opts: o, logger: logger}, nil
}

// Complete sends one request and returns the JSON of the reply. Its errors and log lines hold numbers and codes only.
func (c *Client) Complete(ctx context.Context, rules string, input []byte, schema map[string]any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(c.opts.Model),
		MaxTokens: maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: rules}},
		Thinking:  anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(string(input)))},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffort(c.opts.Effort),
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
	}
	if c.opts.Fallbacks {
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
	}
	msg, err := c.send(ctx, params)
	if err == nil && string(msg.StopReason) == schemaFailed {
		msg, err = c.send(ctx, params, option.WithMaxRetries(0)) // the request is valid: a second try can succeed
	}
	if err != nil {
		return nil, err
	}
	if msg.StopReason != anthropic.BetaStopReasonEndTurn {
		return nil, fmt.Errorf("claude: no usable reply, stop reason %s", msg.StopReason)
	}
	text := ""
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			text = t.Text // the JSON is in the last text block
		}
	}
	if text == "" {
		return nil, errors.New("claude: empty reply")
	}
	return []byte(text), nil
}

func (c *Client) send(ctx context.Context, params anthropic.BetaMessageNewParams, opts ...option.RequestOption) (*anthropic.BetaMessage, error) {
	start := time.Now()
	msg, err := c.api.Beta.Messages.New(ctx, params, opts...)
	took := time.Since(start).Round(time.Millisecond).Milliseconds()
	if err != nil {
		err = plain(err)
		c.logger.WarnContext(ctx, "language model failed", "model", c.opts.Model, "ms", took, "err", err)
		return nil, err
	}
	c.logger.InfoContext(ctx, "language model used", "model", string(msg.Model), "stop", string(msg.StopReason), "ms", took,
		"input_tokens", msg.Usage.InputTokens, "output_tokens", msg.Usage.OutputTokens,
		"cache_read_tokens", msg.Usage.CacheReadInputTokens, "cache_write_tokens", msg.Usage.CacheCreationInputTokens)
	return msg, nil
}

// plain keeps the status and the kind of an API error: its message can quote the request.
func plain(err error) error {
	var api *anthropic.Error
	switch {
	case errors.As(err, &api):
		return fmt.Errorf("claude: status %d, %s, request %s", api.StatusCode, api.Type(), api.RequestID)
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("claude: timed out")
	case errors.Is(err, context.Canceled):
		return context.Canceled
	}
	return errors.New("claude: not reachable")
}
