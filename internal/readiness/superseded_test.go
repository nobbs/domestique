package readiness

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGitHub answers the three reads superseded.sh makes, for a branch where
// commits b and c follow a. The jobs of each come from FAKE_B and FAKE_C.
const fakeGitHub = `#!/usr/bin/env bash
set -euo pipefail
while [[ "$1" != repos/* ]]; do shift; done
case "$1" in
  */compare/a...*) body='{"commits":[{"sha":"b"},{"sha":"c"}]}' ;;
  */compare/b...*) body='{"commits":[{"sha":"c"}]}' ;;
  */compare/c...*) body='{"commits":[]}' ;;
  *head_sha=b) body='{"workflow_runs":[{"id":"run-b"}]}' ;;
  *head_sha=c) body='{"workflow_runs":[{"id":"run-c"}]}' ;;
  */runs/run-b/jobs*) body="{\"jobs\":[${FAKE_B}]}" ;;
  */runs/run-c/jobs*) body="{\"jobs\":[${FAKE_C}]}" ;;
  *) echo "HTTP 404: $1" >&2; exit 1 ;;
esac
while [[ "$1" != --jq ]]; do shift; done
jq -r "$2" <<< "${body}"
`

func superseded(t *testing.T, job, sha, jobsOfB, jobsOfC string) (string, error) {
	t.Helper()
	bin := t.TempDir()
	//nolint:gosec // the stub has to be executable
	require.NoError(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGitHub), 0o700))
	//nolint:gosec // the repository's own script, with arguments from this file
	command := exec.CommandContext(t.Context(), "../../.github/scripts/superseded.sh", job)
	command.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_REPOSITORY=owner/repo", "GITHUB_REF_NAME=main", "GITHUB_SHA="+sha,
		"FAKE_B="+jobsOfB, "FAKE_C="+jobsOfC)
	answer, err := command.Output()

	return strings.TrimSpace(string(answer)), err
}

func TestARunOnMainStepsAsideOnlyForALaterCommitThatReplacesIt(t *testing.T) {
	t.Parallel()

	const (
		waiting     = `{"name":"Publish","status":"pending","conclusion":null,"steps":[]}`
		published   = `{"name":"Publish","status":"completed","conclusion":"success","steps":[{"name":"Build and publish image","conclusion":"success"}]}`
		steppedOver = `{"name":"Publish","status":"completed","conclusion":"success","steps":[{"name":"Build and publish image","conclusion":"skipped"}]}`
		failed      = `{"name":"Publish","status":"completed","conclusion":"failure","steps":[{"name":"Build and publish image","conclusion":"failure"}]}`
		noImage     = `{"name":"Publish","status":"completed","conclusion":"skipped","steps":[]}`
		deployed    = `{"name":"Deploy","status":"completed","conclusion":"success","steps":[]}`
		deploying   = `{"name":"Deploy","status":"in_progress","conclusion":null,"steps":[]}`
	)

	for name, test := range map[string]struct {
		job, sha, jobsOfB, jobsOfC, want string
	}{
		"publish yields to one that waits":              {"publish", "b", waiting, waiting, "c"},
		"publish yields to one that published":          {"publish", "a", published, noImage, "b"},
		"publish ignores one that failed":               {"publish", "b", waiting, failed, ""},
		"publish ignores one that builds no image":      {"publish", "b", waiting, noImage, ""},
		"publish ignores one that itself stepped aside": {"publish", "a", steppedOver, failed, ""},
		"the newest commit publishes":                   {"publish", "c", published, waiting, ""},
		"deploy yields to one that is deployed":         {"deploy", "a", published, deployed, "c"},
		"deploy ignores one that is only published":     {"deploy", "a", published, waiting, ""},
		"deploy ignores one still deploying":            {"deploy", "a", deploying, noImage, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := superseded(t, test.job, test.sha, test.jobsOfB, test.jobsOfC)
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestAFailedLookupIsNotAnAnswer(t *testing.T) {
	t.Parallel()
	_, err := superseded(t, "deploy", "unknown", "", "")
	assert.Error(t, err)
}

// The script recognises a real publish by this step's name.
func TestThePublishJobKeepsTheStepNameTheLookupReads(t *testing.T) {
	t.Parallel()
	workflow := readRepositoryFile(t, ".github/workflows/ci.yml")
	assert.Contains(t, workflow, "- name: Build and publish image\n")
}
