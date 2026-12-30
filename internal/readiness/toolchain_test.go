package readiness

import (
	"regexp"
	"strings"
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

// Renovate reads an action's version from a comment on the line that pins its
// commit. Without one there it leaves the action alone and reports nothing.
func TestEveryPinnedActionNamesItsVersionOnTheSameLine(t *testing.T) {
	t.Parallel()

	uses := regexp.MustCompile(`(?m)^\s*(?:- )?uses: ([^.\s]\S*)(.*)$`)
	version := regexp.MustCompile(`^ # v\d+\.\d+\.\d+$`)

	for _, name := range []string{".github/workflows/ci.yml", ".github/actions/setup/action.yml"} {
		pins := uses.FindAllStringSubmatch(readRepositoryFile(t, name), -1)
		require.NotEmpty(t, pins, name)
		for _, pin := range pins {
			assert.Regexp(t, version, pin[2], "%s pins %s", name, pin[1])
		}
	}
}

// The action saves by default. A pull request's copy is readable by that pull
// request alone and takes room from the shared ones.
func TestOnlyTheDefaultBranchSavesTheToolchainCache(t *testing.T) {
	t.Parallel()

	step := regexp.MustCompile(`(?m)^( *)uses: jdx/mise-action@.*\n(?:.*\S.*\n)*?( *)cache: true\n(.*)\n`)
	for _, name := range []string{".github/workflows/ci.yml", ".github/actions/setup/action.yml"} {
		content := readRepositoryFile(t, name)
		steps := step.FindAllStringSubmatch(content, -1)
		require.Len(t, steps, strings.Count(content, "uses: jdx/mise-action@"), name)
		for _, found := range steps {
			assert.Equal(t, "cache_save: ${{ github.event_name == 'push' }}", strings.TrimSpace(found[3]), name)
		}
	}
}
