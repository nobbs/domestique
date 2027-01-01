// Package claude asks the Claude API one prompt at a time, authenticated by the
// operator's API key. One Client serves every feature that asks a language
// model anything: what a feature wants of an answer travels in its Request, and
// this package knows nothing about what a prompt says.
package claude

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	// Model is the model every prompt is asked of.
	Model = anthropic.ModelClaudeSonnet5_6

	defaultTimeout = 3 * time.Minute
	// defaultMaxTokens leaves room for the model's own thinking, which counts
	// towards it, beside an answer of a few paragraphs.
	defaultMaxTokens = 16000
	// maximumMaxTokens is the most the API answers without streaming.
	maximumMaxTokens = 21333
	// maximumResponseBytes bounds one response body.
	maximumResponseBytes = 1 << 20
	// ownSpendLimitMessage opens the 400 a spend limit the operator set in the
	// Console is answered with; the API gives that case no code of its own.
	ownSpendLimitMessage = "You have reached your specified "
)

// Effort is how much work the model puts into an answer. More costs more tokens.
type Effort string

// The efforts a Request may ask for.
const (
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
)

// Category is a stable, safe-to-log reason a prompt produced no answer.
type Category string

const (
	// CategoryKey means the API key was refused.
	CategoryKey Category = "key"
	// CategoryLimit means a rate limit, a spend limit or the account's credit
	// stood in the way.
	CategoryLimit Category = "limit"
	// CategoryUnavailable means the API could not be reached or answered with
	// any other error.
	CategoryUnavailable Category = "unavailable"
	// CategoryUnusable means the model declined, was cut off, said nothing or
	// left the first try unanswered until the timeout: each may be billed. A caller
	// holding an answer to a stricter bound reports its breach under it too.
	CategoryUnusable Category = "unusable"
)

// Error is a failed prompt. It carries a category and never the prompt, the
// answer, or anything the API said about either.
type Error struct {
	cause    error
	Category Category
	// Status is the HTTP status the API refused the request with, zero when it
	// answered none.
	Status int
}

func (e *Error) Error() string { return "claude prompt failed: " + string(e.Category) }

// Unwrap exposes a context error, so a shutdown is distinguishable from a fault.
func (e *Error) Unwrap() error { return e.cause }

// Options configures a Client.
type Options struct {
	// Transport replaces the default HTTP transport in tests.
	Transport http.RoundTripper
	// APIKey is the operator's Claude API key.
	APIKey []byte
	// Timeout bounds one prompt, retries included. Zero is three minutes.
	Timeout time.Duration
}

// Request is one prompt and what its feature wants of the answer. Only Prompt
// is required.
type Request struct {
	Prompt string
	// Effort is medium when empty.
	Effort Effort
	// Schema is a JSON Schema the answer must conform to; nil asks for plain
	// text. The API enforces its structure but not its string lengths, and
	// refuses numeric bounds and array sizes outright.
	Schema []byte
	// MaxTokens bounds the answer and the thinking before it. Zero is 16000.
	MaxTokens int64
}

// Answer is the text one prompt was answered with.
type Answer struct {
	// Text is a compact JSON document when the request carried a schema.
	Text string
	// Model is the model that answered, as the API names it.
	Model string
	// InputTokens and OutputTokens are what the request is billed by.
	InputTokens  int64
	OutputTokens int64
}

// Client asks one prompt per Ask and is safe for concurrent use.
type Client struct {
	messages anthropic.MessageService
	timeout  time.Duration
}

// New validates options without contacting the API.
func New(options *Options) (*Client, error) {
	if len(options.APIKey) == 0 {
		return nil, errors.New("claude api key is required")
	}
	if options.Timeout < 0 {
		return nil, errors.New("claude timeout must not be negative")
	}
	transport := options.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := anthropic.NewClient(
		// The key and the host come from here alone, never from an ANTHROPIC_
		// variable or a profile the process happens to find.
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(string(options.APIKey)),
		option.WithHTTPClient(&http.Client{
			Transport: transport,
			// A followed redirect would carry the key to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}),
		option.WithMiddleware(boundResponse, refuseLongWait),
	)

	return &Client{messages: client.Messages, timeout: cmp.Or(options.Timeout, defaultTimeout)}, nil
}

// Ask sends one prompt, with no tool enabled, and returns what answered it.
func (c *Client) Ask(ctx context.Context, request *Request) (Answer, error) {
	params, err := messageParams(request)
	if err != nil {
		return Answer{}, err
	}
	asking, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	failedBefore := false
	message, err := c.messages.New(asking, *params, option.WithMiddleware(noteFailure(&failedBefore)))
	if err != nil {
		category := errorCategory(err)
		// A first try still unanswered at the timeout is the prompt's own doing;
		// after a failed one the API is at fault.
		if !failedBefore && ctx.Err() == nil && errors.Is(asking.Err(), context.DeadlineExceeded) {
			category = CategoryUnusable
		}

		return Answer{}, &Error{Category: category, Status: errorStatus(err), cause: asking.Err()}
	}
	// Any other reason, a refusal included, leaves an answer that is partial or
	// does not fit the schema.
	if message.StopReason != anthropic.StopReasonEndTurn {
		return Answer{}, &Error{Category: CategoryUnusable}
	}
	text := strings.TrimSpace(textOf(message))
	if request.Schema != nil {
		compact := &bytes.Buffer{}
		if err := json.Compact(compact, []byte(text)); err != nil {
			return Answer{}, &Error{Category: CategoryUnusable}
		}
		text = compact.String()
	}
	if text == "" {
		return Answer{}, &Error{Category: CategoryUnusable}
	}

	return Answer{
		Text: text, Model: message.Model,
		InputTokens: message.Usage.InputTokens, OutputTokens: message.Usage.OutputTokens,
	}, nil
}

func messageParams(request *Request) (*anthropic.MessageNewParams, error) {
	if strings.TrimSpace(request.Prompt) == "" {
		return nil, errors.New("claude prompt is required")
	}
	if request.MaxTokens < 0 || request.MaxTokens > maximumMaxTokens {
		return nil, fmt.Errorf("claude max tokens must be between 0 and %d", maximumMaxTokens)
	}
	params := &anthropic.MessageNewParams{
		Model:     Model,
		MaxTokens: cmp.Or(request.MaxTokens, defaultMaxTokens),
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(request.Prompt))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffort(cmp.Or(request.Effort, EffortMedium)),
		},
	}
	if request.Schema != nil {
		// Each member stays raw: the model answers in the order the schema lists
		// its properties, which decoding them into a map would lose.
		var members map[string]json.RawMessage
		if err := json.Unmarshal(request.Schema, &members); err != nil {
			return nil, fmt.Errorf("claude answer schema is not a JSON object: %w", err)
		}
		schema := make(map[string]any, len(members))
		for name, member := range members {
			schema[name] = member
		}
		params.OutputConfig.Format = anthropic.JSONOutputFormatParam{Schema: schema}
	}

	return params, nil
}

// textOf joins a message's text, leaving out the thinking before it.
func textOf(message *anthropic.Message) string {
	var text strings.Builder
	for index := range message.Content {
		if block, ok := message.Content[index].AsAny().(anthropic.TextBlock); ok {
			text.WriteString(block.Text)
		}
	}

	return text.String()
}

func errorStatus(err error) int {
	var failure *anthropic.Error
	if !errors.As(err, &failure) {
		return 0
	}

	return failure.StatusCode
}

func errorCategory(err error) Category {
	var failure *anthropic.Error
	if !errors.As(err, &failure) {
		return CategoryUnavailable
	}
	switch failure.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return CategoryKey
	case http.StatusPaymentRequired, http.StatusTooManyRequests:
		return CategoryLimit
	case http.StatusBadRequest:
		if strings.HasPrefix(failure.Message, ownSpendLimitMessage) {
			return CategoryLimit
		}
	}

	return CategoryUnavailable
}

// refuseLongWait ends a prompt at once when the API asks for a wait past its
// deadline: the SDK would sleep until then and lose why it was refused.
func refuseLongWait(request *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	response, err := next(request)
	if err != nil {
		return nil, err
	}
	deadline, bounded := request.Context().Deadline()
	seconds, parseErr := strconv.Atoi(response.Header.Get("Retry-After"))
	if bounded && parseErr == nil && time.Duration(seconds)*time.Second >= time.Until(deadline) {
		response.Header.Set("X-Should-Retry", "false")
	}

	return response, nil
}

// noteFailure sets failed once a try of one prompt fails before its deadline.
func noteFailure(failed *bool) option.Middleware {
	return func(request *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		response, err := next(request)
		if request.Context().Err() == nil && (err != nil || response.StatusCode >= http.StatusBadRequest) {
			*failed = true
		}

		return response, err
	}
}

// boundResponse fails the read of a body longer than any answer.
func boundResponse(request *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	response, err := next(request)
	if err != nil {
		return nil, err
	}
	response.Body = http.MaxBytesReader(nil, response.Body, maximumResponseBytes)

	return response, nil
}
