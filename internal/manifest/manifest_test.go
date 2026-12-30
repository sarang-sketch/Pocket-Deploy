package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func validSQLiteManifestJSON() string {
	return `{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "Notes App",
		"description": "Local full-stack notes demo",
		"frontend": {
			"dir": "dist",
			"spa": true
		},
		"backend": {
			"runtime": "binary",
			"command": ["bin/server"],
			"args": ["--mode", "local"],
			"cwd": "server",
			"envKeys": ["SESSION_KEY", "APP_ENV"]
		},
		"database": {
			"type": "sqlite",
			"path": "data/notes.db",
			"migrationsDir": "migrations"
		},
		"services": [
			{
				"name": "Mailer",
				"kind": "email",
				"envKeys": ["SMTP_PASS"],
				"required": true
			},
			{
				"name": "Analytics",
				"kind": "other",
				"envKeys": ["ANALYTICS_KEY"],
				"required": false
			}
		],
		"ports": {
			"preferredBackendPort": 8081
		}
	}`
}

func TestParseDefaultsAndStrictRejections(t *testing.T) {
	m, err := Parse([]byte(validSQLiteManifestJSON()))
	if err != nil {
		t.Fatalf("Parse valid manifest: %v", err)
	}
	if len(m.Backend.APIPrefixes) != 1 || m.Backend.APIPrefixes[0] != "/api" {
		t.Fatalf("unexpected default apiPrefixes: %#v", m.Backend.APIPrefixes)
	}
	if m.Backend.HealthPath != "/api/health" {
		t.Fatalf("unexpected default healthPath: %q", m.Backend.HealthPath)
	}
	if m.Backend.HealthTimeoutSec != 20 {
		t.Fatalf("unexpected default healthTimeoutSec: %d", m.Backend.HealthTimeoutSec)
	}
	if m.Backend.RestartPolicy != "never" {
		t.Fatalf("unexpected default restartPolicy: %q", m.Backend.RestartPolicy)
	}
	if m.Auth == nil || m.Auth.Provider != "none" {
		t.Fatalf("unexpected default auth: %#v", m.Auth)
	}
	if m.Deploy == nil || m.Deploy.Target != "none" {
		t.Fatalf("unexpected default deploy: %#v", m.Deploy)
	}

	cases := []struct {
		name string
		data string
	}{
		{"empty", "   "},
		{"null", "null"},
		{"unknown field", `{"schema":"pocketdeploy-app/v1","version":1,"name":"x","frontend":{"dir":"dist"},"extra":true}`},
		{"trailing token", `{"schema":"pocketdeploy-app/v1","version":1,"name":"x","frontend":{"dir":"dist"}} {}`},
		{"oversized", strings.Repeat("a", MaxManifestBytes+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.data)); err == nil {
				t.Fatalf("expected Parse(%s) to fail", tc.name)
			}
		})
	}
}

func TestLoadFromDirAndFile(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, Filename)
	writeTestFile(t, manifestPath, validSQLiteManifestJSON())

	mDir, rootDir, err := Load(dir)
	if err != nil {
		t.Fatalf("Load(dir): %v", err)
	}
	mFile, rootFile, err := Load(manifestPath)
	if err != nil {
		t.Fatalf("Load(file): %v", err)
	}
	if mDir.Name != "Notes App" || mFile.Name != "Notes App" {
		t.Fatalf("unexpected loaded names: %q, %q", mDir.Name, mFile.Name)
	}
	if rootDir != rootFile {
		t.Fatalf("expected identical project dir: %q vs %q", rootDir, rootFile)
	}
}

func TestResolveCommandRejectsShellWrappersAndControlChars(t *testing.T) {
	valid, err := ResolveCommand(&BackendConfig{
		Runtime: "node",
		Command: []string{"node", "server.js"},
		Args:    []string{"--port", "8080"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(valid) != 4 || valid[0] != "node" || valid[3] != "8080" {
		t.Fatalf("unexpected argv: %#v", valid)
	}

	rejected := []*BackendConfig{
		nil,
		{Runtime: "binary", Command: nil},
		{Runtime: "binary", Command: []string{"   "}},
		{Runtime: "binary", Command: []string{"node", "bad\x00arg"}},
		{Runtime: "binary", Command: []string{"sh", "-c", "echo hi"}},
		{Runtime: "binary", Command: []string{"/bin/bash", "-lc", "echo hi"}},
		{Runtime: "binary", Command: []string{"cmd.exe", "/c", "dir"}},
		{Runtime: "binary", Command: []string{"powershell", "-Command", "Get-Date"}},
		{Runtime: "binary", Command: []string{"powershell.exe", "-c", "dir"}},
		{Runtime: "binary", Command: []string{"pwsh", "-c", "ls"}},
		{Runtime: "binary", Command: []string{"pwsh.exe", "-EncodedCommand", "AAAA"}},
		{Runtime: "binary", Command: []string{"node"}, Args: []string{"line1\nline2"}},
	}
	for i, cfg := range rejected {
		if _, err := ResolveCommand(cfg); err == nil {
			t.Errorf("case %d (%#v): expected rejection", i, cfg)
		}
	}
}

func TestValidateValidSQLiteProjectWithMigrations(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "dist", "index.html"), "<!doctype html><h1>ok</h1>")
	writeTestFile(t, filepath.Join(dir, "server", "bin", "server"), "binary")
	mig1 := "CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT);\n"
	mig2 := "ALTER TABLE notes ADD COLUMN created_at TEXT;\n"
	writeTestFile(t, filepath.Join(dir, "migrations", "002_add_time.sql"), mig2)
	writeTestFile(t, filepath.Join(dir, "migrations", "001_init.sql"), mig1)
	writeTestFile(t, filepath.Join(dir, "migrations", "README.md"), "ignore me")

	m, err := Parse([]byte(validSQLiteManifestJSON()))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	report := Validate(m, dir)
	if !report.Valid {
		t.Fatalf("expected valid report, got issues: %#v", report.Issues)
	}
	if !report.HasBackend || report.DatabaseType != "sqlite" {
		t.Fatalf("unexpected report summary: %#v", report)
	}
	if !report.Runtime.Available {
		t.Fatalf("expected local binary to be detected as available: %#v", report.Runtime)
	}
	if len(report.Migrations) != 2 {
		t.Fatalf("expected 2 migrations, got %#v", report.Migrations)
	}
	if report.Migrations[0].Name != "001_init.sql" || report.Migrations[1].Name != "002_add_time.sql" {
		t.Fatalf("migrations not sorted: %#v", report.Migrations)
	}
	wantSum := sha256.Sum256([]byte(mig1))
	if report.Migrations[0].SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("unexpected SHA256: got %q want %q", report.Migrations[0].SHA256, hex.EncodeToString(wantSum[:]))
	}
	if report.Migrations[0].Bytes != int64(len(mig1)) {
		t.Fatalf("unexpected migration size: %d", report.Migrations[0].Bytes)
	}
	wantEnv := "APP_ENV,SESSION_KEY,SMTP_PASS"
	if strings.Join(report.RequiredEnvKeys, ",") != wantEnv {
		t.Fatalf("unexpected requiredEnvKeys: got %v want %s", report.RequiredEnvKeys, wantEnv)
	}
	if report.Issues == nil || report.FallbackNotes == nil {
		t.Fatalf("report slices must be non-nil")
	}
	if report.GoogleProfile != nil {
		t.Fatalf("did not expect GoogleProfile for plain sqlite project")
	}
}

func TestValidateRejectsUnsafeSettingsAndLeakedSecrets(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "dist", "index.html"), "<!doctype html>")

	secretSamples := []string{
		"API_KEY=supersecret",
		"AIzaSyFakeKeyValue1234",
		"sk-proj-fake1234",
		"GOCSPX-fakeSecret",
		"-----BEGIN PRIVATE KEY-----",
		"lowercase_key",
		"9INVALID",
	}
	for _, sample := range secretSamples {
		m, err := Parse([]byte(`{
			"schema": "pocketdeploy-app/v1",
			"version": 1,
			"name": "Bad Env",
			"frontend": {"dir": "dist"},
			"backend": {
				"runtime": "binary",
				"command": ["server"],
				"envKeys": ["` + sample + `"]
			}
		}`))
		if err != nil {
			t.Fatalf("Parse for %q: %v", sample, err)
		}
		rep := Validate(m, dir)
		if rep.Valid {
			t.Fatalf("expected invalid report for envKey %q", sample)
		}
		raw, _ := json.Marshal(rep)
		if strings.Contains(string(raw), "supersecret") ||
			strings.Contains(string(raw), "AIzaSyFakeKeyValue1234") ||
			strings.Contains(string(raw), "sk-proj-fake1234") ||
			strings.Contains(string(raw), "GOCSPX-fakeSecret") {
			t.Fatalf("validation report leaked secret material for %q: %s", sample, string(raw))
		}
	}

	// Privileged port and path traversal checks.
	m, err := Parse([]byte(`{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "Bad Paths",
		"frontend": {"dir": "../outside"},
		"backend": {
			"runtime": "binary",
			"command": ["server"],
			"cwd": "../escape",
			"apiPrefixes": ["api", "/api/../admin"],
			"healthPath": "health?x=1"
		},
		"database": {
			"type": "sqlite",
			"path": "/etc/passwd",
			"migrationsDir": "../../sql"
		},
		"ports": {
			"preferredBackendPort": 80
		}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rep := Validate(m, dir)
	if rep.Valid {
		t.Fatalf("expected invalid report")
	}
	fields := map[string]bool{}
	foundPriv := false
	for _, issue := range rep.Issues {
		if issue.Severity == "error" {
			fields[issue.Field] = true
		}
		if issue.Field == "ports.preferredBackendPort" && strings.Contains(strings.ToLower(issue.Message), "privileged") {
			foundPriv = true
		}
	}
	for _, want := range []string{"frontend.dir", "backend.cwd", "backend.apiPrefixes[0]", "backend.apiPrefixes[1]", "backend.healthPath", "database.path", "database.migrationsDir", "ports.preferredBackendPort"} {
		if !fields[want] {
			t.Errorf("missing expected error issue for field %q; got %#v", want, rep.Issues)
		}
	}
	if !foundPriv {
		t.Errorf("expected privileged port error message, got %#v", rep.Issues)
	}
}

func TestValidateRejectsEscapingSymlink(t *testing.T) {
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "index.html"), "secret")

	project := t.TempDir()
	linkDir := filepath.Join(project, "dist")
	if err := os.Symlink(outside, linkDir); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable on Windows without developer mode/elevation: %v", err)
		}
		t.Fatalf("symlink: %v", err)
	}

	m, err := Parse([]byte(`{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "Symlink Escape",
		"frontend": {"dir": "dist"}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rep := Validate(m, project)
	if rep.Valid {
		t.Fatalf("expected symlink escape to be rejected: %#v", rep.Issues)
	}
}

func TestValidateFallbackNotes(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "dist", "index.html"), "<!doctype html>")
	writeTestFile(t, filepath.Join(dir, "Dockerfile"), "FROM node:20\n")
	writeTestFile(t, filepath.Join(dir, "compose.yaml"), "services: {}\n")
	writeTestFile(t, filepath.Join(dir, ".env"), "TOP_SECRET=do-not-read-me\n")
	writeTestFile(t, filepath.Join(dir, "requirements.txt"), "flask==3.0.0\npsycopg[binary]==3.2.0\n")
	writeTestFile(t, filepath.Join(dir, "package.json"), `{"dependencies":{"pg":"^8.12.0"}}`)

	m, err := Parse([]byte(`{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "Dockerized App",
		"frontend": {"dir": "dist"}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rep := Validate(m, dir)
	if !rep.Valid {
		t.Fatalf("expected valid report with warnings/notes, got %#v", rep.Issues)
	}
	joined := strings.Join(rep.FallbackNotes, "\n")
	for _, needle := range []string{"Dockerfile", "compose.yaml", ".env", "PostgreSQL"} {
		if !strings.Contains(joined, needle) {
			t.Errorf("expected fallback note mentioning %q, got:\n%s", needle, joined)
		}
	}
	if strings.Contains(joined, "do-not-read-me") {
		t.Fatalf("fallback notes must never read or leak .env contents")
	}
	foundEnvWarn := false
	for _, issue := range rep.Issues {
		if issue.Severity == "warning" && strings.Contains(issue.Message, ".env") {
			foundEnvWarn = true
		}
	}
	if !foundEnvWarn {
		t.Errorf("expected warning issue about .env presence, got %#v", rep.Issues)
	}
}

func TestValidateGoogleProfileProductsLANAndNoSecretLeak(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "firebase.json"), `{"emulators":{"auth":{"port":9099},"firestore":{"port":8080}}}`)
	writeTestFile(t, filepath.Join(dir, "firestore.rules"), "rules_version = '2';")

	secretSentinel := "ultra-secret-oauth-value-xyz"
	envLookup := func(k string) (string, bool) {
		if k == "GOOGLE_CLIENT_SECRET" {
			return secretSentinel, true
		}
		return "", false
	}

	m, err := Parse([]byte(`{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "Google App",
		"frontend": {"dir": "dist"},
		"database": {"type": "firestore", "emulator": true},
		"auth": {
			"provider": "google-oauth",
			"clientIdEnv": "GOOGLE_CLIENT_ID",
			"clientSecretEnv": "GOOGLE_CLIENT_SECRET",
			"callbackPath": "/auth/google/callback",
			"allowedOrigins": ["http://localhost:8080", "http://127.0.0.1:8080"]
		},
		"deploy": {
			"target": "cloud-run",
			"projectIdEnv": "GCP_PROJECT_ID"
		}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	gp := ValidateGoogleProfile(m, dir, "192.168.1.25", envLookup)
	if !gp.Enabled {
		t.Fatalf("expected GoogleProfile enabled")
	}
	if !gp.EmulatorConfigFound {
		t.Fatalf("expected EmulatorConfigFound = true")
	}
	if !gp.LANCallbackWarning {
		t.Fatalf("expected LANCallbackWarning = true when allowedOrigins only lists localhost/127.0.0.1")
	}
	if gp.DatabaseProduct != "firestore" {
		t.Fatalf("unexpected databaseProduct: %q", gp.DatabaseProduct)
	}
	wantMissing := "GCP_PROJECT_ID,GOOGLE_CLIENT_ID"
	if strings.Join(gp.MissingEnvKeys, ",") != wantMissing {
		t.Fatalf("unexpected missingEnvKeys: got %v want %s", gp.MissingEnvKeys, wantMissing)
	}
	raw, _ := json.Marshal(gp)
	if strings.Contains(string(raw), secretSentinel) {
		t.Fatalf("GoogleProfileReport leaked secret value: %s", string(raw))
	}
	if !strings.Contains(string(raw), GoogleCredentialsURL) {
		t.Fatalf("expected GoogleCredentialsURL in checks: %s", string(raw))
	}
	if !strings.Contains(string(raw), FirebaseEmulatorDocsURL) {
		t.Fatalf("expected FirebaseEmulatorDocsURL in checks: %s", string(raw))
	}

	// Verify LAN warning clears when the LAN origin is explicitly listed.
	m.Auth.AllowedOrigins = append(m.Auth.AllowedOrigins, "http://192.168.1.25:8080")
	gpLANOK := ValidateGoogleProfile(m, dir, "192.168.1.25", envLookup)
	if gpLANOK.LANCallbackWarning {
		t.Fatalf("expected LANCallbackWarning = false when LAN origin is listed")
	}

	// Distinct messaging for RTDB vs Cloud SQL vs Firestore.
	m.Database.Type = "rtdb"
	gpRTDB := ValidateGoogleProfile(m, dir, "", envLookup)
	if !containsLayerText(gpRTDB.Checks, "database", "Realtime Database") || !containsLayerText(gpRTDB.Checks, "database", "database.rules.json") {
		t.Fatalf("expected RTDB-specific rules guidance, got %#v", gpRTDB.Checks)
	}

	m.Database.Type = "cloudsql"
	m.Database.MigrationsDir = "migrations"
	gpSQL := ValidateGoogleProfile(m, dir, "", envLookup)
	if !containsLayerText(gpSQL.Checks, "database", "Cloud SQL") || !containsLayerText(gpSQL.Checks, "database", "migrations") {
		t.Fatalf("expected Cloud SQL-specific migration guidance, got %#v", gpSQL.Checks)
	}
}

func TestValidateTriggersGoogleProfileWhenFirebaseJSONExists(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "dist", "index.html"), "<!doctype html>")
	writeTestFile(t, filepath.Join(dir, "firebase.json"), `{"emulators":{"hosting":{"port":5000}}}`)

	m, err := Parse([]byte(`{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "Firebase Static",
		"frontend": {"dir": "dist"}
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rep := Validate(m, dir)
	if rep.GoogleProfile == nil || !rep.GoogleProfile.Enabled || !rep.GoogleProfile.EmulatorConfigFound {
		t.Fatalf("expected GoogleProfile auto-enabled from firebase.json: %#v", rep.GoogleProfile)
	}
}

func containsLayerText(checks []GoogleCheck, layer, substr string) bool {
	for _, c := range checks {
		if c.Layer == layer && strings.Contains(c.Message, substr) {
			return true
		}
	}
	return false
}

func TestGoogleOAuthReproAndAuthConfiguredSeparation(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "frontend", "index.html"), "<!doctype html><h1>FieldBoard</h1>")
	writeTestFile(t, filepath.Join(dir, "server.py"), "print('ok')")

	const missingIDEnv = "PD_TEST_MISSING_OAUTH_CLIENT_ID_8"
	const missingSecretEnv = "PD_TEST_MISSING_OAUTH_CLIENT_SECRET_8"
	t.Setenv(missingIDEnv, "")
	t.Setenv(missingSecretEnv, "")

	manifestJSON := `{
		"schema": "pocketdeploy-app/v1",
		"version": 1,
		"name": "FieldBoard OAuth Copy",
		"frontend": {"dir": "frontend"},
		"backend": {
			"runtime": "binary",
			"command": ["server.py"],
			"envKeys": ["BOARD_TITLE"]
		},
		"auth": {
			"provider": "google-oauth",
			"clientIdEnv": "` + missingIDEnv + `",
			"clientSecretEnv": "` + missingSecretEnv + `",
			"callbackPath": "/auth/callback",
			"allowedOrigins": ["https://preview.example.org"]
		}
	}`
	m, err := Parse([]byte(manifestJSON))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	rep := Validate(m, dir)
	if !rep.Valid {
		t.Fatalf("expected Valid=true when manifest structure is valid, got issues: %#v", rep.Issues)
	}
	if rep.AuthConfigured {
		t.Fatalf("expected AuthConfigured=false when OAuth env vars are missing")
	}
	if rep.GoogleProfile == nil || !rep.GoogleProfile.Enabled || rep.GoogleProfile.Configured {
		t.Fatalf("expected GoogleProfile Enabled=true, Configured=false; got %#v", rep.GoogleProfile)
	}
	if strings.Join(rep.BackendEnvKeys, ",") != "BOARD_TITLE" {
		t.Fatalf("expected BackendEnvKeys=[BOARD_TITLE] without auth keys, got %v", rep.BackendEnvKeys)
	}
	if strings.Join(m.Backend.EnvKeys, ",") != "BOARD_TITLE" {
		t.Fatalf("expected Backend.EnvKeys not mutated, got %v", m.Backend.EnvKeys)
	}
	if len(rep.RequiredEnvKeys) != 3 {
		t.Fatalf("expected 3 RequiredEnvKeys (backend + 2 auth keys), got %v", rep.RequiredEnvKeys)
	}

	// Repro from more.md section 8 with preview-only origin and active LAN IP.
	gp := ValidateGoogleProfile(m, dir, "192.168.1.25", func(string) (string, bool) { return "", false })
	if gp.Configured {
		t.Fatalf("expected GoogleProfile.Configured=false with missing OAuth env vars")
	}
	if !gp.LANCallbackWarning {
		t.Fatalf("expected LANCallbackWarning=true when allowedOrigins only has https://preview.example.org for lanIP 192.168.1.25")
	}
	errCount := 0
	hasLANWarn := false
	for _, chk := range gp.Checks {
		if chk.Status == "error" {
			errCount++
			if chk.ProviderURL == "" {
				t.Fatalf("expected providerUrl on error check: %#v", chk)
			}
		}
		if chk.Status == "warning" && strings.Contains(chk.Message, "192.168.1.25") {
			hasLANWarn = true
			if chk.ProviderURL != GoogleCredentialsURL {
				t.Fatalf("expected GoogleCredentialsURL on LAN warning, got %q", chk.ProviderURL)
			}
		}
	}
	if errCount != 2 {
		t.Fatalf("expected 2 error checks for missing OAuth env vars, got %d (%#v)", errCount, gp.Checks)
	}
	if !hasLANWarn {
		t.Fatalf("expected actionable LAN warning check mentioning 192.168.1.25, got %#v", gp.Checks)
	}

	// Empty allowedOrigins with firebase-auth must also emit an explicit warning with ProviderURL.
	mEmptyOrigins := &Manifest{
		Schema:   SchemaVersion,
		Version:  FormatVersion,
		Name:     "Firebase Auth Empty Origins",
		Frontend: FrontendConfig{Dir: "frontend"},
		Auth: &AuthConfig{
			Provider:     "firebase-auth",
			ClientIDEnv:  missingIDEnv,
			CallbackPath: "/__/auth/handler",
		},
	}
	gpEmpty := ValidateGoogleProfile(mEmptyOrigins, dir, "", func(k string) (string, bool) { return "dummy", true })
	if !gpEmpty.Configured {
		t.Fatalf("expected Configured=true when env is set, got %#v", gpEmpty)
	}
	foundEmptyOriginsWarn := false
	for _, chk := range gpEmpty.Checks {
		if chk.Layer == "auth" && chk.Status == "warning" && strings.Contains(chk.Message, "allowedOrigins") && chk.ProviderURL == FirebaseConsoleURL {
			foundEmptyOriginsWarn = true
		}
	}
	if !foundEmptyOriginsWarn {
		t.Fatalf("expected explicit empty allowedOrigins warning with FirebaseConsoleURL, got %#v", gpEmpty.Checks)
	}

	// Now set dummy env vars and add the LAN origin -> AuthConfigured=true, LANCallbackWarning=false.
	t.Setenv(missingIDEnv, "dummy-client-id")
	t.Setenv(missingSecretEnv, "dummy-client-secret")
	m.Auth.AllowedOrigins = append(m.Auth.AllowedOrigins, "http://192.168.1.25:8080")

	repOK := Validate(m, dir)
	if !repOK.Valid || !repOK.AuthConfigured || repOK.GoogleProfile == nil || !repOK.GoogleProfile.Configured {
		t.Fatalf("expected Valid=true and AuthConfigured=true after env vars set, got %#v", repOK)
	}
	gpOK := ValidateGoogleProfile(m, dir, "192.168.1.25", os.LookupEnv)
	if !gpOK.Configured || gpOK.LANCallbackWarning {
		t.Fatalf("expected Configured=true and LANCallbackWarning=false, got %#v", gpOK)
	}
}

func TestMinimumRuntimeVersionEnforcement(t *testing.T) {
	// Unit tests for version parsing and comparison across runtimes.
	passCases := []struct {
		probe string
		min   string
	}{
		{"Python 3.14.3", "3.10"},
		{"Python 3.10.0", "3.10"},
		{"Python 3.13.0rc1", "3.10"},
		{"v24.14.0", "20.0"},
		{"v20.0.0", "20"},
		{"go version go1.26.12 windows/amd64", "1.26"},
		{"go version go1.26rc1 linux/amd64", "1.26"},
	}
	for _, tc := range passCases {
		_, ok, err := checkRuntimeMinVersion(tc.probe, tc.min)
		if err != nil || !ok {
			t.Errorf("expected %q >= %q to pass, got ok=%v err=%v", tc.probe, tc.min, ok, err)
		}
	}

	failCases := []struct {
		probe string
		min   string
	}{
		{"Python 3.9.18", "3.10"},
		{"v18.20.4", "20.0"},
		{"go version go1.25.9 linux/amd64", "1.26"},
	}
	for _, tc := range failCases {
		_, ok, err := checkRuntimeMinVersion(tc.probe, tc.min)
		if err != nil || ok {
			t.Errorf("expected %q < %q to fail, got ok=%v err=%v", tc.probe, tc.min, ok, err)
		}
	}

	// Integration test against installed Python.
	if _, ok := ResolvePythonExecutable(); !ok {
		t.Skip("python executable not available")
	}

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "dist", "index.html"), "<!doctype html><h1>ok</h1>")
	writeTestFile(t, filepath.Join(dir, "server.py"), "print('ok')")

	makePyManifest := func(minVer string) *Manifest {
		m, err := Parse([]byte(`{
			"schema": "pocketdeploy-app/v1",
			"version": 1,
			"name": "Py Version Test",
			"frontend": {"dir": "dist"},
			"backend": {
				"runtime": "python",
				"minVersion": "` + minVer + `",
				"command": ["python3", "server.py"]
			}
		}`))
		if err != nil {
			t.Fatalf("Parse(%q): %v", minVer, err)
		}
		return m
	}

	repPass := Validate(makePyManifest("3.10"), dir)
	if !repPass.Valid {
		t.Fatalf("expected installed Python to satisfy minVersion 3.10, got issues: %#v", repPass.Issues)
	}
	if !repPass.Runtime.Available {
		t.Fatalf("expected python runtime to be available")
	}

	repFail := Validate(makePyManifest("99.0"), dir)
	if repFail.Valid {
		t.Fatalf("expected minVersion 99.0 to fail validation")
	}
	foundMinVerErr := false
	for _, issue := range repFail.Issues {
		if issue.Severity == "error" && issue.Field == "backend.runtime" &&
			strings.Contains(issue.Message, "99.0") &&
			strings.Contains(issue.Message, repFail.Runtime.Version) &&
			strings.Contains(strings.ToLower(issue.Remediation), "upgrade") {
			foundMinVerErr = true
		}
	}
	if !foundMinVerErr {
		t.Fatalf("expected actionable error naming installed version %q, minimum 99.0, and upgrade fix; got %#v", repFail.Runtime.Version, repFail.Issues)
	}

	repMalformed := Validate(makePyManifest("latest"), dir)
	if repMalformed.Valid {
		t.Fatalf("expected malformed minVersion to fail validation")
	}

	// Verify the shipped FieldBoard example declares minVersion 3.10 and validates cleanly.
	exampleDir := filepath.Join("..", "..", "examples", "fullstack-board")
	exManifest, exRoot, err := Load(exampleDir)
	if err != nil {
		t.Fatalf("Load fullstack-board example: %v", err)
	}
	if exManifest.Backend == nil || exManifest.Backend.MinVersion != "3.10" {
		t.Fatalf("expected fullstack-board backend.minVersion=\"3.10\", got %+v", exManifest.Backend)
	}
	exReport := Validate(exManifest, exRoot)
	if !exReport.Valid {
		t.Fatalf("expected fullstack-board example to validate cleanly, got issues: %#v", exReport.Issues)
	}
}
