package config

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadUsesFileSecretsAndDefaults(t *testing.T) {
	configPath, key := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)

	assert.Equal(t, key, settings.State.EncryptionKey(), "State.EncryptionKey()")
	assert.Equal(t, testBrowserOriginURL, settings.HTTP.BrowserOriginURL, "HTTP.BrowserOriginURL")
	assert.Equal(t, slog.LevelInfo, settings.Log.Level, "Log.Level")
}

func TestLoadReadsTheLogLevelFromTheEnvironment(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath, "\n[log]\nlevel = \"warn\"\n")
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"LOG__LEVEL", "debug")

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, slog.LevelDebug, settings.Log.Level, "Log.Level")
}

// The origin is the gate every state-changing request is checked against, and
// the one Wahoo sends an authorization back to. A trailing slash is the same
// origin spelled differently, and would otherwise reach both as a URL nothing
// matches.
func TestLoadDropsATrailingSlashFromTheBrowserOrigin(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	replaceInFile(t, configPath, testBrowserOriginURL+`"`, testBrowserOriginURL+`/"`)
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, testBrowserOriginURL, settings.HTTP.BrowserOriginURL, "HTTP.BrowserOriginURL")
}

func TestLoadCarriesThePinnedImageReferenceWithoutTreatingItAsASetting(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	reference := "ghcr.io/nobbs/domestique@sha256:" + strings.Repeat("ab", 32)
	t.Setenv(imageReferenceEnv, reference)

	// Every other DOMESTIQUE_ variable is a setting and an unknown one is fatal,
	// so this has to be consumed rather than left for Koanf to trip over. The
	// deployed compose file passes it, which means getting this wrong would stop
	// the service from starting at all.
	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, reference, settings.ImageReference, "ImageReference")
	// Taken out of the environment, so nothing later in startup can read a
	// deployment fact out of it by accident.
	_, found := os.LookupEnv(imageReferenceEnv)
	assert.Falsef(t, found, "%s is still set after Load()", imageReferenceEnv)
}

func TestLoadReportsNoImageReferenceWhenTheHostNamedNone(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Empty(t, settings.ImageReference, "a host that pinned no image must report none")
}

func TestLoadDirectSecretWinsAndIsCleared(t *testing.T) {
	directory := t.TempDir()
	configPath, _ := writeValidConfiguration(t, directory)
	removeConfigurationLine(t, configPath, "encryption_key_file =")
	t.Setenv(configFileEnv, configPath)
	var key [32]byte
	for index := range key {
		key[index] = byte(index + 9)
	}
	t.Setenv(envPrefix+"STATE__ENCRYPTION_KEY", base64.RawURLEncoding.EncodeToString(key[:]))

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, key, settings.State.EncryptionKey(), "State.EncryptionKey()")
	_, found := os.LookupEnv(envPrefix + "STATE__ENCRYPTION_KEY")
	assert.False(t, found, "the direct secret environment value remains after Load()")
}

func TestLoadFileEnvironmentOverridesTOML(t *testing.T) {
	directory := t.TempDir()
	configPath, _ := writeValidConfiguration(t, directory)
	var key [32]byte
	for index := range key {
		key[index] = byte(index + 17)
	}
	overridePath := writeSecretFile(t, directory, "overridden-state-key", base64.RawURLEncoding.EncodeToString(key[:]))
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"STATE__ENCRYPTION_KEY_FILE", overridePath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, key, settings.State.EncryptionKey(), "State.EncryptionKey()")
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, path string)
		want   string
	}{
		{
			name: "an unknown log level",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				appendToFile(t, path, "\n[log]\nlevel = \"loud\"\n")
			},
			want: "log.level",
		},
		{
			name: "literal TOML secret",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, "encryption_key_file = ", "encryption_key = \"not-allowed\"\n# encryption_key_file = ")
			},
			want: "literal secret",
		},
		{
			// Everything but the listeners, the identity gate and the state file
			// moved into the database. A config.toml still naming one has to be
			// told: the value is no longer read, and a silent start would run on
			// whatever the database says.
			name: "a setting that moved to the database",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				appendToFile(t, path, "\n[wahoo]\nclient_id = \"client-id\"\n")
			},
			want: "wahoo",
		},
		{
			name: "a source that moved to the database",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				appendToFile(t, path, "\n[veloplanner]\nbase_url = \"https://veloplanner.example.test\"\n")
			},
			want: "veloplanner",
		},
		{
			name: "unknown setting",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				appendToFile(t, path, "\n[unknown]\nsetting = true\n")
			},
			want: "decoding configuration",
		},
		{
			name: "no browser origin",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				removeConfigurationLine(t, path, "browser_origin_url = ")
			},
			want: "http.browser_origin_url",
		},
		{
			name: "a browser origin that is not https",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, testBrowserOriginURL, "http://domestique.example.ts.net")
			},
			want: "http.browser_origin_url",
		},
		{
			// The callback path is appended to it, and every state-changing
			// request is compared against it, so a value carrying a path of its
			// own is neither.
			name: "a browser origin carrying a path",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, testBrowserOriginURL, testBrowserOriginURL+"/domestique")
			},
			want: "must be an origin",
		},
		{
			name: "a relative state database path",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, "database_path = \"", "database_path = \"state/")
			},
			want: "state.database_path",
		},
		{
			name: "readiness address sharing the served port",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, "listen_address = \":8080\"", "listen_address = \":8080\"\nreadiness_address = \":8080\"")
			},
			want: "must not be http.listen_address",
		},
		{
			name: "readiness address naming a host",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, "listen_address = \":8080\"", "listen_address = \":8080\"\nreadiness_address = \"0.0.0.0:8081\"")
			},
			want: "http.readiness_address",
		},
		{
			name: "readiness address without a port",
			mutate: func(t *testing.T, path string) {
				t.Helper()
				replaceInFile(t, path, "listen_address = \":8080\"", "listen_address = \":8080\"\nreadiness_address = \":0\"")
			},
			want: "valid port",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configPath, _ := writeValidConfiguration(t, t.TempDir())
			test.mutate(t, configPath)
			t.Setenv(configFileEnv, configPath)

			_, err := Load()
			require.ErrorContains(t, err, test.want)
		})
	}
}

func TestLoadDoesNotExposeSecretFilePath(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	secretPath := filepath.Join(t.TempDir(), "sensitive-secret-path")
	replaceInFile(t, configPath, `encryption_key_file = "`, `encryption_key_file = "`+secretPath)
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.Error(t, err, "an unreadable secret file must stop the service")
	assert.NotContains(t, err.Error(), secretPath, "Load() exposed the secret file path")
}

func TestLoadRejectsAmbiguousSecretEnvironment(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"STATE__ENCRYPTION_KEY", "direct-secret")
	t.Setenv(envPrefix+"STATE__ENCRYPTION_KEY_FILE", "/run/secrets/state-key")

	_, err := Load()
	require.ErrorContains(t, err, "both direct and file environment")
	assert.NotContains(t, err.Error(), "direct-secret", "Load() exposed the direct secret")
}

func TestLoadClearsDirectSecretsWhenValidationFails(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	replaceInFile(t, configPath, `listen_address = ":8080"`, `listen_address = "8080"`)
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"STATE__ENCRYPTION_KEY", "direct-state-key")

	_, err := Load()
	require.ErrorContains(t, err, "http.listen_address")

	_, found := os.LookupEnv(envPrefix + "STATE__ENCRYPTION_KEY")
	assert.False(t, found, "the direct secret environment value remains after a failed Load()")
}

const (
	testBrowserOriginURL = "https://domestique.example.ts.net"
	testAuth0Domain      = "tenant.eu.auth0.com"
	testClientSecret     = "auth0-client-secret-value" //nolint:gosec // G101: a fixture value, not a credential
)

func writeValidConfiguration(t *testing.T, directory string) (configPath string, key [32]byte) {
	t.Helper()

	for index := range key {
		key[index] = byte(index + 1)
	}
	keyPath := writeSecretFile(t, directory, "state-key", base64.RawURLEncoding.EncodeToString(key[:]))
	clientSecretPath := writeSecretFile(t, directory, "auth0-client-secret", testClientSecret)

	contents := fmt.Sprintf(`
[http]
listen_address = ":8080"
browser_origin_url = %q

[auth.auth0]
domain = %q
client_id = "client-id"
client_secret_file = %q

[state]
database_path = %q
encryption_key_file = %q
`, testBrowserOriginURL, testAuth0Domain, clientSecretPath, filepath.Join(directory, "state.db"), keyPath)
	configPath = filepath.Join(directory, "config.toml")
	require.NoErrorf(t, os.WriteFile(configPath, []byte(contents), 0o600), "WriteFile(%q)", configPath)

	return configPath, key
}

func writeSecretFile(t *testing.T, directory, name, value string) string {
	t.Helper()

	path := filepath.Join(directory, name)
	require.NoErrorf(t, os.WriteFile(path, []byte(value+"\n"), 0o600), "WriteFile(%q)", path)

	return path
}

func replaceInFile(t *testing.T, path, old, replacement string) {
	t.Helper()

	//nolint:gosec // The test passes only a path in its own temporary directory.
	contents, err := os.ReadFile(path)
	require.NoErrorf(t, err, "ReadFile(%q)", path)
	require.Containsf(t, string(contents), old, "the configuration has nothing to replace")

	updated := bytes.Replace(contents, []byte(old), []byte(replacement), 1)
	//nolint:gosec // The test passes only a path in its own temporary directory.
	require.NoErrorf(t, os.WriteFile(path, updated, 0o600), "WriteFile(%q)", path)
}

func appendToFile(t *testing.T, path, text string) {
	t.Helper()

	//nolint:gosec // The test passes only a path in its own temporary directory.
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	require.NoErrorf(t, err, "OpenFile(%q)", path)
	defer func() {
		assert.NoErrorf(t, file.Close(), "Close(%q)", path)
	}()

	_, err = file.WriteString(text)
	require.NoErrorf(t, err, "WriteString(%q)", path)
}

func removeConfigurationLine(t *testing.T, path, prefix string) {
	t.Helper()

	//nolint:gosec // The test passes only a path in its own temporary directory.
	contents, err := os.ReadFile(path)
	require.NoErrorf(t, err, "ReadFile(%q)", path)

	lines := strings.Split(string(contents), "\n")
	for index, line := range lines {
		if strings.HasPrefix(line, prefix) {
			copy(lines[index:], lines[index+1:])
			updated := lines[:len(lines)-1]
			//nolint:gosec // The test passes only a path in its own temporary directory.
			require.NoErrorf(t, os.WriteFile(path, []byte(strings.Join(updated, "\n")), 0o600),
				"WriteFile(%q)", path)

			return
		}
	}

	require.Failf(t, "nothing to remove", "the configuration has no line beginning with %q", prefix)
}

func TestLoadReadsAuth0(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, testAuth0Domain, settings.Auth.Auth0.Domain, "Domain")
	assert.Equal(t, "client-id", settings.Auth.Auth0.ClientID, "ClientID")
	assert.Equal(t, []byte(testClientSecret), settings.Auth.Auth0.ClientSecret(), "ClientSecret()")
	assert.Empty(t, settings.Auth.Auth0.Connection, "Connection is optional")
}

func TestLoadReadsTheAuth0Connection(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	replaceInFile(t, configPath, `client_id = "client-id"`, "client_id = \"client-id\"\nconnection = \"example-social\"")
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "example-social", settings.Auth.Auth0.Connection, "Connection")
}

// The sign-in provider is the only gate this service has, so a half-configured
// section is refused at startup rather than left to fail on the first sign-in.
func TestLoadRejectsPartialAuth0(t *testing.T) {
	//nolint:gosec // G101: configuration keys and error text, not credentials
	for prefix, want := range map[string]string{
		"domain = ":             "auth.auth0.domain",
		"client_id = ":          "auth.auth0.client_id",
		"client_secret_file = ": "auth0 client secret is not configured",
	} {
		t.Run(prefix, func(t *testing.T) {
			configPath, _ := writeValidConfiguration(t, t.TempDir())
			removeConfigurationLine(t, configPath, prefix)
			t.Setenv(configFileEnv, configPath)

			_, err := Load()
			require.ErrorContains(t, err, want)
		})
	}
}

// The SDK builds `https://<domain>`, so anything but a bare host would name a
// different issuer than the one the ID token has to claim.
func TestLoadHoldsTheAuth0DomainToABareHost(t *testing.T) {
	refused := map[string]string{
		"scheme":            "https://tenant.eu.auth0.com",
		"path":              "tenant.eu.auth0.com/authorize",
		"query":             "tenant.eu.auth0.com?a=b",
		"fragment":          "tenant.eu.auth0.com#a",
		"userinfo":          "user@tenant.eu.auth0.com",
		"no port":           "127.0.0.1:",
		"too many colons":   "127.0.0.1:8443:9000",
		"port without host": ":8443",
	}
	for name, value := range refused {
		t.Run(name, func(t *testing.T) {
			configPath, _ := writeValidConfiguration(t, t.TempDir())
			replaceInFile(t, configPath, testAuth0Domain, value)
			t.Setenv(configFileEnv, configPath)

			_, err := Load()
			require.ErrorContains(t, err, "auth.auth0.domain")
		})
	}

	// A port is allowed: the development issuer runs on loopback.
	t.Run("host and port", func(t *testing.T) {
		configPath, _ := writeValidConfiguration(t, t.TempDir())
		replaceInFile(t, configPath, testAuth0Domain, "127.0.0.1:8443")
		t.Setenv(configFileEnv, configPath)

		settings, err := Load()
		require.NoError(t, err)
		assert.Equal(t, "127.0.0.1:8443", settings.Auth.Auth0.Domain, "Domain")
	})
}

func TestLoadRejectsALiteralAuth0ClientSecret(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	replaceInFile(t, configPath, "client_secret_file = ", "client_secret = \"not-allowed\"\n# client_secret_file = ")
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.ErrorContains(t, err, "literal secret")
	assert.NotContains(t, err.Error(), "not-allowed", "Load() exposed the literal secret")
}

func TestLoadRejectsAmbiguousAuth0ClientSecretInputs(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"AUTH__AUTH0__CLIENT_SECRET", "direct-client-secret")

	_, err := Load()
	require.ErrorContains(t, err, "both direct and file inputs")
	assert.NotContains(t, err.Error(), "direct-client-secret", "Load() exposed the direct secret")
}

func TestLoadClearsTheDirectAuth0ClientSecret(t *testing.T) {
	directory := t.TempDir()
	configPath, _ := writeValidConfiguration(t, directory)
	removeConfigurationLine(t, configPath, "client_secret_file = ")
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"AUTH__AUTH0__CLIENT_SECRET", "direct-client-secret")

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, []byte("direct-client-secret"), settings.Auth.Auth0.ClientSecret(), "ClientSecret()")
	_, found := os.LookupEnv(envPrefix + "AUTH__AUTH0__CLIENT_SECRET")
	assert.False(t, found, "the direct secret environment value remains after Load()")
}

func TestLoadDefaultsTheReadinessListenerToItsOwnPort(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, defaultReadinessAddress, settings.HTTP.ReadinessAddress, "HTTP.ReadinessAddress")
}

func TestLoadReadsAConfiguredReadinessListener(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	replaceInFile(t, configPath, `listen_address = ":8080"`, "listen_address = \":8080\"\nreadiness_address = \":9090\"")
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, ":9090", settings.HTTP.ReadinessAddress, "HTTP.ReadinessAddress")
}

func TestLoadLeavesTheAnalysisOffWithoutAToken(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.False(t, settings.Analysis.Enabled(), "Analysis.Enabled()")
	assert.Empty(t, settings.Analysis.ClaudeToken(), "Analysis.ClaudeToken()")
}

func TestLoadReadsTheClaudeTokenFromAFile(t *testing.T) {
	directory := t.TempDir()
	configPath, _ := writeValidConfiguration(t, directory)
	tokenPath := writeSecretFile(t, directory, "claude-token", "claude-token-value")
	appendToFile(t, configPath, fmt.Sprintf("\n[analysis]\nclaude_token_file = %q\n", tokenPath))
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.True(t, settings.Analysis.Enabled(), "Analysis.Enabled()")
	assert.Equal(t, []byte("claude-token-value"), settings.Analysis.ClaudeToken(), "Analysis.ClaudeToken()")
	assert.Equal(t, DefaultClaudeExecutable, settings.Analysis.ClaudeExecutable, "Analysis.ClaudeExecutable")
}

func TestLoadClearsTheDirectClaudeToken(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"ANALYSIS__CLAUDE_TOKEN", "direct-claude-token")

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, []byte("direct-claude-token"), settings.Analysis.ClaudeToken(), "Analysis.ClaudeToken()")
	_, found := os.LookupEnv(envPrefix + "ANALYSIS__CLAUDE_TOKEN")
	assert.False(t, found, "the direct secret environment value remains after Load()")
}

func TestLoadRejectsALiteralClaudeToken(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath, "\n[analysis]\nclaude_token = \"not-allowed\"\n")
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.ErrorContains(t, err, "literal secret")
	assert.NotContains(t, err.Error(), "not-allowed", "Load() exposed the literal secret")
}

func TestLoadRejectsAmbiguousClaudeTokenInputs(t *testing.T) {
	directory := t.TempDir()
	configPath, _ := writeValidConfiguration(t, directory)
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"ANALYSIS__CLAUDE_TOKEN", "direct-claude-token")
	t.Setenv(envPrefix+"ANALYSIS__CLAUDE_TOKEN_FILE", writeSecretFile(t, directory, "claude-token", "file-token"))

	_, err := Load()
	require.ErrorContains(t, err, "both direct and file environment")
	assert.NotContains(t, err.Error(), "direct-claude-token", "Load() exposed the direct secret")
}

func TestLoadRejectsAnEmptyClaudeTokenFileInTOML(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath, "\n[analysis]\nclaude_token_file = \"\"\n")
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.ErrorContains(t, err, "claude token is not configured")
}

func TestLoadRejectsAnEmptyClaudeTokenFileOverride(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	t.Setenv(envPrefix+"ANALYSIS__CLAUDE_TOKEN_FILE", "")

	_, err := Load()
	require.ErrorContains(t, err, "claude token is not configured")
}

func TestLoadLeavesThePlanningOffWithoutTheSection(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.False(t, settings.Planning.Enabled(), "Planning.Enabled()")
}

func TestLoadParsesThePlanningSection(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath,
		"\n[planning]\nbrouter_url = \"http://brouter:17777\"\nsegments = [\"E5_N45\", \"E5_N45\", \"E0_N0\"]\n")
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.True(t, settings.Planning.Enabled(), "Planning.Enabled()")
	assert.Equal(t, "http://brouter:17777", settings.Planning.BRouterURL, "Planning.BRouterURL")
	assert.Equal(t, []string{"E5_N45", "E0_N0"}, settings.Planning.Segments, "Planning.Segments")
}

func TestLoadRequiresBRouterURLWhenPlanningIsPresent(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath, "\n[planning]\nsegments = [\"E5_N45\"]\n")
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.ErrorContains(t, err, "planning.brouter_url")
}

func TestLoadParsesAnOptionalPhotonURL(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath,
		"\n[planning]\nbrouter_url = \"http://brouter:17777\"\nphoton_url = \"https://photon.komoot.io\"\n")
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "https://photon.komoot.io", settings.Planning.PhotonURL, "Planning.PhotonURL")
}

func TestLoadLeavesPhotonURLEmptyWhenUnnamed(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath, "\n[planning]\nbrouter_url = \"http://brouter:17777\"\n")
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Empty(t, settings.Planning.PhotonURL, "Planning.PhotonURL")
}

func TestLoadRejectsAPhotonURLWithAPath(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath,
		"\n[planning]\nbrouter_url = \"http://brouter:17777\"\nphoton_url = \"https://photon.example.test/api\"\n")
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.ErrorContains(t, err, "planning.photon_url")
}

func TestLoadRejectsABRouterURLWithAPath(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath, "\n[planning]\nbrouter_url = \"https://brouter.example.test/path\"\n")
	t.Setenv(configFileEnv, configPath)

	_, err := Load()
	require.ErrorContains(t, err, "planning.brouter_url")
}

func TestLoadRejectsInvalidSegmentTiles(t *testing.T) {
	tests := []struct {
		tile string
	}{
		{tile: "E1000_N1000"},
		{tile: "W0_N45"},
		{tile: "E7_N45"},
		{tile: "not-a-tile"},
		{tile: "E5_S0"},
		{tile: "E05_N45"},
		{tile: "E00_N00"},
	}
	for _, tt := range tests {
		t.Run(tt.tile, func(t *testing.T) {
			configPath, _ := writeValidConfiguration(t, t.TempDir())
			appendToFile(t, configPath,
				fmt.Sprintf("\n[planning]\nbrouter_url = \"http://brouter:17777\"\nsegments = [%q]\n", tt.tile))
			t.Setenv(configFileEnv, configPath)

			_, err := Load()
			require.ErrorContains(t, err, "planning.segments")
		})
	}
}

func TestLoadAcceptsTheExampleConfigurationsPlanningTiles(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	appendToFile(t, configPath,
		"\n[planning]\nbrouter_url = \"http://brouter:17777\"\n"+
			"segments = [\"E5_N45\", \"E10_N45\", \"E5_N50\", \"E10_N50\"]\n")
	t.Setenv(configFileEnv, configPath)

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t,
		[]string{"E5_N45", "E10_N45", "E5_N50", "E10_N50"}, settings.Planning.Segments, "Planning.Segments")
}

func TestLoadTakesAnotherClaudeExecutable(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	appendToFile(t, configPath, "\n[analysis]\nclaude_executable = \"/opt/claude/claude\"\n")

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "/opt/claude/claude", settings.Analysis.ClaudeExecutable, "Analysis.ClaudeExecutable")
}

func TestLoadRefusesAClaudeExecutableThatIsNotAbsolute(t *testing.T) {
	for name, value := range map[string]string{"relative": "claude", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			configPath, _ := writeValidConfiguration(t, t.TempDir())
			t.Setenv(configFileEnv, configPath)
			appendToFile(t, configPath, fmt.Sprintf("\n[analysis]\nclaude_executable = %q\n", value))

			_, err := Load()
			require.ErrorContains(t, err, "claude_executable")
		})
	}
}

func TestLoadTakesTheClaudeExecutableFromTheEnvironment(t *testing.T) {
	configPath, _ := writeValidConfiguration(t, t.TempDir())
	t.Setenv(configFileEnv, configPath)
	t.Setenv("DOMESTIQUE_ANALYSIS__CLAUDE_EXECUTABLE", "/opt/claude/claude")

	settings, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "/opt/claude/claude", settings.Analysis.ClaudeExecutable, "Analysis.ClaudeExecutable")
}
