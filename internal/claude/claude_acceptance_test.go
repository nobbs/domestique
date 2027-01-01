//go:build claude_acceptance

package claude_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/claude"
)

// TestClaudeAcceptance asks the real API one short question, which costs a
// fraction of a cent: the key, the model and the schema it accepts are facts no
// fixture can vouch for. It prints neither the key nor the answer.
func TestClaudeAcceptance(t *testing.T) {
	keyFile := os.Getenv("DOMESTIQUE_CLAUDE_API_KEY_FILE")
	if keyFile == "" {
		t.Skip("DOMESTIQUE_CLAUDE_API_KEY_FILE is required for the Claude acceptance check")
	}
	key, err := os.ReadFile(keyFile)
	require.NoError(t, err)

	client, err := claude.New(&claude.Options{APIKey: bytes.TrimSpace(key)})
	require.NoError(t, err)

	answer, err := client.Ask(t.Context(), &claude.Request{
		Prompt: "Name one benefit of cycling in a short sentence.",
		Effort: claude.EffortLow,
		Schema: []byte(`{"type":"object","additionalProperties":false,"required":["benefit"],` +
			`"properties":{"benefit":{"type":"string","maxLength":120}}}`),
	})
	require.NoError(t, err)
	t.Logf("model %s, %d input and %d output tokens", answer.Model, answer.InputTokens, answer.OutputTokens)
	var document struct {
		Benefit string `json:"benefit"`
	}
	require.NoError(t, json.Unmarshal([]byte(answer.Text), &document))
	assert.NotEmpty(t, document.Benefit)
}
