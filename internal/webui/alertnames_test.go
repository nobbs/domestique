package webui

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAlertNamesReadTheFileTheAppImports(t *testing.T) {
	t.Parallel()

	names, err := NewAlertNames()
	require.NoError(t, err, "NewAlertNames()")
	assert.Equal(t, "Write to Wahoo", names.Tasks["sync:target"], "task name")
	assert.Equal(t, "Read from Komoot", names.Reads["komoot"], "read name")
	assert.Equal(t, "Held back by the deletion limit", names.Alerts["sync:target"]["deletion_limit"], "alert name")
}

func TestAlertNamesRefuseWhatIsNotJSON(t *testing.T) {
	t.Parallel()

	_, err := parseAlertNames([]byte("{"))
	assert.ErrorContains(t, err, "reading the alert names")
}
