package readiness

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A base image tag can be offered on a different day than the release it
// follows. Unequal pins would build the shipped binary or bundle with a version
// no check ran on, so the gate stays red until all of them have moved.
func TestTheImageBuildsWithThePinnedToolchain(t *testing.T) {
	dockerfile := readRepositoryFile(t, "Dockerfile")
	mise := readRepositoryFile(t, ".mise.toml")

	goPin := onlyVersion(t, mise, `(?m)^go = "([^"]+)"$`)
	assert.Equal(t, goPin, onlyVersion(t, dockerfile, `dhi\.io/golang:([0-9.]+)-dev@`),
		"the Dockerfile's Go image must match .mise.toml")
	assert.Equal(t, goPin, onlyVersion(t, readRepositoryFile(t, "go.mod"), `(?m)^go (\S+)$`),
		"go.mod must match .mise.toml")

	nodePin := onlyVersion(t, mise, `(?m)^node = "([^"]+)"$`)
	assert.Equal(t, nodePin, onlyVersion(t, dockerfile, `dhi\.io/node:([0-9.]+)-dev@`),
		"the Dockerfile's Node image must match .mise.toml")
}

// onlyVersion returns what pattern captures, which contents must hold once.
func onlyVersion(t *testing.T, contents, pattern string) string {
	t.Helper()

	matches := regexp.MustCompile(pattern).FindAllStringSubmatch(contents, -1)
	require.Len(t, matches, 1, "%s must match exactly once", pattern)

	return matches[0][1]
}
