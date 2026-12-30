// Package config loads and validates Domestique's startup-only configuration.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/knadh/koanf/parsers/toml/v2"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/env/v2"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"

	"github.com/nobbs/domestique/internal/runtimeconfig"
)

const (
	defaultConfigFile = "/etc/domestique/config.toml"

	// defaultReadinessAddress is the readiness listener without configuration. A
	// second port rather than a second path, so a host publishing only the served
	// one cannot reach readiness through the front door.
	defaultReadinessAddress = ":8081"
	envPrefix               = "DOMESTIQUE_"
	configFileEnv           = envPrefix + "CONFIG_FILE"
	// The image the deploying host pinned. Named for what the host already calls
	// it, so the compose passthrough needs no translation table.
	imageReferenceEnv = envPrefix + "IMAGE"
)

// Settings is the validated, startup-only configuration for one service process:
// the two listeners, the one identity allowed to reach them, and where durable
// state lives with the key that encrypts it. Everything else is a runtime setting
// held in that state; this package refuses a file carrying one, naming the key.
type Settings struct {
	// ImageReference is not configuration: it is the image the deploying host
	// pinned, passed in so the service can report which image it is. It arrives
	// here because this package refuses unknown DOMESTIQUE_ keys. Empty when unset.
	ImageReference string

	HTTP     HTTP
	Auth     Auth
	Analysis Analysis
	Planning Planning
	State    State
	Log      Log
}

// Planning configures the optional route planner. Without the section the
// planner is off: no local source.
type Planning struct {
	BRouterURL string
	// PhotonURL is optional: empty leaves a plan's waypoints unnamed.
	PhotonURL string
	Segments  []string

	enabled bool
}

// Enabled reports whether the [planning] section was present.
func (p *Planning) Enabled() bool {
	return p.enabled
}

// Analysis configures the optional ride analysis. Without a token it is off.
type Analysis struct {
	// ClaudeExecutable is the absolute path of the claude executable the
	// analysis runs; the image's bundled build unless the file names another.
	ClaudeExecutable string
	claudeToken      runtimeconfig.Secret
}

// DefaultClaudeExecutable is where the runtime image installs the bundled
// executable.
const DefaultClaudeExecutable = "/usr/local/bin/claude"

// Enabled reports whether the operator configured a Claude Code OAuth token.
func (a *Analysis) Enabled() bool {
	return a.claudeToken.IsSet()
}

// ClaudeToken returns the operator's Claude Code OAuth token, empty when none
// is configured.
func (a *Analysis) ClaudeToken() []byte {
	return a.claudeToken.Bytes()
}

// Log configures what the service writes to stderr. Output is always JSON.
type Log struct {
	Level slog.Level
}

// HTTP configures the service listeners and the origin a browser reaches the
// served one at.
type HTTP struct {
	ListenAddress string

	// ReadinessAddress is the second listener answering the readiness probe. The
	// Tailnet host publishes and serves ListenAddress; only a local health check
	// reaches this one, so the two must never share a port.
	ReadinessAddress string

	// BrowserOriginURL is the public origin a browser reaches this service at. A
	// state-changing request naming any other is refused, and the Wahoo callback
	// is this origin's own path. Startup configuration because it is the gate: a
	// value the browser could edit is a gate the browser could open.
	BrowserOriginURL string
}

// Auth identifies who is allowed to sign in to the service.
type Auth struct {
	// Auth0 configures the only gate the service has, and is required.
	Auth0 Auth0
}

// Auth0 configures the tenant that authenticates browser sign-in.
type Auth0 struct {
	// Domain is the tenant's host, optionally with a port. No scheme: the SDK
	// forces HTTPS.
	Domain string

	// ClientID names the application registered for this service.
	ClientID string

	// Connection names the tenant connection a sign-in goes straight to,
	// skipping Auth0's own login page. Empty shows that page.
	Connection string

	// clientSecret authenticates this confidential client. Held as a Secret so
	// no formatting verb reaching this struct can print it.
	clientSecret runtimeconfig.Secret
}

// ClientSecret returns the confidential client's secret. Bytes, not a string:
// the adapter takes it as bytes, and a string copy would outlive its use.
func (a *Auth0) ClientSecret() []byte {
	return a.clientSecret.Bytes()
}

// State configures durable service state.
type State struct {
	DatabasePath  string
	encryptionKey [32]byte
}

// EncryptionKey returns a copy of the key used to encrypt dynamic state.
func (s State) EncryptionKey() [32]byte {
	return s.encryptionKey
}

type rawSettings struct {
	HTTP     rawHTTP      `koanf:"http"`
	State    rawState     `koanf:"state"`
	Auth     rawAuth      `koanf:"auth"`
	Analysis rawAnalysis  `koanf:"analysis"`
	Planning *rawPlanning `koanf:"planning"`
	Log      rawLog       `koanf:"log"`
}

type rawAnalysis struct {
	// ClaudeTokenFile is nil when no file input names the key at all, which is
	// the one way to leave the analysis off; an empty path is still refused.
	ClaudeTokenFile  *string `koanf:"claude_token_file"`
	ClaudeExecutable *string `koanf:"claude_executable"`
	ClaudeToken      string  `koanf:"claude_token"`
}

// rawPlanning is a pointer field on rawSettings so an absent [planning]
// section (nil) is distinguishable from one present but empty.
type rawPlanning struct {
	BRouterURL string   `koanf:"brouter_url"`
	PhotonURL  string   `koanf:"photon_url"`
	Segments   []string `koanf:"segments"`
}

type rawLog struct {
	Level string `koanf:"level"`
}

type rawHTTP struct {
	ListenAddress    string `koanf:"listen_address"`
	ReadinessAddress string `koanf:"readiness_address"`
	BrowserOriginURL string `koanf:"browser_origin_url"`
}

type rawAuth struct {
	Auth0 rawAuth0 `koanf:"auth0"`
}

type rawAuth0 struct {
	Domain           string `koanf:"domain"`
	ClientID         string `koanf:"client_id"`
	Connection       string `koanf:"connection"`
	ClientSecret     string `koanf:"client_secret"`
	ClientSecretFile string `koanf:"client_secret_file"`
}

type rawState struct {
	DatabasePath      string `koanf:"database_path"`
	EncryptionKeyFile string `koanf:"encryption_key_file"`
	EncryptionKey     string `koanf:"encryption_key"`
}

type secretInput struct {
	name      string
	directEnv string
	fileEnv   string
	filePath  string
}

// Load reads the configured TOML file and supported environment overrides once.
// It clears direct secret environment values before returning, including on
// validation failure.
func Load() (settings *Settings, err error) {
	defer func() {
		if clearErr := clearDirectSecretEnvironments(); clearErr != nil {
			settings = nil
			if err == nil {
				err = clearErr
			} else {
				err = errors.Join(err, clearErr)
			}
		}
	}()

	path, err := configuredPath()
	if err != nil {
		return nil, err
	}

	// Consumed before Koanf reads the environment, as the configuration selector
	// is: every remaining DOMESTIQUE_ variable is a setting, and unknown is fatal.
	imageReference, referenceErr := consumeImageReference()
	if referenceErr != nil {
		return nil, referenceErr
	}

	//nolint:gosec // The trusted operator selects the sole startup configuration file.
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading configuration: %w", err)
	}

	parser := toml.Parser()
	fileValues, err := parser.Unmarshal(contents)
	if err != nil {
		return nil, fmt.Errorf("parsing configuration: %w", err)
	}
	if err := rejectLiteralSecrets(fileValues); err != nil {
		return nil, err
	}

	k := koanf.New(".")
	if err := k.Load(confmap.Provider(configurationDefaults(), "."), nil); err != nil {
		return nil, fmt.Errorf("loading defaults: %w", err)
	}
	if err := k.Load(file.Provider(path), parser); err != nil {
		return nil, fmt.Errorf("loading configuration: %w", err)
	}
	if err := k.Load(env.Provider(".", env.Opt{
		Prefix: envPrefix,
		TransformFunc: func(key, value string) (string, any) {
			trimmed := strings.TrimPrefix(key, envPrefix)
			return strings.ToLower(strings.ReplaceAll(trimmed, "__", ".")), value
		},
	}), nil); err != nil {
		return nil, fmt.Errorf("loading environment: %w", err)
	}

	var raw rawSettings
	if err := k.UnmarshalWithConf("", &raw, koanf.UnmarshalConf{
		Tag: "koanf",
		DecoderConfig: &mapstructure.DecoderConfig{
			ErrorUnused:      true,
			WeaklyTypedInput: false,
		},
	}); err != nil {
		return nil, fmt.Errorf("decoding configuration: %w", err)
	}

	built, buildErr := build(&raw)
	if buildErr != nil {
		return nil, buildErr
	}
	built.ImageReference = imageReference

	return built, nil
}

// consumeImageReference takes the pinned image reference out of the environment.
// Not validated here: the only consumer keeps just the digest it can prove.
func consumeImageReference() (string, error) {
	reference, found := os.LookupEnv(imageReferenceEnv)
	if !found {
		return "", nil
	}
	if err := os.Unsetenv(imageReferenceEnv); err != nil {
		return "", fmt.Errorf("clearing image reference: %w", err)
	}

	return reference, nil
}

func configuredPath() (string, error) {
	path, found := os.LookupEnv(configFileEnv)
	if found {
		if err := os.Unsetenv(configFileEnv); err != nil {
			return "", fmt.Errorf("clearing configuration selector: %w", err)
		}
		if strings.TrimSpace(path) == "" {
			return "", errors.New("configuration selector is empty")
		}
		return path, nil
	}

	return defaultConfigFile, nil
}

func rejectLiteralSecrets(values map[string]any) error {
	for _, path := range secretLiteralPaths() {
		if hasPath(values, path) {
			return fmt.Errorf("literal secret %q is not allowed in TOML", strings.Join(path, "."))
		}
	}

	return nil
}

func hasPath(values map[string]any, path []string) bool {
	current := values
	for index, segment := range path {
		value, found := current[segment]
		if !found {
			return false
		}
		if index == len(path)-1 {
			return true
		}

		next, ok := value.(map[string]any)
		if !ok {
			return false
		}
		current = next
	}

	return false
}

// validateAuth0 requires the section whole. It is the only gate the service
// has, so anything less than both domain and client id leaves no way to
// authenticate anyone; who that gate then admits is an Auth0 Action's claim,
// not something this file holds.
func validateAuth0(raw *rawAuth0) error {
	values := map[string]bool{
		"auth.auth0.domain":    strings.TrimSpace(raw.Domain) == "",
		"auth.auth0.client_id": strings.TrimSpace(raw.ClientID) == "",
	}

	missing := make([]string, 0, len(values))
	for key, absent := range values {
		if absent {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)

		return fmt.Errorf("auth.auth0 is required; missing %s", strings.Join(missing, ", "))
	}

	return validateAuth0Domain(strings.TrimSpace(raw.Domain))
}

// validateAuth0Domain accepts a bare host, optionally with a port: the SDK
// builds `https://<domain>` from it, so anything carrying a scheme, userinfo,
// path, query or fragment would silently produce a different issuer.
func validateAuth0Domain(domain string) error {
	invalid := errors.New("auth.auth0.domain must be a bare host such as tenant.eu.auth0.com, optionally with a port")
	if strings.ContainsAny(domain, "/?#@\\ \t") {
		return invalid
	}
	host := domain
	if strings.Contains(domain, ":") {
		split, port, err := net.SplitHostPort(domain)
		if err != nil {
			return invalid
		}
		if number, parseErr := strconv.ParseUint(port, 10, 16); parseErr != nil || number == 0 {
			return invalid
		}
		host = split
	}
	if host == "" {
		return invalid
	}

	return nil
}

func build(raw *rawSettings) (*Settings, error) {
	if err := validateListenAddress(raw.HTTP.ListenAddress); err != nil {
		return nil, err
	}
	if err := validateReadinessAddress(raw.HTTP.ReadinessAddress, raw.HTTP.ListenAddress); err != nil {
		return nil, err
	}
	browserOrigin := strings.TrimSpace(raw.HTTP.BrowserOriginURL)
	if err := runtimeconfig.ValidateHTTPSOrigin("http.browser_origin_url", browserOrigin); err != nil {
		return nil, fmt.Errorf("configuration file: %w", err)
	}
	if err := validateAuth0(&raw.Auth.Auth0); err != nil {
		return nil, err
	}
	clientSecret, err := resolveSecret(secretInput{
		name:      "auth0 client secret",
		directEnv: envPrefix + "AUTH__AUTH0__CLIENT_SECRET",
		fileEnv:   envPrefix + "AUTH__AUTH0__CLIENT_SECRET_FILE",
		filePath:  raw.Auth.Auth0.ClientSecretFile,
	})
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(raw.State.DatabasePath) {
		return nil, errors.New("state.database_path must be an absolute path")
	}

	keySecret, err := resolveSecret(secretInput{
		name:      "state encryption key",
		directEnv: envPrefix + "STATE__ENCRYPTION_KEY",
		fileEnv:   envPrefix + "STATE__ENCRYPTION_KEY_FILE",
		filePath:  raw.State.EncryptionKeyFile,
	})
	if err != nil {
		return nil, err
	}
	key, err := decodeKey(keySecret)
	if err != nil {
		return nil, err
	}
	var claudeTokenFile string
	if raw.Analysis.ClaudeTokenFile != nil {
		claudeTokenFile = *raw.Analysis.ClaudeTokenFile
	}
	claudeToken, err := resolveOptionalSecret(secretInput{
		name:      "claude token",
		directEnv: envPrefix + "ANALYSIS__CLAUDE_TOKEN",
		fileEnv:   envPrefix + "ANALYSIS__CLAUDE_TOKEN_FILE",
		filePath:  claudeTokenFile,
	}, raw.Analysis.ClaudeTokenFile != nil)
	if err != nil {
		return nil, err
	}
	claudeExecutable := DefaultClaudeExecutable
	if raw.Analysis.ClaudeExecutable != nil {
		claudeExecutable = *raw.Analysis.ClaudeExecutable
	}
	if !filepath.IsAbs(claudeExecutable) {
		return nil, errors.New("analysis.claude_executable must be an absolute path")
	}
	var level slog.Level
	if levelErr := level.UnmarshalText([]byte(strings.TrimSpace(raw.Log.Level))); levelErr != nil {
		return nil, fmt.Errorf("log.level: %w", levelErr)
	}
	planning, err := buildPlanning(raw.Planning)
	if err != nil {
		return nil, err
	}

	return &Settings{
		HTTP: HTTP{
			ListenAddress:    raw.HTTP.ListenAddress,
			ReadinessAddress: strings.TrimSpace(raw.HTTP.ReadinessAddress),
			BrowserOriginURL: strings.TrimSuffix(browserOrigin, "/"),
		},
		Auth: Auth{
			Auth0: Auth0{
				Domain:       strings.TrimSpace(raw.Auth.Auth0.Domain),
				ClientID:     strings.TrimSpace(raw.Auth.Auth0.ClientID),
				Connection:   strings.TrimSpace(raw.Auth.Auth0.Connection),
				clientSecret: clientSecret,
			},
		},
		State: State{
			DatabasePath:  raw.State.DatabasePath,
			encryptionKey: key,
		},
		Analysis: Analysis{ClaudeExecutable: claudeExecutable, claudeToken: claudeToken},
		Planning: planning,
		Log:      Log{Level: level},
	}, nil
}

// tilePattern matches a BRouter 5°×5° segment tile name: a hemisphere letter,
// a longitude, an underscore, a hemisphere letter, and a latitude.
var tilePattern = regexp.MustCompile(`^([EW])(0|[1-9]\d*)_([NS])(0|[1-9]\d*)$`)

// buildPlanning validates the [planning] section. raw is nil when the section
// is absent, which switches the planner off.
func buildPlanning(raw *rawPlanning) (Planning, error) {
	if raw == nil {
		return Planning{}, nil
	}
	brouterURL := strings.TrimSpace(raw.BRouterURL)
	if brouterURL == "" {
		return Planning{}, errors.New("planning.brouter_url is required")
	}
	if err := validateOrigin("planning.brouter_url", brouterURL); err != nil {
		return Planning{}, err
	}
	photonURL := strings.TrimSpace(raw.PhotonURL)
	if photonURL != "" {
		if err := validateOrigin("planning.photon_url", photonURL); err != nil {
			return Planning{}, err
		}
	}
	segments, err := validateSegments(raw.Segments)
	if err != nil {
		return Planning{}, err
	}

	return Planning{
		BRouterURL: brouterURL, PhotonURL: photonURL, Segments: segments, enabled: true,
	}, nil
}

// validateOrigin accepts an absolute http or https origin with no path,
// query or fragment. http is admitted for a sidecar on an internal network,
// and is cleartext against any other host.
func validateOrigin(field, value string) error {
	invalid := fmt.Errorf("%s must be an absolute http or https origin without a path", field)
	parsed, err := url.ParseRequestURI(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return invalid
	}

	return nil
}

// validateSegments trims and validates each tile name, dropping repeats while
// keeping order.
func validateSegments(raw []string) ([]string, error) {
	segments := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if err := validateTile(trimmed); err != nil {
			return nil, err
		}
		if seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		segments = append(segments, trimmed)
	}

	return segments, nil
}

// validateTile checks one segment tile name against BRouter's naming: E/W and
// a longitude multiple of five (0-180 west, 0-175 east), N/S and a latitude
// multiple of five (0-90 south, 0-85 north), zero spelled E0/N0.
func validateTile(tile string) error {
	invalid := fmt.Errorf("planning.segments: %q is not a valid BRouter tile", tile)
	match := tilePattern.FindStringSubmatch(tile)
	if match == nil {
		return invalid
	}
	lonHemisphere, latHemisphere := match[1], match[3]
	longitude, lonErr := strconv.Atoi(match[2])
	latitude, latErr := strconv.Atoi(match[4])
	if lonErr != nil || latErr != nil || longitude%5 != 0 || latitude%5 != 0 {
		return invalid
	}
	if longitude == 0 && lonHemisphere != "E" {
		return invalid
	}
	if latitude == 0 && latHemisphere != "N" {
		return invalid
	}
	lonMax := 180
	if lonHemisphere == "E" {
		lonMax = 175
	}
	latMax := 90
	if latHemisphere == "N" {
		latMax = 85
	}
	if longitude > lonMax || latitude > latMax {
		return invalid
	}

	return nil
}

func validateListenAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "" {
		return errors.New("http.listen_address must be a loopback-proxy listener such as :8080")
	}
	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNumber == 0 {
		return errors.New("http.listen_address must contain a valid port")
	}

	return nil
}

// validateReadinessAddress accepts a readiness listener on the served listener's
// terms and additionally refuses its port. Sharing it would put readiness behind
// Tailscale Serve and the tunnel.
func validateReadinessAddress(address, listenAddress string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil || host != "" {
		return errors.New("http.readiness_address must be a loopback-proxy listener such as :8081")
	}
	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil || portNumber == 0 {
		return errors.New("http.readiness_address must contain a valid port")
	}
	if _, listenPort, listenErr := net.SplitHostPort(listenAddress); listenErr == nil && listenPort == port {
		return errors.New("http.readiness_address must not be http.listen_address")
	}

	return nil
}

func resolveSecret(input secretInput) (runtimeconfig.Secret, error) {
	directValue, directSet := os.LookupEnv(input.directEnv)
	_, fileSet := os.LookupEnv(input.fileEnv)
	if directSet {
		if err := os.Unsetenv(input.directEnv); err != nil {
			return runtimeconfig.Secret{}, fmt.Errorf("clearing %s: %w", input.name, err)
		}
	}

	switch {
	case directSet && fileSet:
		return runtimeconfig.Secret{}, fmt.Errorf("%s has both direct and file environment inputs", input.name)
	case directSet && input.filePath != "":
		return runtimeconfig.Secret{}, fmt.Errorf("%s has both direct and file inputs", input.name)
	case directSet:
		return secretFromText(input.name, directValue)
	case input.filePath == "":
		return runtimeconfig.Secret{}, fmt.Errorf("%s is not configured", input.name)
	default:
		return secretFromFile(input.name, input.filePath)
	}
}

// resolveOptionalSecret is resolveSecret for a secret whose absence is valid.
// An input that is present but empty is still refused.
func resolveOptionalSecret(input secretInput, filePresent bool) (runtimeconfig.Secret, error) {
	if _, directSet := os.LookupEnv(input.directEnv); !directSet && !filePresent {
		return runtimeconfig.Secret{}, nil
	}

	return resolveSecret(input)
}

func secretFromFile(name, path string) (runtimeconfig.Secret, error) {
	if !filepath.IsAbs(path) {
		return runtimeconfig.Secret{}, fmt.Errorf("%s file must be an absolute path", name)
	}
	info, err := os.Stat(path)
	if err != nil {
		return runtimeconfig.Secret{}, fmt.Errorf("%s file is unavailable", name)
	}
	if !info.Mode().IsRegular() {
		return runtimeconfig.Secret{}, fmt.Errorf("%s file is not regular", name)
	}

	//nolint:gosec // The path is validated as an absolute, regular operator-managed secret file.
	contents, err := os.ReadFile(path)
	if err != nil {
		return runtimeconfig.Secret{}, fmt.Errorf("%s file is unreadable", name)
	}

	return secretFromText(name, trimTerminalLineBreak(string(contents)))
}

func secretFromText(name, value string) (runtimeconfig.Secret, error) {
	if value == "" {
		return runtimeconfig.Secret{}, fmt.Errorf("%s is empty", name)
	}

	return runtimeconfig.NewSecret([]byte(value)), nil
}

func trimTerminalLineBreak(value string) string {
	if trimmed, found := strings.CutSuffix(value, "\r\n"); found {
		return trimmed
	}

	trimmed, _ := strings.CutSuffix(value, "\n")
	return trimmed
}

func configurationDefaults() map[string]any {
	return map[string]any{
		"http": map[string]any{
			"readiness_address": defaultReadinessAddress,
		},
		"log": map[string]any{
			"level": "info",
		},
	}
}

func secretLiteralPaths() [][]string {
	return [][]string{
		{"state", "encryption_key"},
		{"auth", "auth0", "client_secret"},
		{"analysis", "claude_token"},
	}
}

func clearDirectSecretEnvironments() error {
	for _, name := range directSecretEnvironmentNames() {
		if err := os.Unsetenv(name); err != nil {
			return fmt.Errorf("clearing direct secret environment: %w", err)
		}
	}

	return nil
}

func directSecretEnvironmentNames() []string {
	return []string{
		envPrefix + "STATE__ENCRYPTION_KEY",
		envPrefix + "AUTH__AUTH0__CLIENT_SECRET",
		envPrefix + "ANALYSIS__CLAUDE_TOKEN",
	}
}

func decodeKey(secret runtimeconfig.Secret) ([32]byte, error) {
	var key [32]byte
	encoded := string(secret.Bytes())
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(encoded)
		if err != nil {
			return key, errors.New("state encryption key is not valid base64url")
		}
	}
	if len(decoded) != len(key) {
		return key, errors.New("state encryption key must decode to exactly 32 bytes")
	}
	copy(key[:], decoded)

	return key, nil
}
