package manifest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	// SchemaVersion identifies the supported PocketDeploy full-stack manifest schema.
	SchemaVersion = "pocketdeploy-app/v1"
	// FormatVersion identifies the integer manifest format version.
	FormatVersion = 1
	// Filename is the canonical manifest filename within a project directory.
	Filename = "pocketdeploy.json"
	// MaxManifestBytes caps the size of a manifest file to prevent excessive reads.
	MaxManifestBytes = 256 << 10
)

const (
	maxNameRunes         = 120
	maxHealthTimeoutSec  = 300
	runtimeProbeTimeout  = 3 * time.Second
	maxHintFileBytes     = 64 << 10
	defaultHealthPath    = "/api/health"
	defaultHealthTimeout = 20
	defaultRestartPolicy = "never"
	minUnprivilegedPort  = 1024
	maxTCPPort           = 65535
)

var (
	envKeyPattern       = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	pythonReqPattern    = regexp.MustCompile(`(?i)(?:^|[\s;])(psycopg2?|asyncpg|pg8000)(?:$|[\s\[<>=!~;,])`)
	secretPrefixes      = []string{"AIza", "sk-", "GOCSPX-", "-----BEGIN", "ghp_", "github_pat_", "xoxb-"}
	minVersionPattern   = regexp.MustCompile(`^(?:v|V)?(\d+(?:\.\d+){0,3})$`)
	probeVersionPattern = regexp.MustCompile(`(?i)(?:^|[^0-9a-z])(?:v|go)?(\d+(?:\.\d+)+)`)
	probeMajorPattern   = regexp.MustCompile(`(?i)(?:^|[^0-9a-z])(?:v|go)?(\d+)`)
)

var (
	validRuntimes        = map[string]bool{"node": true, "python": true, "go": true, "binary": true}
	validRestartPolicies = map[string]bool{"never": true, "on-failure": true}
	validDatabaseTypes   = map[string]bool{"none": true, "sqlite": true, "firestore": true, "rtdb": true, "cloudsql": true}
	validAuthProviders   = map[string]bool{"none": true, "google-oauth": true, "firebase-auth": true}
	validServiceKinds    = map[string]bool{"payments": true, "email": true, "ai": true, "storage": true, "realtime": true, "other": true}
	validDeployTargets   = map[string]bool{"none": true, "firebase-hosting": true, "cloud-run": true}
)

// FrontendConfig describes the static web frontend served by PocketDeploy.
type FrontendConfig struct {
	Dir string `json:"dir"`
	SPA bool   `json:"spa,omitempty"`
}

// BackendConfig declares how PocketDeploy runs and probes a local backend process.
type BackendConfig struct {
	Runtime          string   `json:"runtime"`
	MinVersion       string   `json:"minVersion,omitempty"`
	Command          []string `json:"command"`
	Args             []string `json:"args,omitempty"`
	Cwd              string   `json:"cwd,omitempty"`
	EnvKeys          []string `json:"envKeys,omitempty"`
	APIPrefixes      []string `json:"apiPrefixes,omitempty"`
	HealthPath       string   `json:"healthPath,omitempty"`
	HealthTimeoutSec int      `json:"healthTimeoutSec,omitempty"`
	RestartPolicy    string   `json:"restartPolicy,omitempty"`
}

// DatabaseConfig declares the single database product used by the project.
type DatabaseConfig struct {
	Type          string `json:"type"`
	Path          string `json:"path,omitempty"`
	MigrationsDir string `json:"migrationsDir,omitempty"`
	Emulator      bool   `json:"emulator,omitempty"`
}

// AuthConfig declares optional Google authentication configuration keys and origins.
type AuthConfig struct {
	Provider        string   `json:"provider"`
	ClientIDEnv     string   `json:"clientIdEnv,omitempty"`
	ClientSecretEnv string   `json:"clientSecretEnv,omitempty"`
	CallbackPath    string   `json:"callbackPath,omitempty"`
	AllowedOrigins  []string `json:"allowedOrigins,omitempty"`
}

// ServiceConfig declares an external service dependency and its env var names.
type ServiceConfig struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	EnvKeys  []string `json:"envKeys,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// DeployConfig declares an optional Google-hosted deployment target.
type DeployConfig struct {
	Target       string `json:"target"`
	ProjectIDEnv string `json:"projectIdEnv,omitempty"`
	Region       string `json:"region,omitempty"`
	ServiceName  string `json:"serviceName,omitempty"`
}

// PortsConfig declares preferred local port settings for Scan & Run.
type PortsConfig struct {
	PreferredBackendPort int `json:"preferredBackendPort,omitempty"`
}

// Manifest is the versioned opt-in descriptor for a PocketDeploy full-stack project.
type Manifest struct {
	Schema      string          `json:"schema"`
	Version     int             `json:"version"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Frontend    FrontendConfig  `json:"frontend"`
	Backend     *BackendConfig  `json:"backend,omitempty"`
	Database    *DatabaseConfig `json:"database,omitempty"`
	Auth        *AuthConfig     `json:"auth,omitempty"`
	Services    []ServiceConfig `json:"services,omitempty"`
	Deploy      *DeployConfig   `json:"deploy,omitempty"`
	Ports       *PortsConfig    `json:"ports,omitempty"`
}

// MigrationFile describes a discovered SQL migration file and its SHA-256 checksum.
type MigrationFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// ValidationIssue records a single manifest validation error or warning.
type ValidationIssue struct {
	Severity    string `json:"severity"`
	Field       string `json:"field"`
	Message     string `json:"message"`
	Remediation string `json:"remediation,omitempty"`
}

// RuntimeStatus reports whether the declared backend runtime executable is available.
type RuntimeStatus struct {
	Runtime      string `json:"runtime"`
	Executable   string `json:"executable,omitempty"`
	Available    bool   `json:"available"`
	Version      string `json:"version,omitempty"`
	ResolvedPath string `json:"resolvedPath,omitempty"`
}

// ValidationReport summarizes structural, safety, runtime, and profile checks.
type ValidationReport struct {
	Schema          string               `json:"schema"`
	Valid           bool                 `json:"valid"`
	AuthConfigured  bool                 `json:"authConfigured"`
	ProjectDir      string               `json:"projectDir,omitempty"`
	Name            string               `json:"name"`
	HasBackend      bool                 `json:"hasBackend"`
	DatabaseType    string               `json:"databaseType"`
	AuthProvider    string               `json:"authProvider"`
	DeployTarget    string               `json:"deployTarget"`
	Runtime         RuntimeStatus        `json:"runtime"`
	Migrations      []MigrationFile      `json:"migrations"`
	Issues          []ValidationIssue    `json:"issues"`
	RequiredEnvKeys []string             `json:"requiredEnvKeys"`
	BackendEnvKeys  []string             `json:"backendEnvKeys"`
	FallbackNotes   []string             `json:"fallbackNotes"`
	GoogleProfile   *GoogleProfileReport `json:"googleProfile,omitempty"`
}

// Parse strictly decodes a JSON manifest and applies defaults without validating files on disk.
func Parse(data []byte) (*Manifest, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("manifest: input is empty")
	}
	if len(data) > MaxManifestBytes {
		return nil, fmt.Errorf("manifest: size %d exceeds maximum %d bytes", len(data), MaxManifestBytes)
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, errors.New("manifest: JSON value must be an object, not null")
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var m *Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest: parse JSON: %w", err)
	}
	if m == nil {
		return nil, errors.New("manifest: JSON value must be an object, not null")
	}

	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("manifest: unexpected trailing data after JSON object")
	}

	applyDefaults(m)
	return m, nil
}

func applyDefaults(m *Manifest) {
	if m.Backend != nil {
		if len(m.Backend.APIPrefixes) == 0 {
			m.Backend.APIPrefixes = []string{"/api"}
		}
		if m.Backend.HealthPath == "" {
			m.Backend.HealthPath = defaultHealthPath
		}
		if m.Backend.HealthTimeoutSec == 0 {
			m.Backend.HealthTimeoutSec = defaultHealthTimeout
		}
		if m.Backend.RestartPolicy == "" {
			m.Backend.RestartPolicy = defaultRestartPolicy
		}
	}
	if m.Database == nil {
		m.Database = &DatabaseConfig{Type: "none"}
	} else if m.Database.Type == "" {
		m.Database.Type = "none"
	}
	if m.Auth == nil {
		m.Auth = &AuthConfig{Provider: "none"}
	} else if m.Auth.Provider == "" {
		m.Auth.Provider = "none"
	}
	if m.Deploy == nil {
		m.Deploy = &DeployConfig{Target: "none"}
	} else if m.Deploy.Target == "" {
		m.Deploy.Target = "none"
	}
}

// Load reads and parses pocketdeploy.json from either a project directory or a direct file path.
// It returns the parsed manifest and the absolute project root directory.
func Load(target string) (*Manifest, string, error) {
	if strings.TrimSpace(target) == "" {
		return nil, "", errors.New("manifest: path must not be empty")
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return nil, "", fmt.Errorf("manifest: resolve path: %w", err)
	}
	info, err := os.Stat(absTarget)
	if err != nil {
		return nil, "", fmt.Errorf("manifest: stat target: %w", err)
	}

	var projectDir, manifestPath string
	if info.IsDir() {
		projectDir = absTarget
		manifestPath = filepath.Join(absTarget, Filename)
	} else {
		if !info.Mode().IsRegular() {
			return nil, "", fmt.Errorf("manifest: %q is not a regular file", absTarget)
		}
		projectDir = filepath.Dir(absTarget)
		manifestPath = absTarget
	}

	f, err := os.Open(manifestPath)
	if err != nil {
		return nil, "", fmt.Errorf("manifest: open %s: %w", Filename, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, MaxManifestBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("manifest: read %s: %w", Filename, err)
	}
	m, err := Parse(data)
	if err != nil {
		return nil, "", err
	}
	return m, projectDir, nil
}

// ResolveCommand returns an explicit argv slice for executing backend without a shell.
// It rejects empty commands, control characters, NUL bytes, and known shell wrappers.
func ResolveCommand(backend *BackendConfig) ([]string, error) {
	if backend == nil {
		return nil, errors.New("backend config is nil")
	}
	if len(backend.Command) == 0 {
		return nil, errors.New("backend.command must not be empty")
	}

	argv := make([]string, 0, len(backend.Command)+len(backend.Args))
	for i, part := range backend.Command {
		if strings.TrimSpace(part) == "" {
			return nil, fmt.Errorf("backend.command[%d] must not be empty", i)
		}
		if hasControlChar(part) {
			return nil, fmt.Errorf("backend.command[%d] contains invalid control character", i)
		}
		argv = append(argv, part)
	}
	for i, arg := range backend.Args {
		if hasControlChar(arg) {
			return nil, fmt.Errorf("backend.args[%d] contains invalid control character", i)
		}
		argv = append(argv, arg)
	}

	if reason := detectShellWrapper(argv); reason != "" {
		return nil, errors.New(reason)
	}
	return argv, nil
}

func detectShellWrapper(argv []string) string {
	base := commandBaseName(argv[0])
	switch base {
	case "sh", "bash", "dash", "zsh", "ash", "ksh", "fish":
		for _, arg := range argv[1:] {
			if arg == "--" {
				break
			}
			if arg == "--command" {
				return fmt.Sprintf("shell wrapper %q %s is not permitted; specify the executable and arguments directly", base, arg)
			}
			if strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--") && strings.ContainsRune(arg[1:], 'c') {
				return fmt.Sprintf("shell wrapper %q %s is not permitted; specify the executable and arguments directly", base, arg)
			}
		}
	case "cmd":
		for _, arg := range argv[1:] {
			lower := strings.ToLower(arg)
			if strings.HasPrefix(lower, "/c") || strings.HasPrefix(lower, "/k") || strings.HasPrefix(lower, "/r") || lower == "-c" {
				return fmt.Sprintf("shell wrapper %q %s is not permitted; specify the executable and arguments directly", base, arg)
			}
		}
	case "powershell", "pwsh":
		for _, arg := range argv[1:] {
			lower := strings.ToLower(arg)
			if isPowerShellCommandFlag(lower) {
				return fmt.Sprintf("shell wrapper %q %s is not permitted; specify the executable and arguments directly", base, arg)
			}
		}
	}
	return ""
}

func isPowerShellCommandFlag(lowerArg string) bool {
	if strings.HasPrefix(lowerArg, "/") {
		lowerArg = "-" + lowerArg[1:]
	}
	if !strings.HasPrefix(lowerArg, "-") {
		return false
	}
	flag := strings.TrimLeft(lowerArg, "-")
	if flag == "" {
		return false
	}
	if idx := strings.IndexAny(flag, ":="); idx >= 0 {
		flag = flag[:idx]
	}
	return flag == "c" ||
		strings.HasPrefix("command", flag) && len(flag) >= 2 ||
		strings.HasPrefix("encodedcommand", flag) && len(flag) >= 3
}

func commandBaseName(cmd string) string {
	idx := strings.LastIndexAny(cmd, `/\`)
	base := cmd
	if idx >= 0 {
		base = cmd[idx+1:]
	}
	base = strings.ToLower(base)
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		if strings.HasSuffix(base, ext) {
			return strings.TrimSuffix(base, ext)
		}
	}
	return base
}

// Validate checks schema, safety invariants, paths, migrations, runtimes, fallback notes,
// and Google-backed profile configuration when applicable.
func Validate(m *Manifest, projectDir string) ValidationReport {
	report := ValidationReport{
		AuthConfigured:  true,
		ProjectDir:      projectDir,
		DatabaseType:    "none",
		AuthProvider:    "none",
		DeployTarget:    "none",
		Migrations:      []MigrationFile{},
		Issues:          []ValidationIssue{},
		RequiredEnvKeys: []string{},
		BackendEnvKeys:  []string{},
		FallbackNotes:   []string{},
	}

	addIssue := func(severity, field, message, remediation string) {
		report.Issues = append(report.Issues, ValidationIssue{
			Severity:    severity,
			Field:       field,
			Message:     message,
			Remediation: remediation,
		})
	}

	if m == nil {
		addIssue("error", "manifest", "Manifest is nil.", "Provide a valid pocketdeploy.json manifest.")
		return report
	}

	report.Schema = m.Schema
	report.Name = m.Name
	report.HasBackend = m.Backend != nil

	envSet := map[string]bool{}
	backendEnvSet := map[string]bool{}
	addEnvKey := func(field, key string, required bool) bool {
		if err := validateEnvKey(key); err != nil {
			addIssue("error", field, err.Error(), "Use uppercase environment variable identifiers (e.g. API_KEY) and never store secret values in pocketdeploy.json.")
			return false
		}
		if required {
			envSet[key] = true
		}
		return true
	}

	if m.Schema != SchemaVersion {
		addIssue("error", "schema", fmt.Sprintf("Unsupported schema %q (expected %q).", m.Schema, SchemaVersion), fmt.Sprintf("Set \"schema\" to %q.", SchemaVersion))
	}
	if m.Version != FormatVersion {
		addIssue("error", "version", fmt.Sprintf("Unsupported version %d (expected %d).", m.Version, FormatVersion), fmt.Sprintf("Set \"version\" to %d.", FormatVersion))
	}
	if strings.TrimSpace(m.Name) == "" {
		addIssue("error", "name", "Project name is required.", "Set a non-empty \"name\" in pocketdeploy.json.")
	} else if hasControlChar(m.Name) {
		addIssue("error", "name", "Project name contains invalid control characters.", "Remove control characters from \"name\".")
	} else if len([]rune(m.Name)) > maxNameRunes {
		addIssue("warning", "name", fmt.Sprintf("Project name exceeds %d characters.", maxNameRunes), "Shorten \"name\" for cleaner display and exports.")
	}

	// Prepare normalized root path when projectDir is provided.
	var absRoot, realRoot string
	if projectDir != "" {
		if abs, err := filepath.Abs(projectDir); err != nil {
			addIssue("error", "projectDir", fmt.Sprintf("Failed to resolve project directory: %v", err), "Provide a valid directory path.")
		} else {
			absRoot = abs
			report.ProjectDir = abs
			if resolved, err := filepath.EvalSymlinks(abs); err == nil {
				realRoot = resolved
			} else {
				realRoot = abs
			}
		}
	}

	// Frontend validation.
	if strings.TrimSpace(m.Frontend.Dir) == "" {
		addIssue("error", "frontend.dir", "frontend.dir is required.", "Point frontend.dir to the built static output directory (for example \"dist\" or \"public\").")
	} else {
		frontendAbs, err := resolveSafeRelPath(absRoot, realRoot, m.Frontend.Dir)
		if err != nil {
			addIssue("error", "frontend.dir", err.Error(), "Use a relative directory inside the project root without \"..\" or escaping symlinks.")
		} else if absRoot != "" {
			info, statErr := os.Stat(frontendAbs)
			if statErr != nil || !info.IsDir() {
				addIssue("error", "frontend.dir", fmt.Sprintf("Frontend directory %q does not exist or is not a directory.", m.Frontend.Dir), "Build the frontend first or update frontend.dir.")
			} else {
				indexAbs, idxErr := resolveSafeRelPath(absRoot, realRoot, filepath.ToSlash(filepath.Join(filepath.FromSlash(strings.ReplaceAll(m.Frontend.Dir, "\\", "/")), "index.html")))
				if idxErr != nil {
					addIssue("error", "frontend.dir", fmt.Sprintf("index.html escapes project root: %v", idxErr), "Replace symlinks so index.html resides inside the project directory.")
				} else if idxInfo, err := os.Stat(indexAbs); err != nil || idxInfo.IsDir() {
					addIssue("error", "frontend.dir", fmt.Sprintf("Missing %s/index.html.", m.Frontend.Dir), "Ensure the frontend build produces index.html inside frontend.dir.")
				}
			}
		}
	}

	// Backend validation.
	var backendCwdAbs string
	if m.Backend != nil {
		if !validRuntimes[m.Backend.Runtime] {
			addIssue("error", "backend.runtime", fmt.Sprintf("Unsupported runtime %q.", m.Backend.Runtime), "Use one of: \"node\", \"python\", \"go\", or \"binary\".")
		}
		argv, cmdErr := ResolveCommand(m.Backend)
		if cmdErr != nil {
			addIssue("error", "backend.command", cmdErr.Error(), "Declare an explicit executable and argument array without shell wrappers.")
		}
		if m.Backend.Cwd != "" {
			cwdAbs, err := resolveSafeRelPath(absRoot, realRoot, m.Backend.Cwd)
			if err != nil {
				addIssue("error", "backend.cwd", err.Error(), "Use a relative directory inside the project root.")
			} else {
				backendCwdAbs = cwdAbs
				if absRoot != "" {
					if info, err := os.Stat(cwdAbs); err != nil || !info.IsDir() {
						addIssue("error", "backend.cwd", fmt.Sprintf("Backend working directory %q does not exist or is not a directory.", m.Backend.Cwd), "Create the directory or fix backend.cwd.")
					}
				}
			}
		} else {
			backendCwdAbs = absRoot
		}

		for i, key := range m.Backend.EnvKeys {
			if addEnvKey(fmt.Sprintf("backend.envKeys[%d]", i), key, true) {
				backendEnvSet[key] = true
			}
		}

		var (
			minVerTuple []int
			minVerRaw   string
		)
		if trimmedMin := strings.TrimSpace(m.Backend.MinVersion); trimmedMin != "" {
			parsed, err := parseMinVersion(trimmedMin)
			if err != nil {
				addIssue("error", "backend.minVersion", err.Error(), "Specify a numeric minimum version such as \"3.10\", \"20.0\", or \"1.26\".")
			} else {
				minVerTuple = parsed
				minVerRaw = trimmedMin
			}
		}

		for i, prefix := range m.Backend.APIPrefixes {
			if err := validateURLPathPrefix(prefix); err != nil {
				addIssue("error", fmt.Sprintf("backend.apiPrefixes[%d]", i), err.Error(), "Use a path prefix starting with \"/\" with no \"..\", query string, or fragment (for example \"/api\").")
			}
		}
		if m.Backend.HealthPath != "" {
			if err := validateURLPathPrefix(m.Backend.HealthPath); err != nil {
				addIssue("error", "backend.healthPath", err.Error(), "Use a health path starting with \"/\" with no \"..\", query string, or fragment (for example \"/api/health\").")
			}
		}
		if m.Backend.HealthTimeoutSec < 0 || m.Backend.HealthTimeoutSec > maxHealthTimeoutSec {
			addIssue("error", "backend.healthTimeoutSec", fmt.Sprintf("healthTimeoutSec %d is out of range (0..%d).", m.Backend.HealthTimeoutSec, maxHealthTimeoutSec), fmt.Sprintf("Use a value between 1 and %d seconds.", maxHealthTimeoutSec))
		}
		if m.Backend.RestartPolicy != "" && !validRestartPolicies[m.Backend.RestartPolicy] {
			addIssue("error", "backend.restartPolicy", fmt.Sprintf("Unsupported restartPolicy %q.", m.Backend.RestartPolicy), "Use \"never\" or \"on-failure\".")
		}

		if cmdErr == nil && validRuntimes[m.Backend.Runtime] {
			rt := checkRuntime(m.Backend.Runtime, argv, absRoot, realRoot, backendCwdAbs)
			report.Runtime = rt
			if !rt.Available {
				remediation := "Install the runtime or ensure it is available on PATH before launching Scan & Run."
				msg := fmt.Sprintf("Runtime %q (%s) was not found or failed its version check.", m.Backend.Runtime, rt.Executable)
				if minVerRaw != "" {
					msg = fmt.Sprintf("Runtime %q (%s) was not found or failed its version check (requires version %s or newer).", m.Backend.Runtime, rt.Executable, minVerRaw)
					remediation = fmt.Sprintf("Install %s %s or newer and ensure it is available on PATH before launching Scan & Run.", m.Backend.Runtime, minVerRaw)
				}
				addIssue("warning", "backend.runtime", msg, remediation)
			} else if len(minVerTuple) > 0 {
				if m.Backend.Runtime == "binary" {
					addIssue("warning", "backend.minVersion", fmt.Sprintf("Cannot verify backend.minVersion %q automatically for \"binary\" runtime without executing the binary.", minVerRaw), "Ensure the compiled binary matches the declared minimum version or omit backend.minVersion for \"binary\" runtime.")
				} else if foundVer, ok := parseProbeVersion(rt.Version); !ok {
					addIssue("warning", "backend.runtime", fmt.Sprintf("Could not parse %s version from %q to verify minimum %s.", m.Backend.Runtime, rt.Version, minVerRaw), fmt.Sprintf("Ensure %s %s or newer is installed on PATH.", m.Backend.Runtime, minVerRaw))
				} else if compareVersionTuples(foundVer, minVerTuple) < 0 {
					addIssue("error", "backend.runtime", fmt.Sprintf("Installed %s version %s (%q) is older than required minimum %s.", m.Backend.Runtime, formatVersionTuple(foundVer), rt.Version, minVerRaw), fmt.Sprintf("Upgrade %s to version %s or newer and ensure the upgraded executable is first on PATH (or update backend.command).", m.Backend.Runtime, minVerRaw))
				}
			}
		} else {
			report.Runtime = RuntimeStatus{Runtime: m.Backend.Runtime}
		}
	}

	// Database validation.
	if m.Database != nil && m.Database.Type != "" {
		report.DatabaseType = m.Database.Type
	}
	if !validDatabaseTypes[report.DatabaseType] {
		addIssue("error", "database.type", fmt.Sprintf("Unsupported database type %q.", report.DatabaseType), "Use one of: \"none\", \"sqlite\", \"firestore\", \"rtdb\", or \"cloudsql\".")
	} else {
		switch report.DatabaseType {
		case "sqlite":
			if strings.TrimSpace(m.Database.Path) == "" {
				addIssue("error", "database.path", "database.path is required when database.type is \"sqlite\".", "Set database.path to a relative file path inside the project (for example \"data/app.db\").")
			} else if _, err := resolveSafeRelPath(absRoot, realRoot, m.Database.Path); err != nil {
				addIssue("error", "database.path", err.Error(), "Use a relative file path inside the project root.")
			}
			if m.Database.MigrationsDir != "" {
				migAbs, err := resolveSafeRelPath(absRoot, realRoot, m.Database.MigrationsDir)
				if err != nil {
					addIssue("error", "database.migrationsDir", err.Error(), "Use a relative directory inside the project root.")
				} else if absRoot != "" {
					migs, scanErr := scanMigrations(absRoot, realRoot, m.Database.MigrationsDir, migAbs)
					if errors.Is(scanErr, os.ErrNotExist) {
						addIssue("warning", "database.migrationsDir", fmt.Sprintf("Migrations directory %q does not exist.", m.Database.MigrationsDir), "Create the migrations directory or remove database.migrationsDir.")
					} else if scanErr != nil {
						addIssue("error", "database.migrationsDir", scanErr.Error(), "Ensure migrationsDir contains only readable .sql files inside the project root.")
					} else {
						report.Migrations = migs
					}
				}
			}
		case "firestore", "rtdb", "cloudsql":
			if m.Database.Path != "" {
				addIssue("warning", "database.path", fmt.Sprintf("database.path is ignored for %q databases.", report.DatabaseType), "Remove database.path unless using \"sqlite\".")
			}
			if m.Database.MigrationsDir != "" {
				migAbs, err := resolveSafeRelPath(absRoot, realRoot, m.Database.MigrationsDir)
				if err != nil {
					addIssue("error", "database.migrationsDir", err.Error(), "Use a relative directory inside the project root.")
				} else if absRoot != "" && report.DatabaseType == "cloudsql" {
					migs, scanErr := scanMigrations(absRoot, realRoot, m.Database.MigrationsDir, migAbs)
					if errors.Is(scanErr, os.ErrNotExist) {
						addIssue("warning", "database.migrationsDir", fmt.Sprintf("Migrations directory %q does not exist.", m.Database.MigrationsDir), "Create the migrations directory or update database.migrationsDir.")
					} else if scanErr != nil {
						addIssue("error", "database.migrationsDir", scanErr.Error(), "Ensure migrationsDir contains only readable .sql files inside the project root.")
					} else {
						report.Migrations = migs
					}
				}
			}
		}
	}

	// Auth validation.
	if m.Auth != nil && m.Auth.Provider != "" {
		report.AuthProvider = m.Auth.Provider
	}
	if !validAuthProviders[report.AuthProvider] {
		addIssue("error", "auth.provider", fmt.Sprintf("Unsupported auth provider %q.", report.AuthProvider), "Use one of: \"none\", \"google-oauth\", or \"firebase-auth\".")
	} else if m.Auth != nil && report.AuthProvider != "none" {
		if m.Auth.ClientIDEnv != "" {
			addEnvKey("auth.clientIdEnv", m.Auth.ClientIDEnv, true)
		}
		if m.Auth.ClientSecretEnv != "" {
			addEnvKey("auth.clientSecretEnv", m.Auth.ClientSecretEnv, report.AuthProvider == "google-oauth")
		}
		if m.Auth.CallbackPath != "" {
			if err := validateURLPathPrefix(m.Auth.CallbackPath); err != nil {
				addIssue("error", "auth.callbackPath", err.Error(), "Use a callback path starting with \"/\" (for example \"/auth/google/callback\").")
			}
		}
		for i, origin := range m.Auth.AllowedOrigins {
			if err := validateOrigin(origin); err != nil {
				addIssue("error", fmt.Sprintf("auth.allowedOrigins[%d]", i), err.Error(), "Provide an origin with http:// or https:// scheme and host only (for example \"http://127.0.0.1:8080\").")
			}
		}
	}

	// External services validation.
	for i, svc := range m.Services {
		prefix := fmt.Sprintf("services[%d]", i)
		if strings.TrimSpace(svc.Name) == "" {
			addIssue("error", prefix+".name", "Service name is required.", "Provide a descriptive service name.")
		}
		if !validServiceKinds[svc.Kind] {
			addIssue("error", prefix+".kind", fmt.Sprintf("Unsupported service kind %q.", svc.Kind), "Use one of: \"payments\", \"email\", \"ai\", \"storage\", \"realtime\", or \"other\".")
		}
		for j, key := range svc.EnvKeys {
			addEnvKey(fmt.Sprintf("%s.envKeys[%d]", prefix, j), key, svc.Required)
		}
	}

	// Deploy validation.
	if m.Deploy != nil && m.Deploy.Target != "" {
		report.DeployTarget = m.Deploy.Target
	}
	if !validDeployTargets[report.DeployTarget] {
		addIssue("error", "deploy.target", fmt.Sprintf("Unsupported deploy target %q.", report.DeployTarget), "Use one of: \"none\", \"firebase-hosting\", or \"cloud-run\".")
	} else if m.Deploy != nil && report.DeployTarget != "none" {
		if m.Deploy.ProjectIDEnv != "" {
			addEnvKey("deploy.projectIdEnv", m.Deploy.ProjectIDEnv, true)
		}
	}

	// Ports validation.
	if m.Ports != nil {
		p := m.Ports.PreferredBackendPort
		switch {
		case p < 0 || p > maxTCPPort:
			addIssue("error", "ports.preferredBackendPort", fmt.Sprintf("Port %d is out of range (0 or %d..%d).", p, minUnprivilegedPort, maxTCPPort), fmt.Sprintf("Use 0 for automatic selection or a port between %d and %d.", minUnprivilegedPort, maxTCPPort))
		case p > 0 && p < minUnprivilegedPort:
			addIssue("error", "ports.preferredBackendPort", fmt.Sprintf("Privileged port %d (< %d) is not supported by PocketDeploy Scan & Run.", p, minUnprivilegedPort), fmt.Sprintf("Use 0 for automatic assignment or an unprivileged port in %d..%d.", minUnprivilegedPort, maxTCPPort))
		}
	}

	// Project-level fallback notes and hygiene checks.
	if absRoot != "" {
		notes, envFound := collectFallbackNotes(absRoot)
		report.FallbackNotes = notes
		if envFound {
			addIssue("warning", "projectDir", "Detected a .env file in the project directory; never commit, share, or export .env secrets.", "Keep secret values in a local runtime secret store or prompt, and exclude .env from HTML exports, archives, and QR URLs.")
		}
	}

	// Sort and store required and backend env keys.
	if len(envSet) > 0 {
		keys := make([]string, 0, len(envSet))
		for k := range envSet {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		report.RequiredEnvKeys = keys
	}
	if len(backendEnvSet) > 0 {
		bKeys := make([]string, 0, len(backendEnvSet))
		for k := range backendEnvSet {
			bKeys = append(bKeys, k)
		}
		sort.Strings(bKeys)
		report.BackendEnvKeys = bKeys
	}

	// Evaluate Google-backed profile when configured or firebase.json exists.
	if isGoogleProfileRelevant(report.DatabaseType, report.AuthProvider, report.DeployTarget, absRoot) {
		gp := ValidateGoogleProfile(m, absRoot, "", os.LookupEnv)
		report.GoogleProfile = &gp
	}
	report.AuthConfigured = report.GoogleProfile == nil || !report.GoogleProfile.Enabled || report.GoogleProfile.Configured

	report.Valid = true
	for _, issue := range report.Issues {
		if issue.Severity == "error" {
			report.Valid = false
			break
		}
	}
	return report
}

// ResolvePythonExecutable locates a working Python interpreter on PATH, probing --version
// to skip Windows App Execution Alias stubs that fail or redirect to the Microsoft Store.
func ResolvePythonExecutable() (string, bool) {
	for _, candidate := range []string{"python3", "python"} {
		resolved, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		if ver, ok := probeVersion(resolved, "--version"); ok && looksLikePythonVersion(ver) {
			return resolved, true
		}
	}
	return "", false
}

func checkRuntime(runtime string, argv []string, absRoot, realRoot, cwdAbs string) RuntimeStatus {
	status := RuntimeStatus{
		Runtime:    runtime,
		Executable: argv[0],
	}

	switch runtime {
	case "python":
		base := commandBaseName(argv[0])
		if base == "python" || base == "python3" {
			if resolved, ok := ResolvePythonExecutable(); ok {
				ver, _ := probeVersion(resolved, "--version")
				status.Available = true
				status.ResolvedPath = resolved
				status.Version = ver
				status.Executable = filepath.Base(resolved)
			}
			return status
		}
		if resolved, err := exec.LookPath(argv[0]); err == nil {
			status.ResolvedPath = resolved
			if ver, ok := probeVersion(resolved, "--version"); ok && looksLikePythonVersion(ver) {
				status.Available = true
				status.Version = ver
			}
		}
		return status

	case "node":
		exe := argv[0]
		if commandBaseName(exe) != "node" {
			exe = "node"
			status.Executable = exe
		}
		if resolved, err := exec.LookPath(exe); err == nil {
			status.ResolvedPath = resolved
			if ver, ok := probeVersion(resolved, "--version"); ok {
				status.Available = true
				status.Version = ver
			}
		}
		return status

	case "go":
		exe := argv[0]
		if commandBaseName(exe) != "go" {
			exe = "go"
			status.Executable = exe
		}
		if resolved, err := exec.LookPath(exe); err == nil {
			status.ResolvedPath = resolved
			if ver, ok := probeVersion(resolved, "version"); ok {
				status.Available = true
				status.Version = ver
			}
		}
		return status

	case "binary":
		// Never execute an arbitrary user binary during validation.
		if resolved, err := exec.LookPath(argv[0]); err == nil {
			status.Available = true
			status.ResolvedPath = resolved
			return status
		}
		if absRoot != "" && !filepath.IsAbs(argv[0]) && !strings.HasPrefix(argv[0], "/") && !strings.HasPrefix(argv[0], "\\") {
			baseDir := absRoot
			if cwdAbs != "" {
				baseDir = cwdAbs
			}
			relFromRoot, relErr := filepath.Rel(absRoot, filepath.Join(baseDir, filepath.FromSlash(strings.ReplaceAll(argv[0], "\\", "/"))))
			if relErr == nil {
				if candidate, err := resolveSafeRelPath(absRoot, realRoot, filepath.ToSlash(relFromRoot)); err == nil {
					if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
						status.Available = true
						status.ResolvedPath = candidate
					}
				}
			}
		}
		return status
	}

	return status
}

func probeVersion(execPath string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), runtimeProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, execPath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", false
	}
	line := firstLine(string(out))
	if line == "" {
		return "", false
	}
	return line, true
}

func looksLikePythonVersion(out string) bool {
	lower := strings.ToLower(out)
	if strings.Contains(lower, "microsoft store") {
		return false
	}
	return strings.HasPrefix(lower, "python ") && strings.ContainsAny(out, "0123456789")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func parseMinVersion(raw string) ([]int, error) {
	m := minVersionPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) != 2 {
		return nil, fmt.Errorf("invalid backend.minVersion %q (expected numeric version such as \"3.10\", \"20.0\", or \"1.26\")", raw)
	}
	tuple, ok := parseVersionDigits(m[1])
	if !ok {
		return nil, fmt.Errorf("invalid backend.minVersion %q", raw)
	}
	return tuple, nil
}

func parseProbeVersion(raw string) ([]int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	if m := probeVersionPattern.FindStringSubmatch(trimmed); len(m) == 2 {
		return parseVersionDigits(m[1])
	}
	if m := probeMajorPattern.FindStringSubmatch(trimmed); len(m) == 2 {
		return parseVersionDigits(m[1])
	}
	return nil, false
}

func parseVersionDigits(dotted string) ([]int, bool) {
	parts := strings.Split(dotted, ".")
	if len(parts) == 0 {
		return nil, false
	}
	out := make([]int, len(parts))
	for i, part := range parts {
		if part == "" {
			return nil, false
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < 0 {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

func compareVersionTuples(a, b []int) int {
	n := len(a)
	if len(b) > n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(a) {
			va = a[i]
		}
		if i < len(b) {
			vb = b[i]
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

func formatVersionTuple(v []int) string {
	parts := make([]string, len(v))
	for i, n := range v {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ".")
}

func checkRuntimeMinVersion(probeOutput, minVersion string) (found []int, satisfied bool, err error) {
	minTuple, err := parseMinVersion(minVersion)
	if err != nil {
		return nil, false, err
	}
	foundTuple, ok := parseProbeVersion(probeOutput)
	if !ok {
		return nil, false, fmt.Errorf("could not parse runtime version from %q", probeOutput)
	}
	return foundTuple, compareVersionTuples(foundTuple, minTuple) >= 0, nil
}

func validateEnvKey(key string) error {
	if key == "" {
		return errors.New("environment variable name must not be empty")
	}
	if looksLikeSecretValue(key) {
		return errors.New("entry appears to contain a secret value or assignment rather than an environment variable name")
	}
	if !envKeyPattern.MatchString(key) {
		return fmt.Errorf("invalid environment variable name %q (must match ^[A-Z_][A-Z0-9_]*$)", key)
	}
	return nil
}

func looksLikeSecretValue(s string) bool {
	if strings.Contains(s, "=") {
		return true
	}
	for _, prefix := range secretPrefixes {
		if strings.Contains(s, prefix) {
			return true
		}
	}
	return false
}

func validateURLPathPrefix(p string) error {
	if p == "" {
		return errors.New("path must not be empty")
	}
	if hasControlChar(p) || strings.ContainsAny(p, " \t\\") {
		return fmt.Errorf("path %q contains invalid whitespace, backslash, or control characters", p)
	}
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("path %q must start with \"/\"", p)
	}
	if strings.ContainsAny(p, "?#") {
		return fmt.Errorf("path %q must not contain query strings or fragments", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return fmt.Errorf("path %q must not contain \"..\" segments", p)
		}
	}
	return nil
}

func validateOrigin(origin string) error {
	if strings.TrimSpace(origin) == "" || hasControlChar(origin) {
		return fmt.Errorf("invalid origin %q", origin)
	}
	u, err := url.Parse(origin)
	if err != nil {
		return fmt.Errorf("invalid origin %q: %w", origin, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("origin %q must use http or https scheme with an explicit host", origin)
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("origin %q must not include credentials, path, query, or fragment", origin)
	}
	return nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func resolveSafeRelPath(absRoot, realRoot, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", errors.New("relative path must not be empty")
	}
	if hasControlChar(rel) {
		return "", errors.New("path contains invalid control character")
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") || hasWindowsDrivePrefix(rel) {
		return "", fmt.Errorf("path %q must be relative to the project root", rel)
	}

	normalized := strings.ReplaceAll(rel, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path %q must not traverse outside the project root", rel)
		}
	}

	cleaned := filepath.Clean(filepath.FromSlash(normalized))
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q must not traverse outside the project root", rel)
	}

	if absRoot == "" {
		return cleaned, nil
	}

	candidate := filepath.Join(absRoot, cleaned)
	if !isWithinRoot(absRoot, candidate) {
		return "", fmt.Errorf("path %q escapes the project root", rel)
	}

	if err := checkSymlinkEscape(absRoot, realRoot, candidate, rel); err != nil {
		return "", err
	}
	return candidate, nil
}

func checkSymlinkEscape(absRoot, realRoot, candidate, displayRel string) error {
	relToRoot, err := filepath.Rel(absRoot, candidate)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q escapes the project root", displayRel)
	}

	cur := absRoot
	if relToRoot != "." {
		for _, seg := range strings.Split(relToRoot, string(filepath.Separator)) {
			if seg == "" || seg == "." {
				continue
			}
			cur = filepath.Join(cur, seg)
			linfo, lerr := os.Lstat(cur)
			if lerr != nil {
				if errors.Is(lerr, os.ErrNotExist) {
					return nil
				}
				return fmt.Errorf("path %q could not be inspected: %w", displayRel, lerr)
			}
			if linfo.Mode()&os.ModeSymlink != 0 {
				resolved, rerr := filepath.EvalSymlinks(cur)
				if rerr != nil {
					// Check dangling symlink target so escaping dangling links are rejected too.
					linkTarget, rlErr := os.Readlink(cur)
					if rlErr != nil {
						return fmt.Errorf("path %q contains an unreadable symlink", displayRel)
					}
					if !filepath.IsAbs(linkTarget) {
						linkTarget = filepath.Join(filepath.Dir(cur), linkTarget)
					}
					linkTarget = filepath.Clean(linkTarget)
					if !isWithinRoot(absRoot, linkTarget) && !isWithinRoot(realRoot, linkTarget) {
						return fmt.Errorf("path %q escapes the project root via symlink", displayRel)
					}
					return nil
				}
				if !isWithinRoot(realRoot, resolved) {
					return fmt.Errorf("path %q escapes the project root via symlink", displayRel)
				}
			}
		}
	}

	if resolved, err := filepath.EvalSymlinks(cur); err == nil {
		if !isWithinRoot(realRoot, resolved) {
			return fmt.Errorf("path %q escapes the project root via symlink", displayRel)
		}
	}
	return nil
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func hasWindowsDrivePrefix(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func scanMigrations(absRoot, realRoot, relDir, migAbs string) ([]MigrationFile, error) {
	entries, err := os.ReadDir(migAbs)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	files := make([]MigrationFile, 0, len(names))
	for _, name := range names {
		relPath := filepath.ToSlash(filepath.Join(filepath.FromSlash(strings.ReplaceAll(relDir, "\\", "/")), name))
		fullPath, err := resolveSafeRelPath(absRoot, realRoot, relPath)
		if err != nil {
			return nil, fmt.Errorf("migration %q escapes project root: %w", name, err)
		}
		sum, size, err := hashFileSHA256(fullPath)
		if err != nil {
			return nil, fmt.Errorf("hash migration %q: %w", name, err)
		}
		files = append(files, MigrationFile{
			Name:   name,
			SHA256: sum,
			Bytes:  size,
		})
	}
	return files, nil
}

func hashFileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func collectFallbackNotes(absRoot string) ([]string, bool) {
	notes := []string{}
	envFound := false

	for _, name := range []string{"Dockerfile", "dockerfile", "Containerfile"} {
		if fileExists(filepath.Join(absRoot, name)) {
			notes = append(notes, fmt.Sprintf("Detected %s: PocketDeploy Scan & Run does not build or run Docker containers automatically. Provide a native backend.command or deploy via Cloud Run.", name))
			break
		}
	}

	for _, name := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
		if fileExists(filepath.Join(absRoot, name)) {
			notes = append(notes, fmt.Sprintf("Detected %s: multi-container Compose stacks require Docker Desktop or external hosting and are not launched by PocketDeploy Scan & Run.", name))
			break
		}
	}

	for _, name := range []string{".env", ".env.local"} {
		if fileExists(filepath.Join(absRoot, name)) {
			envFound = true
			notes = append(notes, fmt.Sprintf("Detected %s: do NOT commit, export, or bundle .env files into HTML exports, ZIP archives, or QR URLs. Supply secret values only at runtime.", name))
			break
		}
	}

	if hasPostgresRequirement(absRoot) {
		notes = append(notes, "Detected PostgreSQL dependency (e.g. psycopg/pg): PocketDeploy Scan & Run does not provision a local PostgreSQL server. Use SQLite for local embedded data or configure Cloud SQL / an external database explicitly.")
	}

	return notes, envFound
}

func hasPostgresRequirement(absRoot string) bool {
	if data, ok := readBoundedFile(filepath.Join(absRoot, "requirements.txt"), maxHintFileBytes); ok {
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if pythonReqPattern.MatchString(trimmed) {
				return true
			}
		}
	}

	if data, ok := readBoundedFile(filepath.Join(absRoot, "package.json"), maxHintFileBytes); ok {
		var pkg struct {
			Dependencies    map[string]string `json:"dependencies"`
			DevDependencies map[string]string `json:"devDependencies"`
		}
		if err := json.Unmarshal(data, &pkg); err == nil {
			for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
				for name := range deps {
					lower := strings.ToLower(name)
					if lower == "pg" || lower == "postgres" || lower == "pg-promise" {
						return true
					}
				}
			}
		}
	}

	return false
}

func readBoundedFile(path string, maxBytes int64) ([]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, false
	}
	return data, true
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isGoogleProfileRelevant(dbType, authProvider, deployTarget, absRoot string) bool {
	if authProvider == "google-oauth" || authProvider == "firebase-auth" {
		return true
	}
	if dbType == "firestore" || dbType == "rtdb" || dbType == "cloudsql" {
		return true
	}
	if deployTarget == "firebase-hosting" || deployTarget == "cloud-run" {
		return true
	}
	if absRoot != "" && fileExists(filepath.Join(absRoot, "firebase.json")) {
		return true
	}
	return false
}
