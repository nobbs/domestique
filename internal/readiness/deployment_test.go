package readiness

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readinessPort is the port the shipped container and the deployment files agree
// on. It is restated here rather than imported, because the point of these tests
// is that the image, the compose file, and the deploy script all still name the
// same one as internal/config defaults to.
const readinessPort = "8081"

// The image has to advertise the probe's port, or a host copying the published
// ports has nothing to publish.
func TestTheImageExposesTheReadinessPort(t *testing.T) {
	dockerfile := readRepositoryFile(t, "Dockerfile")

	expose := regexp.MustCompile(`(?m)^EXPOSE .*$`).FindString(dockerfile)
	require.NotEmpty(t, expose, "the Dockerfile must expose its ports")
	assert.Contains(t, expose, readinessPort)
	assert.Contains(t, expose, "8080", "the served port must stay exposed")
}

// The binary embeds the Bilifit project's roads, and its licence asks to travel
// with every copy.
func TestTheImageCarriesTheLicenceOfTheEmbeddedRoads(t *testing.T) {
	const licence = "internal/mywhoosh/roads/LICENSE"

	assert.Contains(t, readRepositoryFile(t, licence), "MIT License")
	assert.Contains(t, readRepositoryFile(t, "Dockerfile"),
		"COPY --from=build /src/"+licence+" /usr/share/licenses/")
}

// Loopback only, on the file an operator starts from. A readiness probe
// published on a public address would be the one unauthenticated endpoint on the
// internet.
func TestTheComposeFilePublishesReadinessToLoopbackOnly(t *testing.T) {
	contents := readRepositoryFile(t, "docs/compose.example.yml")

	assert.Contains(t, contents, `"127.0.0.1:`+readinessPort+`:`+readinessPort+`"`)
	for line := range strings.SplitSeq(contents, "\n") {
		if !strings.Contains(line, ":"+readinessPort+":"+readinessPort) {
			continue
		}
		assert.Contains(t, line, "127.0.0.1:", "line %q publishes readiness off loopback", line)
	}
}

// Docker's default ten-second grace period is shorter than the fifteen the
// service spends draining its listeners, so a recreate can cut shutdown off. The
// two numbers sit in different files and neither names the other. Only the
// bounded part is compared: the scheduler drain and an in-flight manual sync have
// no deadline, and a long reconciliation is still cut off, safely, under WAL.
func TestTheComposeFileOutwaitsTheServiceShutdown(t *testing.T) {
	grace := composeStopGracePeriod(t, "domestique")
	drain := serviceShutdownTimeout(t)

	assert.Greater(t, grace, drain,
		"docs/compose.example.yml gives the container %s to stop, and cmd/domestique/main.go "+
			"spends up to %s draining its listeners before it starts waiting on anything else",
		grace, drain)
}

// Traefik's own drain is as long as Docker's default grace period, so without a
// longer one the proxy can be killed mid-shutdown.
func TestTheComposeFileOutwaitsTheProxyShutdown(t *testing.T) {
	t.Parallel()

	const traefikGraceTimeout = 10 * time.Second

	assert.Greater(t, composeStopGracePeriod(t, "traefik"), traefikGraceTimeout)
}

// composeStopGracePeriod returns how long the documented deployment lets a
// service's container take to stop.
func composeStopGracePeriod(t *testing.T, service string) time.Duration {
	t.Helper()

	compose := readRepositoryFile(t, "docs/compose.example.yml")

	_, block, found := strings.Cut(compose, "\n  "+service+":\n")
	require.True(t, found, "the compose file must declare the %s service", service)
	if next := regexp.MustCompile(`(?m)^ {0,2}[^\s#]`).FindStringIndex(block); next != nil {
		block = block[:next[0]]
	}

	match := regexp.MustCompile(`(?m)^ {4}stop_grace_period: (\S+)$`).FindStringSubmatch(block)
	require.Len(t, match, 2, "the %s service must declare a stop_grace_period", service)

	period, err := time.ParseDuration(match[1])
	require.NoError(t, err)

	return period
}

// serviceShutdownTimeout returns the budget the service gives its own listeners.
func serviceShutdownTimeout(t *testing.T) time.Duration {
	t.Helper()

	main := readRepositoryFile(t, "cmd/domestique/main.go")

	match := regexp.MustCompile(`shutdownTimeout\s+= (\d+) \* time\.Second`).FindStringSubmatch(main)
	require.Len(t, match, 2, "cmd/domestique/main.go must state its shutdown timeout in whole seconds")

	seconds, err := strconv.Atoi(match[1])
	require.NoError(t, err)

	return time.Duration(seconds) * time.Second
}

// The deploy gate has to ask whether the new image can read its state, not only
// whether it answers HTTP, and it has to ask over loopback.
func TestTheDeployScriptGatesOnReadiness(t *testing.T) {
	script := readRepositoryFile(t, "deploy/domestique-deploy.sh")

	assert.Contains(t, script, "READY_URL:-http://127.0.0.1:"+readinessPort+"/readyz")
	assert.Contains(t, script, "wait_healthy && wait_ready && loopback_only")
}

// An unpublished port is not reported the same way by every Compose: v2 prints
// nothing, v5 prints `invalid IP:0` and still exits 0. The gate reads a
// publication by its shape — treating any output as one takes v5's answer for a
// port off loopback, and a spelling the pattern misses skips the check silently.
func TestTheDeployScriptReadsAnUnpublishedPortByShape(t *testing.T) {
	script := readRepositoryFile(t, "deploy/domestique-deploy.sh")

	match := regexp.MustCompile(`(?m)^\s*local address='([^']+)'`).FindStringSubmatch(script)
	require.Len(t, match, 2, "wait_ready must match a published port against a pattern")
	address := regexp.MustCompile(match[1])

	assert.False(t, address.MatchString(""), "no output means no publication")
	assert.False(t, address.MatchString("invalid IP:0"), "Compose v5 says this when nothing is published")

	// Every one of these is a publication, and each has to reach the loopback
	// check below rather than be mistaken for the absence of one.
	for _, published := range []string{
		"127.0.0.1:" + readinessPort,
		"0.0.0.0:" + readinessPort,
		"[::1]:" + readinessPort,
		"[::]:" + readinessPort,
		":::" + readinessPort,
	} {
		assert.True(t, address.MatchString(published), "%q is a published port", published)
	}
}

// Compose prints one line per mapping. A port published on loopback and on a
// public address at once is still published on the public one, so the check runs
// over every line rather than over the first.
func TestTheDeployScriptChecksEveryPublishedMapping(t *testing.T) {
	script := readRepositoryFile(t, "deploy/domestique-deploy.sh")

	assert.Contains(t, script, `done <<< "${published}"`)
}

func TestTheDeployScriptFindsTheSchemaRefusalInALongLog(t *testing.T) {
	t.Parallel()

	script := readRepositoryFile(t, "deploy/domestique-deploy.sh")
	check := regexp.MustCompile(`(?m)^schema_ahead_of_binary\(\) \{\n(?: {2}.*\n)+\}`).FindString(script)
	require.NotEmpty(t, check)

	for name, testCase := range map[string]struct {
		line  string
		found bool
	}{
		"refused":   {line: "state schema version is newer than this service", found: true},
		"unrelated": {line: "listening"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The log goes on long after the match, so a reader that stops there
			// breaks the writer's pipe.
			//nolint:gosec // The script is this repository's own.
			command := exec.CommandContext(t.Context(), "bash", "-c", "set -euo pipefail\nCOMPOSE_SERVICE=domestique\n"+
				"compose() { echo '"+testCase.line+"'; seq 200000; }\n"+check+"\nschema_ahead_of_binary")

			err := command.Run()

			if testCase.found {
				require.NoError(t, err)
				return
			}
			var exit *exec.ExitError
			require.ErrorAs(t, err, &exit)
			assert.Equal(t, 1, exit.ExitCode())
		})
	}
}

// Every gate above is a property of the script the host runs, not of the script
// in this repository, and the two were three changes apart before the deploy job
// started sending its copy over. These tests are only worth their assertions
// while that step is there, and while it runs before the deploy it applies to.
func TestTheDeployJobInstallsTheScriptBeforeDeploying(t *testing.T) {
	job := deployJob(t)

	install := strings.Index(job, "--install-self")
	require.NotEqual(t, -1, install, "the deploy job must send the repository's copy of the script")
	assert.Contains(t, job, "< deploy/domestique-deploy.sh", "the copy sent must be this repository's")

	deploy := strings.Index(job, `domestique-deploy.sh "${DIGEST}"`)
	require.NotEqual(t, -1, deploy, "the deploy job must still deploy the published digest")
	assert.Less(t, install, deploy, "the script is installed before the deploy it applies to")
}

// The deploy job on its own, comments dropped. Read from the whole workflow the
// assertions above are satisfied by an install in any job in any order, which is
// the thing they pin; read with comments, by a comment naming the flag.
func deployJob(t *testing.T) string {
	t.Helper()
	workflow := readRepositoryFile(t, ".github/workflows/ci.yml")

	start := regexp.MustCompile(`(?m)^ {2}deploy:$`).FindStringIndex(workflow)
	require.NotNil(t, start, "ci.yml must have a deploy job")

	job := workflow[start[1]:]
	if next := regexp.MustCompile(`(?m)^ {2}\S`).FindStringIndex(job); next != nil {
		job = job[:next[0]]
	}

	var steps []string
	for line := range strings.SplitSeq(job, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			steps = append(steps, line)
		}
	}

	return strings.Join(steps, "\n")
}

// The install path is the one input to the script that is not a digest, so what
// it accepts is a contract of its own: a script that arrives empty, mangled by a
// terminal, or unparsable is refused rather than installed and discovered at the
// next deploy — when the copy that would report the problem is the broken one.
func TestTheDeployScriptRefusesAnUninstallableScript(t *testing.T) {
	script := readRepositoryFile(t, "deploy/domestique-deploy.sh")

	start := strings.Index(script, "install_self() {")
	require.NotEqual(t, -1, start, "the script must have an install_self to constrain")
	install := script[start:]

	assert.Contains(t, install, `[[ ! -s "${incoming}" ]]`, "an empty script is refused")
	assert.Contains(t, install, `grep -q $'\r'`, "a terminal-mangled script is refused")
	assert.Contains(t, install, `bash -n "${incoming}"`, "a script that does not parse is refused")
	assert.Contains(t, install, `mv "${incoming}" "${self}"`, "the running file is renamed over, not truncated")
	assert.Contains(t, install, `trap 'rm -f "${incoming}"' EXIT`, "no path leaves a temporary file on the host")
}

// Superseded images are pruned by the digest each image carries, not the one the
// listing prints. `docker images` leaves that column empty for an image whose tag
// has moved on, which is every image the prune is for.
func TestTheDeployScriptPrunesByRepositoryDigest(t *testing.T) {
	script := readRepositoryFile(t, "deploy/domestique-deploy.sh")

	assert.Contains(t, script, "{{range .RepoDigests}}")
	assert.NotContains(t, script, "{{.Repository}} {{.Digest}}")
}

// The action verifies a checksum on download only, so a restored cache entry
// would reach the runner unchecked, next to the tailnet identity.
func TestTheDeployJobJoinsTheTailnetWithoutACache(t *testing.T) {
	t.Parallel()

	workflow := readRepositoryFile(t, ".github/workflows/ci.yml")
	_, step, found := strings.Cut(workflow, "- name: Join the tailnet\n")
	require.True(t, found)
	step, _, found = strings.Cut(step, "- name: ")
	require.True(t, found)
	assert.Contains(t, step, "\n          use-cache: false\n")
}

// Tailscale Serve fronts the served listener and nothing else. If a document
// ever tells an operator to serve the readiness port, the probe is on the
// authenticated public surface and this stops being a loopback-only probe.
func TestNoDocumentServesTheReadinessPortThroughTailscale(t *testing.T) {
	root := repositoryRoot(t)
	paths, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	require.NoError(t, err)
	paths = append(paths, filepath.Join(root, "README.md"))

	for _, path := range paths {
		contents, readErr := os.ReadFile(path) //nolint:gosec // a repository document, named by this test
		require.NoError(t, readErr)
		for line := range strings.SplitSeq(string(contents), "\n") {
			if !strings.Contains(line, "tailscale serve") {
				continue
			}
			assert.NotContains(t, line, readinessPort, "%s serves the readiness port: %q", path, line)
		}
	}
}

// The container smoke test is worth running only while it runs the container an
// operator deploys. Each pair below is one line of the documented runtime and the
// flag reproducing it, so relaxing either file fails here. Asserted in this
// package because the probe the smoke test waits for is this package's.
func TestTheContainerSmokeTestRunsTheDocumentedRuntime(t *testing.T) {
	// The compose file is compared with its whitespace collapsed, so a pair can
	// name a clause that spans two lines of YAML — dropping capabilities is one —
	// without depending on how deeply it happens to be indented.
	compose := strings.Join(strings.Fields(readRepositoryFile(t, "docs/compose.example.yml")), " ")
	smoke := readRepositoryFile(t, "dev/container-smoke.sh")

	for name, pair := range map[string]struct{ documented, asserted string }{
		"unprivileged user":   {`user: "65532:65532"`, `IMAGE_USER="65532:65532"`},
		"read-only root":      {"read_only: true", "--read-only"},
		"no capabilities":     {"cap_drop: - ALL", "--cap-drop ALL"},
		"no new privileges":   {"no-new-privileges:true", "--security-opt no-new-privileges"},
		"temporary directory": {"/tmp:mode=1777,nosuid,nodev,noexec", "--tmpfs /tmp:mode=1777,nosuid,nodev,noexec"},
		"writable state":      {"/var/lib/domestique", `STATE_PATH="/var/lib/domestique"`},
		"read-only config":    {"/etc/domestique/config.toml:ro", `--volume "${CONFIG_FILE}:${CONFIG_PATH}:ro"`},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Contains(t, compose, pair.documented, "the documented deployment no longer says this")
			assert.Contains(t, smoke, pair.asserted, "the smoke test no longer runs the container this way")
		})
	}
}

// Both probes, on both listeners. A smoke test that asked only for liveness would
// pass a container that answers HTTP and cannot read its own state, which is the
// deployment failure the readiness probe exists to catch.
func TestTheContainerSmokeTestProbesBothListeners(t *testing.T) {
	smoke := readRepositoryFile(t, "dev/container-smoke.sh")

	assert.Contains(t, smoke, "/healthz")
	assert.Contains(t, smoke, "/readyz")
	assert.Contains(t, smoke, `readiness_address = ":`+readinessPort+`"`)
	assert.Contains(t, smoke, `:${READINESS_PORT}:`+readinessPort)
}

func readRepositoryFile(t *testing.T, name string) string {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), name)) //nolint:gosec // a repository file, named by this test
	require.NoError(t, err)

	return string(contents)
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	return root
}
