package activity

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestUnreadableReasonNamesWhereTheFileFailed(t *testing.T) {
	t.Parallel()
	other := errors.New("other")
	for want, failed := range map[string]struct{ download, decode error }{
		"no_file":      {download: fmt.Errorf("%w: none named", ErrNoActivityFile)},
		"file_refused": {download: other},
		"undecodable":  {decode: other},
		"no_readings":  {decode: errNoReadings},
		"no_samples":   {},
	} {
		decode := failed.decode
		if decode == nil {
			decode = failed.download
		}
		assert.Equal(t, want, unreadableReason(failed.download, decode))
	}
}
