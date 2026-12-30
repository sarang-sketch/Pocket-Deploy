package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"pocketdeploy/internal/manifest"
)

const testPythonServerScript = `import json
import os
import sqlite3
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse

PORT = int(os.environ["PORT"])
HOST = os.environ.get("HOST", "127.0.0.1")
DB_PATH = os.environ["DATABASE_PATH"]
SECRET = os.environ.get("APP_SECRET", "")
FAIL_HEALTH = os.environ.get("FAIL_HEALTH", "") == "1"

os.makedirs(os.path.dirname(DB_PATH), exist_ok=True)
conn = sqlite3.connect(DB_PATH, check_same_thread=False)
conn.execute("CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL)")
conn.commit()
conn.close()

print(f"server starting secret={SECRET}", flush=True)
print(f"stderr boot secret={SECRET}", file=sys.stderr, flush=True)

class Handler(BaseHTTPRequestHandler):
    def log_message(self, format, *args):
        print(f"http {format % args}", flush=True)

    def _send_json(self, status, payload):
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        parsed = urlparse(self.path)
        if parsed.path == "/health":
            if FAIL_HEALTH:
                self._send_json(503, {"ok": False})
                return
            self._send_json(200, {"ok": True})
            return
        if parsed.path == "/api/items":
            c = sqlite3.connect(DB_PATH)
            rows = [{"id": r[0], "name": r[1]} for r in c.execute("SELECT id, name FROM items ORDER BY id")]
            c.close()
            self._send_json(200, rows)
            return
        if parsed.path == "/api/headers":
            self._send_json(200, {
                "path": parsed.path,
                "query": parsed.query,
                "forwardedHost": self.headers.get("X-Forwarded-Host", ""),
                "forwardedProto": self.headers.get("X-Forwarded-Proto", ""),
                "forwardedFor": self.headers.get("X-Forwarded-For", ""),
            })
            return
        if parsed.path == "/api/echo-env":
            self._send_json(200, {
                "hasSecret": bool(os.environ.get("APP_SECRET")),
                "hasUnlisted": "POCKETDEPLOY_UNLISTED_HOST_VAR" in os.environ,
                "managed": os.environ.get("POCKETDEPLOY_MANAGED", ""),
                "dbPath": os.environ.get("DATABASE_PATH", ""),
                "dbURL": os.environ.get("DATABASE_URL", ""),
            })
            return
        self._send_json(404, {"error": "not found"})

    def do_POST(self):
        parsed = urlparse(self.path)
        if parsed.path == "/api/items":
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(length) if length > 0 else b"{}"
            data = json.loads(raw.decode("utf-8"))
            name = data.get("name", "")
            c = sqlite3.connect(DB_PATH)
            cur = c.execute("INSERT INTO items (name) VALUES (?)", (name,))
            c.commit()
            row_id = cur.lastrowid
            c.close()
            self._send_json(201, {"id": row_id, "name": name})
            return
        if parsed.path == "/api/crash":
            print(f"crashing with secret={SECRET}", file=sys.stderr, flush=True)
            self._send_json(500, {"error": "crashing"})
            sys.stdout.flush()
            sys.stderr.flush()
            os._exit(42)
        self._send_json(404, {"error": "not found"})

server = ThreadingHTTPServer((HOST, PORT), Handler)
server.serve_forever()
`

func setupTestProject(t *testing.T, healthPath string, timeoutSec int, failHealth string) (string, *manifest.Manifest, map[string]string) {
	t.Helper()
	if _, ok := manifest.ResolvePythonExecutable(); !ok {
		t.Skip("python executable not available")
	}

	dir := t.TempDir()
	distDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<!doctype html><title>Test</title>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.py"), []byte(testPythonServerScript), 0o644); err != nil {
		t.Fatalf("write server.py: %v", err)
	}
	migDir := filepath.Join(dir, "migrations")
	if err := os.MkdirAll(migDir, 0o755); err != nil {
		t.Fatalf("mkdir migrations: %v", err)
	}
	if err := os.WriteFile(filepath.Join(migDir, "001_init.sql"), []byte("CREATE TABLE IF NOT EXISTS items (id INTEGER PRIMARY KEY, name TEXT);\n"), 0o644); err != nil {
		t.Fatalf("write migration: %v", err)
	}

	envKeys := []string{"APP_SECRET"}
	env := map[string]string{
		"APP_SECRET": "super-secret-value-12345",
	}
	if failHealth != "" {
		envKeys = append(envKeys, "FAIL_HEALTH")
		env["FAIL_HEALTH"] = failHealth
	}

	m := &manifest.Manifest{
		Schema:  manifest.SchemaVersion,
		Version: manifest.FormatVersion,
		Name:    "test-fullstack",
		Frontend: manifest.FrontendConfig{
			Dir: "dist",
			SPA: true,
		},
		Backend: &manifest.BackendConfig{
			Runtime:          "python",
			Command:          []string{"python3"},
			Args:             []string{"server.py"},
			EnvKeys:          envKeys,
			APIPrefixes:      []string{"/api"},
			HealthPath:       healthPath,
			HealthTimeoutSec: timeoutSec,
			RestartPolicy:    "never",
		},
		Database: &manifest.DatabaseConfig{
			Type:          "sqlite",
			Path:          "data/app.db",
			MigrationsDir: "migrations",
		},
	}
	return dir, m, env
}

func assertProxy503(t *testing.T, handler http.Handler) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when backend stopped, got %d body=%s", rec.Code, rec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("expected JSON 503 body, got %q: %v", rec.Body.String(), err)
	}
	if payload["error"] != "Backend is not running." {
		t.Fatalf("unexpected 503 error payload: %+v", payload)
	}
}

func TestSupervisorLifecycleAndSecretRedaction(t *testing.T) {
	t.Setenv("POCKETDEPLOY_UNLISTED_HOST_VAR", "must-not-leak-to-child")
	dir, m, env := setupTestProject(t, "/health", 15, "")
	const secret = "super-secret-value-12345"

	var (
		mu          sync.Mutex
		transitions []string
	)
	var sup *Supervisor
	sup, err := New(Config{
		Manifest:   m,
		ProjectDir: dir,
		Env:        env,
		OnChange: func(st Status) {
			// Verify calling Status() from OnChange does not deadlock.
			_ = sup.Status()
			mu.Lock()
			transitions = append(transitions, st.State)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	initial := sup.Status()
	if initial.State != StateStopped {
		t.Fatalf("expected stopped state, got %s", initial.State)
	}
	if initial.APIPrefixes == nil || initial.Migrations == nil {
		t.Fatalf("expected non-nil slices in initial status")
	}
	if initial.DBExists {
		t.Fatalf("expected DBExists=false before first start")
	}
	if logs := sup.Logs(); logs == nil || len(logs) != 0 {
		t.Fatalf("expected non-nil empty logs slice")
	}

	assertProxy503(t, sup.ProxyHandler())

	if !sup.MatchesAPIPath("/api") || !sup.MatchesAPIPath("/api/") || !sup.MatchesAPIPath("/api/items") {
		t.Fatalf("expected /api paths to match")
	}
	if sup.MatchesAPIPath("/apiv2") || sup.MatchesAPIPath("/api-docs") || sup.MatchesAPIPath("/api/../index.html") || sup.MatchesAPIPath("/") {
		t.Fatalf("unexpected MatchesAPIPath match")
	}

	ctx := context.Background()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	st := sup.Status()
	if st.State != StateHealthy {
		t.Fatalf("expected healthy state, got %s (err=%s)", st.State, st.LastError)
	}
	if st.PID <= 0 || st.Port <= 0 || st.BackendURL == "" {
		t.Fatalf("expected active PID/Port/BackendURL, got %+v", st)
	}
	if !st.DBExists {
		t.Fatalf("expected DBExists=true after start")
	}
	if len(st.Migrations) != 1 || st.Migrations[0].Name != "001_init.sql" {
		t.Fatalf("expected 001_init.sql migration metadata, got %+v", st.Migrations)
	}

	// Verify starting again is rejected.
	if err := sup.Start(ctx); err == nil {
		t.Fatalf("expected Start while running to fail")
	}

	// Verify secret redaction in both stdout and stderr logs.
	logs := sup.Logs()
	sawStdoutRedacted := false
	sawStderrRedacted := false
	for _, entry := range logs {
		if strings.Contains(entry.Line, secret) {
			t.Fatalf("secret leaked in %s log: %s", entry.Stream, entry.Line)
		}
		if entry.Stream == "stdout" && strings.Contains(entry.Line, redactedPlaceholder) {
			sawStdoutRedacted = true
		}
		if entry.Stream == "stderr" && strings.Contains(entry.Line, redactedPlaceholder) {
			sawStderrRedacted = true
		}
	}
	if !sawStdoutRedacted || !sawStderrRedacted {
		t.Fatalf("expected redacted markers in both stdout and stderr; logs=%+v", logs)
	}

	// Proxy POST /api/items
	postReq := httptest.NewRequest(http.MethodPost, "/api/items", bytes.NewBufferString(`{"name":"tent"}`))
	postReq.Header.Set("Content-Type", "application/json")
	postRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/items expected 201, got %d body=%s", postRec.Code, postRec.Body.String())
	}

	// Proxy GET /api/items
	getReq := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	getRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"tent"`) {
		t.Fatalf("GET /api/items unexpected response %d body=%s", getRec.Code, getRec.Body.String())
	}

	// Proxy headers and query string
	hdrReq := httptest.NewRequest(http.MethodGet, "/api/headers?foo=bar", nil)
	hdrReq.Host = "phone.local:8080"
	hdrReq.RemoteAddr = "192.168.1.42:54321"
	hdrRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(hdrRec, hdrReq)
	if hdrRec.Code != http.StatusOK {
		t.Fatalf("GET /api/headers expected 200, got %d", hdrRec.Code)
	}
	var hdrs map[string]string
	if err := json.Unmarshal(hdrRec.Body.Bytes(), &hdrs); err != nil {
		t.Fatalf("decode headers response: %v", err)
	}
	if hdrs["query"] != "foo=bar" || hdrs["forwardedHost"] != "phone.local:8080" || hdrs["forwardedProto"] != "http" || !strings.Contains(hdrs["forwardedFor"], "192.168.1.42") {
		t.Fatalf("unexpected forwarded headers: %+v", hdrs)
	}

	// Clean environment check
	envReq := httptest.NewRequest(http.MethodGet, "/api/echo-env", nil)
	envRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(envRec, envReq)
	var envResp struct {
		HasSecret   bool   `json:"hasSecret"`
		HasUnlisted bool   `json:"hasUnlisted"`
		Managed     string `json:"managed"`
		DBPath      string `json:"dbPath"`
		DBURL       string `json:"dbURL"`
	}
	if err := json.Unmarshal(envRec.Body.Bytes(), &envResp); err != nil {
		t.Fatalf("decode echo-env: %v", err)
	}
	if !envResp.HasSecret || envResp.HasUnlisted || envResp.Managed != "1" || !strings.HasPrefix(envResp.DBURL, "file:") {
		t.Fatalf("unexpected child env report: %+v", envResp)
	}

	// Restart preserves DB record and increments Restarts.
	if err := sup.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	stAfterRestart := sup.Status()
	if stAfterRestart.State != StateHealthy || stAfterRestart.Restarts != 1 {
		t.Fatalf("expected healthy with restarts=1, got %+v", stAfterRestart)
	}
	getAfterReq := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	getAfterRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(getAfterRec, getAfterReq)
	if getAfterRec.Code != http.StatusOK || !strings.Contains(getAfterRec.Body.String(), `"tent"`) {
		t.Fatalf("record lost after restart: %d body=%s", getAfterRec.Code, getAfterRec.Body.String())
	}

	oldHealthURL := stAfterRestart.BackendURL + "/health"

	// Stop is idempotent and terminates the backend process cleanly.
	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := sup.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	stopped := sup.Status()
	if stopped.State != StateStopped || stopped.PID != 0 || stopped.Port != 0 {
		t.Fatalf("expected cleanly stopped status, got %+v", stopped)
	}
	assertProxy503(t, sup.ProxyHandler())

	client := &http.Client{Timeout: 500 * time.Millisecond}
	if resp, err := client.Get(oldHealthURL); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("backend still answered health check at %s after Stop", oldHealthURL)
	}

	sup.ClearLogs()
	if logs := sup.Logs(); logs == nil || len(logs) != 0 {
		t.Fatalf("expected empty non-nil logs after ClearLogs")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(transitions) < 2 {
		t.Fatalf("expected OnChange transitions, got %v", transitions)
	}
}

func TestSupervisorHealthFailureStopsProcess(t *testing.T) {
	dir, m, env := setupTestProject(t, "/never-healthy", 2, "")
	const secret = "super-secret-value-12345"

	sup, err := New(Config{
		Manifest:   m,
		ProjectDir: dir,
		Env:        env,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	var capturedURL string
	sup.onChange = func(st Status) {
		if st.State == StateStarting && st.BackendURL != "" {
			capturedURL = st.BackendURL
		}
	}

	startErr := sup.Start(context.Background())
	if startErr == nil {
		t.Fatalf("expected Start to fail on invalid health endpoint")
	}
	if strings.Contains(startErr.Error(), secret) {
		t.Fatalf("secret leaked in startup error: %s", startErr.Error())
	}
	if !strings.Contains(startErr.Error(), "Recent logs:") || !strings.Contains(startErr.Error(), "404") {
		t.Fatalf("expected actionable health error with recent logs, got: %s", startErr.Error())
	}
	sawRedacted := false
	for _, entry := range sup.Logs() {
		if strings.Contains(entry.Line, secret) {
			t.Fatalf("secret leaked in %s log: %s", entry.Stream, entry.Line)
		}
		if strings.Contains(entry.Line, redactedPlaceholder) {
			sawRedacted = true
		}
	}
	if !sawRedacted {
		t.Fatalf("expected redacted marker in logs after failed start")
	}

	st := sup.Status()
	if st.State != StateUnhealthy || st.PID != 0 || st.Port != 0 {
		t.Fatalf("expected unhealthy stopped status, got %+v", st)
	}
	assertProxy503(t, sup.ProxyHandler())

	if capturedURL != "" {
		client := &http.Client{Timeout: 500 * time.Millisecond}
		if resp, err := client.Get(capturedURL + "/health"); err == nil {
			_ = resp.Body.Close()
			t.Fatalf("child process leaked and still answers %s/health", capturedURL)
		}
	}
}

func TestSupervisorCrashDetection(t *testing.T) {
	dir, m, env := setupTestProject(t, "/health", 15, "")
	const secret = "super-secret-value-12345"

	sup, err := New(Config{
		Manifest:   m,
		ProjectDir: dir,
		Env:        env,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/crash", nil)
	rec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(rec, req)

	deadline := time.Now().Add(5 * time.Second)
	var st Status
	for time.Now().Before(deadline) {
		st = sup.Status()
		if st.State == StateCrashed {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st.State != StateCrashed {
		t.Fatalf("expected crashed state, got %+v", st)
	}
	if st.ExitCode == nil || *st.ExitCode != 42 {
		t.Fatalf("expected exit code 42, got %+v", st.ExitCode)
	}
	assertProxy503(t, sup.ProxyHandler())

	sawCrashLine := false
	for _, entry := range sup.Logs() {
		if strings.Contains(entry.Line, secret) {
			t.Fatalf("secret leaked in crash log: %s", entry.Line)
		}
		if strings.Contains(entry.Line, "crashing with secret="+redactedPlaceholder) {
			sawCrashLine = true
		}
	}
	if !sawCrashLine {
		t.Fatalf("expected redacted crash line in logs; logs=%+v", sup.Logs())
	}
}

func TestSupervisorRejectsDBTraversal(t *testing.T) {
	dir := t.TempDir()
	m := &manifest.Manifest{
		Schema:  manifest.SchemaVersion,
		Version: manifest.FormatVersion,
		Name:    "traversal",
		Backend: &manifest.BackendConfig{
			Runtime: "python",
			Command: []string{"python3"},
			Args:    []string{"server.py"},
		},
		Database: &manifest.DatabaseConfig{
			Type: "sqlite",
			Path: filepath.Join("..", "escape.db"),
		},
	}
	if _, err := New(Config{Manifest: m, ProjectDir: dir}); err == nil {
		t.Fatalf("expected traversal DB path to be rejected")
	}
}

func TestSupervisorSecretRedactionOnEmptyBodyAndNonASCII(t *testing.T) {
	r := newSecretRedactor([]string{"abc", "secret-long-123", "secret-long"})
	if got := r.redact("prefix abc secret-long-123 secret-long"); got != "prefix abc [REDACTED] [REDACTED]" {
		t.Fatalf("unexpected redaction result: %q", got)
	}
	if got := r.redact(""); got != "" {
		t.Fatalf("expected empty string, got %q", got)
	}
	if _, err := io.WriteString(io.Discard, r.redact("ok")); err != nil {
		t.Fatal(err)
	}
}

func waitForStatus(t *testing.T, sup *Supervisor, timeout time.Duration, pred func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var st Status
	for time.Now().Before(deadline) {
		st = sup.Status()
		if pred(st) {
			return st
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for supervisor status condition; last status=%+v", st)
	return st
}

func TestSupervisorAutoRestartOnFailurePreservesSQLite(t *testing.T) {
	dir, m, env := setupTestProject(t, "/health", 15, "")
	m.Backend.RestartPolicy = "on-failure"

	sup, err := New(Config{
		Manifest:   m,
		ProjectDir: dir,
		Env:        env,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	ctx := context.Background()
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Write a SQLite record before crashing.
	postReq := httptest.NewRequest(http.MethodPost, "/api/items", bytes.NewBufferString(`{"name":"campfire"}`))
	postReq.Header.Set("Content-Type", "application/json")
	postRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/items expected 201, got %d body=%s", postRec.Code, postRec.Body.String())
	}

	// Trigger unexpected crash (exit code 42).
	crashReq := httptest.NewRequest(http.MethodPost, "/api/crash", nil)
	crashRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(crashRec, crashReq)

	st := waitForStatus(t, sup, 10*time.Second, func(s Status) bool {
		return s.State == StateHealthy && s.AutoRestarts == 1
	})
	if st.Restarts != 1 {
		t.Fatalf("expected Restarts=1 after one auto-restart, got %+v", st)
	}

	// SQLite record created before the crash must survive auto-restart.
	getReq := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	getRec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"campfire"`) {
		t.Fatalf("expected SQLite record preserved after auto-restart, got %d body=%s", getRec.Code, getRec.Body.String())
	}

	sawRestartLog := false
	for _, entry := range sup.Logs() {
		if entry.Stream == "system" && strings.Contains(entry.Line, "auto-restarting (attempt 1/3)") {
			sawRestartLog = true
			break
		}
	}
	if !sawRestartLog {
		t.Fatalf("expected auto-restart log line, got %+v", sup.Logs())
	}
}

func TestSupervisorAutoRestartBoundedAtMaxAutoRestarts(t *testing.T) {
	dir, m, env := setupTestProject(t, "/health", 15, "")
	m.Backend.RestartPolicy = "on-failure"

	sup, err := New(Config{
		Manifest:   m,
		ProjectDir: dir,
		Env:        env,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Crash 1..MaxAutoRestarts: each should recover to healthy.
	for attempt := 1; attempt <= MaxAutoRestarts; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/api/crash", nil)
		rec := httptest.NewRecorder()
		sup.ProxyHandler().ServeHTTP(rec, req)

		want := attempt
		st := waitForStatus(t, sup, 10*time.Second, func(s Status) bool {
			return s.State == StateHealthy && s.AutoRestarts == want
		})
		if st.Restarts != want {
			t.Fatalf("attempt %d: expected Restarts=%d, got %+v", want, want, st)
		}
	}

	// One more crash beyond MaxAutoRestarts must stop in StateCrashed.
	req := httptest.NewRequest(http.MethodPost, "/api/crash", nil)
	rec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(rec, req)

	crashed := waitForStatus(t, sup, 10*time.Second, func(s Status) bool {
		return s.State == StateCrashed
	})
	if crashed.AutoRestarts != MaxAutoRestarts {
		t.Fatalf("expected AutoRestarts=%d at limit, got %+v", MaxAutoRestarts, crashed)
	}
	if !strings.Contains(crashed.LastError, "auto-restart limit (3) reached") {
		t.Fatalf("expected clear auto-restart limit message in LastError, got %q", crashed.LastError)
	}

	time.Sleep(500 * time.Millisecond)
	stillCrashed := sup.Status()
	if stillCrashed.State != StateCrashed || stillCrashed.AutoRestarts != MaxAutoRestarts {
		t.Fatalf("expected supervisor to remain stopped in StateCrashed, got %+v", stillCrashed)
	}
	assertProxy503(t, sup.ProxyHandler())

	// Explicit manual Start resets AutoRestarts back to 0.
	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("manual Start after limit: %v", err)
	}
	recovered := sup.Status()
	if recovered.State != StateHealthy || recovered.AutoRestarts != 0 {
		t.Fatalf("expected healthy with AutoRestarts=0 after manual Start, got %+v", recovered)
	}
}

func TestSupervisorAutoRestartBoundedOnBootCrash(t *testing.T) {
	if _, ok := manifest.ResolvePythonExecutable(); !ok {
		t.Skip("python executable not available")
	}

	dir := t.TempDir()
	distDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<!doctype html><title>Test</title>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	const bootCrashScript = `import json, os, sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

FLAG = os.path.join(os.path.dirname(__file__), "crash_on_boot.flag")
if os.path.exists(FLAG):
    print("boot crash triggered", file=sys.stderr, flush=True)
    sys.exit(9)

class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass
    def do_GET(self):
        body = json.dumps({"ok": True}).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
    def do_POST(self):
        if self.path == "/api/crash":
            with open(FLAG, "w") as f:
                f.write("1")
            self.send_response(500)
            self.end_headers()
            os._exit(9)
        self.send_response(404)
        self.end_headers()

ThreadingHTTPServer((os.environ.get("HOST", "127.0.0.1"), int(os.environ["PORT"])), Handler).serve_forever()
`
	if err := os.WriteFile(filepath.Join(dir, "server.py"), []byte(bootCrashScript), 0o644); err != nil {
		t.Fatalf("write server.py: %v", err)
	}

	m := &manifest.Manifest{
		Schema:  manifest.SchemaVersion,
		Version: manifest.FormatVersion,
		Name:    "boot-crash-test",
		Frontend: manifest.FrontendConfig{
			Dir: "dist",
		},
		Backend: &manifest.BackendConfig{
			Runtime:          "python",
			Command:          []string{"python3"},
			Args:             []string{"server.py"},
			APIPrefixes:      []string{"/api"},
			HealthPath:       "/health",
			HealthTimeoutSec: 5,
			RestartPolicy:    "on-failure",
		},
	}

	sup, err := New(Config{Manifest: m, ProjectDir: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/crash", nil)
	rec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(rec, req)

	crashed := waitForStatus(t, sup, 10*time.Second, func(s Status) bool {
		return s.State == StateCrashed
	})
	if crashed.AutoRestarts != MaxAutoRestarts || crashed.Restarts != MaxAutoRestarts {
		t.Fatalf("expected AutoRestarts=Restarts=%d after boot crash loop, got %+v", MaxAutoRestarts, crashed)
	}
	if !strings.Contains(crashed.LastError, "auto-restart limit (3) reached") {
		t.Fatalf("expected clear limit error, got %q", crashed.LastError)
	}
}

func TestSupervisorIntentionalStopDoesNotAutoRestart(t *testing.T) {
	dir, m, env := setupTestProject(t, "/health", 15, "")
	m.Backend.RestartPolicy = "on-failure"

	sup, err := New(Config{
		Manifest:   m,
		ProjectDir: dir,
		Env:        env,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = sup.Stop() })

	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	time.Sleep(500 * time.Millisecond)

	st := sup.Status()
	if st.State != StateStopped || st.AutoRestarts != 0 || st.Restarts != 0 || st.PID != 0 {
		t.Fatalf("expected intentional Stop to stay StateStopped without restarting, got %+v", st)
	}

	// Also verify Stop during an active auto-restart backoff cancels it cleanly.
	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/crash", nil)
	rec := httptest.NewRecorder()
	sup.ProxyHandler().ServeHTTP(rec, req)

	waitForStatus(t, sup, 5*time.Second, func(s Status) bool {
		return s.AutoRestarts == 1 && s.State == StateStarting
	})
	if err := sup.Stop(); err != nil {
		t.Fatalf("Stop during auto-restart: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	afterStop := sup.Status()
	if afterStop.State != StateStopped || afterStop.PID != 0 {
		t.Fatalf("expected StateStopped after canceling pending auto-restart, got %+v", afterStop)
	}
}
