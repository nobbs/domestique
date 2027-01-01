package claude_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/claude"
)

const (
	testKey    = "test-claude-key"
	testPrompt = "a private prompt"
)

// roundTripper answers every request in memory.
type roundTripper func(*http.Request) (*http.Response, error)

func (r roundTripper) RoundTrip(request *http.Request) (*http.Response, error) { return r(request) }

func respond(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func answering(status int, body string) roundTripper {
	return func(*http.Request) (*http.Response, error) { return respond(status, body), nil }
}

// message is a response whose text follows a thinking block, as the API sends it.
func message(stopReason, text string) string {
	body, err := json.Marshal(map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": "claude-sonnet-5-6",
		"content": []map[string]any{
			{"type": "thinking", "thinking": "private reasoning", "signature": "signed"},
			{"type": "text", "text": text},
		},
		"stop_reason": stopReason,
		"usage":       map[string]any{"input_tokens": 120, "output_tokens": 45},
	})
	if err != nil {
		panic(err)
	}

	return string(body)
}

func newClient(t *testing.T, transport http.RoundTripper) *claude.Client {
	t.Helper()
	client, err := claude.New(&claude.Options{APIKey: []byte(testKey), Transport: transport})
	require.NoError(t, err)

	return client
}

func requireCategory(t *testing.T, err error, want claude.Category) {
	t.Helper()
	var failure *claude.Error
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, want, failure.Category)
}

func TestAskSendsOnePromptAndReturnsItsText(t *testing.T) {
	// The process environment must not decide where the key goes, or which is sent.
	t.Setenv("ANTHROPIC_BASE_URL", "https://elsewhere.invalid")
	t.Setenv("ANTHROPIC_API_KEY", "another-key")

	var sent struct {
		OutputConfig map[string]any `json:"output_config"` //nolint:tagliatelle // The API's own field name.
		Model        string         `json:"model"`
		Messages     []struct {
			Role    string `json:"role"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"messages"`
		MaxTokens int `json:"max_tokens"` //nolint:tagliatelle // The API's own field name.
	}
	client := newClient(t, roundTripper(func(request *http.Request) (*http.Response, error) {
		assert.Equal(t, "https://api.anthropic.com/v1/messages", request.URL.String())
		assert.Equal(t, []string{"Bearer " + testKey}, request.Header.Values("Authorization"))
		assert.Empty(t, request.Header.Get("X-Api-Key"))
		if err := json.NewDecoder(request.Body).Decode(&sent); err != nil {
			return nil, err //nolint:wrapcheck // The test only needs the request to fail.
		}

		return respond(http.StatusOK, message("end_turn", " an answer\n")), nil
	}))

	answer, err := client.Ask(t.Context(), &claude.Request{Prompt: testPrompt})
	require.NoError(t, err)
	assert.Equal(t, claude.Answer{
		Text: "an answer", Model: "claude-sonnet-5-6", InputTokens: 120, OutputTokens: 45,
	}, answer, "the thinking is left out")

	assert.Equal(t, "claude-sonnet-5-6", sent.Model)
	assert.Equal(t, 16000, sent.MaxTokens)
	assert.Equal(t, map[string]any{"effort": "medium"}, sent.OutputConfig, "no schema was asked for")
	require.Len(t, sent.Messages, 1)
	assert.Equal(t, "user", sent.Messages[0].Role)
	require.Len(t, sent.Messages[0].Content, 1)
	assert.Equal(t, testPrompt, sent.Messages[0].Content[0].Text)
}

func TestAskSendsWhatTheFeatureWants(t *testing.T) {
	t.Parallel()

	const schema = `{"type":"object","required":["zulu","alpha"],"properties":{"zulu":{"type":"string"},"alpha":{"type":"string"}}}`
	var body string
	client := newClient(t, roundTripper(func(request *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err //nolint:wrapcheck // The test only needs the request to fail.
		}
		body = string(raw)

		return respond(http.StatusOK, message("end_turn", "{\n \"zulu\": \"a b\"\n}")), nil
	}))

	answer, err := client.Ask(t.Context(), &claude.Request{
		Prompt: testPrompt, Effort: claude.EffortLow, Schema: []byte(schema), MaxTokens: 500,
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"zulu":"a b"}`, answer.Text)
	assert.NotContains(t, answer.Text, "\n", "a structured answer is compact")

	var sent struct {
		OutputConfig struct {
			Effort string `json:"effort"`
			Format struct {
				Type   string          `json:"type"`
				Schema json.RawMessage `json:"schema"`
			} `json:"format"`
		} `json:"output_config"` //nolint:tagliatelle // The API's own field name.
		MaxTokens int `json:"max_tokens"` //nolint:tagliatelle // The API's own field name.
	}
	require.NoError(t, json.Unmarshal([]byte(body), &sent))
	assert.Equal(t, "low", sent.OutputConfig.Effort)
	assert.Equal(t, 500, sent.MaxTokens)
	assert.Equal(t, "json_schema", sent.OutputConfig.Format.Type)
	assert.JSONEq(t, schema, string(sent.OutputConfig.Format.Schema))
	assert.Contains(t, body, `{"zulu":{"type":"string"},"alpha":{"type":"string"}}`,
		"the model answers in the order the properties are listed")
}

func TestAskRefusesARequestItCannotSend(t *testing.T) {
	t.Parallel()

	client := newClient(t, roundTripper(func(*http.Request) (*http.Response, error) {
		assert.Fail(t, "an invalid request was sent")

		return nil, errors.New("sent")
	}))
	for name, request := range map[string]*claude.Request{
		"blank prompt":        {Prompt: " \n"},
		"negative max tokens": {Prompt: testPrompt, MaxTokens: -1},
		"too many max tokens": {Prompt: testPrompt, MaxTokens: 21334},
		"schema not JSON":     {Prompt: testPrompt, Schema: []byte("{")},
		"schema not object":   {Prompt: testPrompt, Schema: []byte("[]")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := client.Ask(t.Context(), request)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), testPrompt)
		})
	}
}

func TestAskCategorisesARefusedRequest(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		message string
		want    claude.Category
		status  int
	}{
		"key refused":           {"invalid x-api-key", claude.CategoryKey, http.StatusUnauthorized},
		"key not permitted":     {"not allowed", claude.CategoryKey, http.StatusForbidden},
		"no credit":             {"billing", claude.CategoryLimit, http.StatusPaymentRequired},
		"rate limited":          {"slow down", claude.CategoryLimit, http.StatusTooManyRequests},
		"own spend limit":       {"You have reached your specified API usage limits.", claude.CategoryLimit, http.StatusBadRequest},
		"workspace spend limit": {"You have reached your specified workspace API usage limits.", claude.CategoryLimit, http.StatusBadRequest},
		"invalid request":       {"schema not supported", claude.CategoryUnavailable, http.StatusBadRequest},
		"unknown model":         {"model not found", claude.CategoryUnavailable, http.StatusNotFound},
		"server fault":          {"internal", claude.CategoryUnavailable, http.StatusInternalServerError},
		"overloaded":            {"overloaded", claude.CategoryUnavailable, 529},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				body := `{"type":"error","error":{"type":"some_error","message":"` + test.message + `"}}`
				_, err := newClient(t, answering(test.status, body)).Ask(t.Context(), &claude.Request{Prompt: testPrompt})
				requireCategory(t, err, test.want)
				var failure *claude.Error
				require.ErrorAs(t, err, &failure)
				assert.Equal(t, test.status, failure.Status)
				for _, private := range []string{testKey, testPrompt, test.message} {
					assert.NotContains(t, err.Error(), private)
				}
			})
		})
	}
}

// A wait past the deadline would end as a timeout, which says nothing about the
// limit that caused it.
func TestAskDoesNotWaitPastItsDeadline(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		after string
		want  time.Duration
		asked int
	}{
		"longer than the deadline":  {after: "600", want: 0, asked: 1},
		"short enough to try again": {after: "20", want: 40 * time.Second, asked: 3},
		"past what is left":         {after: "100", want: 100 * time.Second, asked: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				asked := 0
				client := newClient(t, roundTripper(func(*http.Request) (*http.Response, error) {
					asked++
					response := respond(http.StatusTooManyRequests, `{"type":"error","error":{"type":"rate_limit_error"}}`)
					response.Header.Set("Retry-After", test.after)

					return response, nil
				}))
				started := time.Now()
				_, err := client.Ask(t.Context(), &claude.Request{Prompt: testPrompt})
				requireCategory(t, err, claude.CategoryLimit)
				assert.Equal(t, test.want, time.Since(started))
				assert.Equal(t, test.asked, asked)
			})
		})
	}
}

func TestAskRefusesAnAnswerThatIsNotWhole(t *testing.T) {
	t.Parallel()

	schema := []byte(`{"type":"object"}`)
	for name, test := range map[string]struct {
		stopReason, text string
		schema           []byte
	}{
		"declined":          {"refusal", "I cannot", nil},
		"cut off":           {"max_tokens", `{"a":1}`, schema},
		"schema not met":    {"schema_enforcement_failed", `{"a":1}`, schema},
		"no text":           {"end_turn", " \n", nil},
		"not the JSON kind": {"end_turn", "plain words", schema},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := newClient(t, answering(http.StatusOK, message(test.stopReason, test.text))).
				Ask(t.Context(), &claude.Request{Prompt: testPrompt, Schema: test.schema})
			requireCategory(t, err, claude.CategoryUnusable)
		})
	}
}

func TestAskReportsAnUnreachableAPI(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := newClient(t, roundTripper(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused for " + testKey)
		}))
		_, err := client.Ask(t.Context(), &claude.Request{Prompt: testPrompt})
		requireCategory(t, err, claude.CategoryUnavailable)
		assert.NotContains(t, err.Error(), testKey)
	})
}

func TestAskGivesUpAtItsTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := newClient(t, roundTripper(func(request *http.Request) (*http.Response, error) {
			<-request.Context().Done()

			return nil, request.Context().Err()
		}))
		started := time.Now()
		_, err := client.Ask(t.Context(), &claude.Request{Prompt: testPrompt})
		requireCategory(t, err, claude.CategoryUnusable)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 3*time.Minute, time.Since(started))
	})
}

// A timeout that follows a failed try is the API's doing and not the prompt's.
func TestAskBlamesAFailingAPIForATimeout(t *testing.T) {
	t.Parallel()

	const hang = time.Hour
	dropped := errors.New("connection reset")
	for name, test := range map[string]struct {
		failure error
		after   []time.Duration
		status  int
	}{
		"a slow 504 each time":             {status: http.StatusGatewayTimeout, after: []time.Duration{time.Minute}},
		"a 503 and no time to try again":   {status: http.StatusServiceUnavailable, after: []time.Duration{89800 * time.Millisecond}},
		"a connection dropped late":        {failure: dropped, after: []time.Duration{100 * time.Second}},
		"a quick 529, then no answer":      {status: 529, after: []time.Duration{time.Second, hang}},
		"two quick failures, then a hang":  {status: http.StatusInternalServerError, after: []time.Duration{time.Second, time.Second, hang}},
		"an unreachable host, then a hang": {failure: dropped, after: []time.Duration{30 * time.Second, hang}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				asked := 0
				client := newClient(t, roundTripper(func(request *http.Request) (*http.Response, error) {
					after := test.after[min(asked, len(test.after)-1)]
					asked++
					select {
					case <-request.Context().Done():
						return nil, request.Context().Err()
					case <-time.After(after):
					}
					if test.failure != nil {
						return nil, test.failure
					}

					return respond(test.status, `{"type":"error","error":{"type":"api_error"}}`), nil
				}))
				_, err := client.Ask(t.Context(), &claude.Request{Prompt: testPrompt})
				requireCategory(t, err, claude.CategoryUnavailable)
			})
		})
	}
}

func TestAskBlamesNoAnswerForTheCallersOwnDeadline(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := newClient(t, roundTripper(func(request *http.Request) (*http.Response, error) {
			<-request.Context().Done()

			return nil, request.Context().Err()
		}))
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		_, err := client.Ask(ctx, &claude.Request{Prompt: testPrompt})
		requireCategory(t, err, claude.CategoryUnavailable)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}

func TestAskFollowsNoRedirect(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		client := newClient(t, roundTripper(func(request *http.Request) (*http.Response, error) {
			assert.Equal(t, "api.anthropic.com", request.URL.Host, "the key left for another host")
			response := respond(http.StatusTemporaryRedirect, "")
			response.Header.Set("Location", "https://elsewhere.invalid/v1/messages")

			return response, nil
		}))
		_, err := client.Ask(t.Context(), &claude.Request{Prompt: testPrompt})
		requireCategory(t, err, claude.CategoryUnavailable)
	})
}

func TestAskBoundsTheResponse(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		body := message("end_turn", strings.Repeat("a", 1<<20))
		_, err := newClient(t, answering(http.StatusOK, body)).Ask(t.Context(), &claude.Request{Prompt: testPrompt})
		requireCategory(t, err, claude.CategoryUnavailable)
	})
}

func TestNewRefusesIncompleteOptions(t *testing.T) {
	t.Parallel()

	_, err := claude.New(&claude.Options{})
	require.ErrorContains(t, err, "api key")
	_, err = claude.New(&claude.Options{APIKey: []byte(testKey), Timeout: -time.Second})
	require.ErrorContains(t, err, "timeout")
}
