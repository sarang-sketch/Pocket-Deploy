package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"pocketdeploy/internal/manifest"
)

const (
	StateStopped   = "stopped"
	StateStarting  = "starting"
	StateHealthy   = "healthy"
	StateUnhealthy = "unhealthy"
	StateCrashed   = "crashed"

	// MaxAutoRestarts bounds consecutive automatic restart attempts under restartPolicy "on-failure".
	MaxAutoRestarts = 3

	autoRestartDelay       = 300 * time.Millisecond
	autoRestartResetWindow = 30 * time.Second
	defaultMaxLogLines     = 500
	defaultHealthPath      = "/health"
	defaultHealthTimeout   = 15 * time.Second
	healthPollInterval     = 150 * time.Millisecond
	maxScannerLineBytes    = 64 * 1024
	minRedactLength        = 4
	redactedPlaceholder    = "[REDACTED]"
	ioDrainTimeout         = 2 * time.Second
)

var safeInheritedEnvVars = []string{
	"PATH",
	"SYSTEMROOT",
	"TEMP",
	"TMP",
	"TMPDIR",
	"HOME",
	"USERPROFILE",
	"PATHEXT",
	"COMSPEC",
	"LOCALAPPDATA",
	"APPDATA",
	"LANG",
}

// LogEntry represents a single captured log line from the managed backend.
type LogEntry struct {
	Time   time.Time `json:"time"`
	Stream string    `json:"stream"`
	Line   string    `json:"line"`
}

// Status reports the current runtime state of the managed backend.
type Status struct {
	State        string                   `json:"state"`
	PID          int                      `json:"pid"`
	Port         int                      `json:"port"`
	BackendURL   string                   `json:"backendURL"`
	APIPrefixes  []string                 `json:"apiPrefixes"`
	DBPath       string                   `json:"dbPath"`
	DBExists     bool                     `json:"dbExists"`
	Migrations   []manifest.MigrationFile `json:"migrations"`
	StartedAt    *time.Time               `json:"startedAt,omitempty"`
	Restarts     int                      `json:"restarts"`
	AutoRestarts int                      `json:"autoRestarts"`
	LastError    string                   `json:"lastError,omitempty"`
	ExitCode     *int                     `json:"exitCode,omitempty"`
}

// Config configures a Supervisor instance.
type Config struct {
	Manifest    *manifest.Manifest
	ProjectDir  string
	Env         map[string]string
	DataDir     string
	MaxLogLines int
	OnChange    func(Status)
}

type secretRedactor struct {
	replacer *strings.Replacer
}

func newSecretRedactor(values []string) secretRedactor {
	seen := make(map[string]struct{}, len(values))
	filtered := make([]string, 0, len(values))
	for _, v := range values {
		if len(v) < minRedactLength {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		filtered = append(filtered, v)
	}
	if len(filtered) == 0 {
		return secretRedactor{}
	}
	sort.Slice(filtered, func(i, j int) bool {
		if len(filtered[i]) != len(filtered[j]) {
			return len(filtered[i]) > len(filtered[j])
		}
		return filtered[i] < filtered[j]
	})
	pairs := make([]string, 0, len(filtered)*2)
	for _, v := range filtered {
		pairs = append(pairs, v, redactedPlaceholder)
	}
	return secretRedactor{replacer: strings.NewReplacer(pairs...)}
}

func (r secretRedactor) redact(s string) string {
	if r.replacer == nil || s == "" {
		return s
	}
	return r.replacer.Replace(s)
}

// Supervisor manages a manifest-declared backend child process and its reverse proxy.
type Supervisor struct {
	cfg           Config
	projectDir    string
	dataDir       string
	backendCwd    string
	dbPath        string
	migrationsDir string
	apiPrefixes   []string
	healthPath    string
	healthTimeout time.Duration
	maxLogLines   int
	envCopy       map[string]string
	onChange      func(Status)

	opMu sync.Mutex

	mu             sync.Mutex
	state          string
	pid            int
	port           int
	backendURL     string
	migrations     []manifest.MigrationFile
	startedAt      *time.Time
	restarts       int
	autoRestarts   int
	healthyAt      time.Time
	lastError      string
	exitCode       *int
	logs           []LogEntry
	redactor       secretRedactor
	cmd            *exec.Cmd
	proxy          *httputil.ReverseProxy
	proxyTransport *http.Transport
	starting       bool
	stopping       bool
	waitDone       chan struct{}
	startCancel    context.CancelFunc
	restartCancel  context.CancelFunc
	restartStopCh  chan struct{}
	restartDoneCh  chan struct{}
	restartPending bool
	gen            uint64
}

// New validates configuration and constructs a stopped Supervisor.
func New(cfg Config) (*Supervisor, error) {
	if cfg.Manifest == nil {
		return nil, errors.New("manifest is required")
	}
	if cfg.Manifest.Backend == nil {
		return nil, errors.New("manifest backend configuration is required")
	}
	if _, err := manifest.ResolveCommand(cfg.Manifest.Backend); err != nil {
		return nil, fmt.Errorf("invalid backend command: %w", err)
	}
	if strings.TrimSpace(cfg.ProjectDir) == "" {
		return nil, errors.New("project directory is required")
	}

	projectDir, err := filepath.Abs(filepath.Clean(cfg.ProjectDir))
	if err != nil {
		return nil, fmt.Errorf("resolve project directory: %w", err)
	}

	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(projectDir, ".pocketdeploy-data")
	} else {
		dataDir, err = filepath.Abs(filepath.Clean(dataDir))
		if err != nil {
			return nil, fmt.Errorf("resolve data directory: %w", err)
		}
	}

	backendCwd := projectDir
	if rawCwd := strings.TrimSpace(cfg.Manifest.Backend.Cwd); rawCwd != "" {
		candidate, err := resolveSafePath(rawCwd, projectDir)
		if err != nil {
			return nil, fmt.Errorf("invalid backend working directory: %w", err)
		}
		backendCwd = candidate
	}

	var dbPath string
	var migrationsDir string
	if cfg.Manifest.Database != nil {
		if strings.EqualFold(strings.TrimSpace(cfg.Manifest.Database.Type), "sqlite") {
			rawDB := strings.TrimSpace(cfg.Manifest.Database.Path)
			if rawDB == "" {
				dbPath = filepath.Join(dataDir, "app.db")
			} else {
				dbPath, err = resolveSafePath(rawDB, projectDir, dataDir)
				if err != nil {
					return nil, fmt.Errorf("invalid sqlite database path: %w", err)
				}
			}
		}
		if rawMig := strings.TrimSpace(cfg.Manifest.Database.MigrationsDir); rawMig != "" {
			migrationsDir, err = resolveSafePath(rawMig, projectDir)
			if err != nil {
				return nil, fmt.Errorf("invalid migrations directory: %w", err)
			}
		}
	}

	maxLogLines := cfg.MaxLogLines
	if maxLogLines <= 0 {
		maxLogLines = defaultMaxLogLines
	}

	healthPath := strings.TrimSpace(cfg.Manifest.Backend.HealthPath)
	if healthPath == "" {
		healthPath = defaultHealthPath
	} else if !strings.HasPrefix(healthPath, "/") {
		healthPath = "/" + healthPath
	}

	healthTimeout := defaultHealthTimeout
	if cfg.Manifest.Backend.HealthTimeoutSec > 0 {
		healthTimeout = time.Duration(cfg.Manifest.Backend.HealthTimeoutSec) * time.Second
	}

	apiPrefixes := normalizePrefixes(cfg.Manifest.Backend.APIPrefixes)

	envCopy := make(map[string]string, len(cfg.Env))
	for k, v := range cfg.Env {
		envCopy[k] = v
	}

	initialSecrets := make([]string, 0, len(cfg.Manifest.Backend.EnvKeys))
	for _, rawKey := range cfg.Manifest.Backend.EnvKeys {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		if val, ok := envCopy[key]; ok && len(val) >= minRedactLength {
			initialSecrets = append(initialSecrets, val)
		}
	}

	return &Supervisor{
		cfg:           cfg,
		projectDir:    projectDir,
		dataDir:       dataDir,
		backendCwd:    backendCwd,
		dbPath:        dbPath,
		migrationsDir: migrationsDir,
		apiPrefixes:   apiPrefixes,
		healthPath:    healthPath,
		healthTimeout: healthTimeout,
		maxLogLines:   maxLogLines,
		envCopy:       envCopy,
		onChange:      cfg.OnChange,
		state:         StateStopped,
		migrations:    make([]manifest.MigrationFile, 0),
		logs:          make([]LogEntry, 0),
		redactor:      newSecretRedactor(initialSecrets),
	}, nil
}

// Start validates the manifest, spawns the backend process, and waits for its health check.
func (s *Supervisor) Start(ctx context.Context) error {
	for {
		s.cancelPendingAutoRestartAndWait()
		s.opMu.Lock()
		s.mu.Lock()
		if s.restartPending {
			s.mu.Unlock()
			s.opMu.Unlock()
			continue
		}
		if s.cmd != nil || s.starting || s.state == StateHealthy {
			s.mu.Unlock()
			s.opMu.Unlock()
			return errors.New("backend is already running")
		}
		s.autoRestarts = 0
		s.healthyAt = time.Time{}
		s.mu.Unlock()
		err := s.startLocked(ctx, false)
		s.opMu.Unlock()
		return err
	}
}

func (s *Supervisor) startLocked(ctx context.Context, fromAutoRestart bool) error {
	s.mu.Lock()
	if s.cmd != nil || s.starting || s.state == StateHealthy {
		s.mu.Unlock()
		return errors.New("backend is already running")
	}
	s.mu.Unlock()

	report := manifest.Validate(s.cfg.Manifest, s.projectDir)
	if !report.Valid {
		return fmt.Errorf("manifest validation failed: %s", formatValidationIssues(report.Issues))
	}

	argv, err := manifest.ResolveCommand(s.cfg.Manifest.Backend)
	if err != nil {
		return fmt.Errorf("resolve backend command: %w", err)
	}
	if strings.EqualFold(strings.TrimSpace(s.cfg.Manifest.Backend.Runtime), "python") {
		base := strings.ToLower(strings.TrimSuffix(filepath.Base(argv[0]), filepath.Ext(argv[0])))
		if base == "python" || base == "python3" {
			if pyExe, ok := manifest.ResolvePythonExecutable(); ok && pyExe != "" {
				argv[0] = pyExe
			} else if base == "python3" {
				return errors.New("python executable not found; install Python 3 or set an explicit command path")
			}
		}
	}

	if s.dbPath != "" {
		if err := os.MkdirAll(filepath.Dir(s.dbPath), 0o750); err != nil {
			return fmt.Errorf("create database directory: %w", err)
		}
	}

	preferredPort := 0
	if s.cfg.Manifest.Ports != nil {
		preferredPort = s.cfg.Manifest.Ports.PreferredBackendPort
	}
	port, err := findAvailablePort(preferredPort)
	if err != nil {
		return fmt.Errorf("allocate loopback backend port: %w", err)
	}

	childEnv, secretValues := s.buildChildEnv(port)
	redactor := newSecretRedactor(secretValues)

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = s.backendCwd
	cmd.Env = childEnv
	configureCmd(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdoutPipe.Close()
		return fmt.Errorf("create stderr pipe: %w", err)
	}

	startCtx, cancelStart := context.WithCancel(ctx)
	defer cancelStart()

	backendURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	proxy, transport, err := s.buildReverseProxy(backendURL)
	if err != nil {
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		return fmt.Errorf("configure reverse proxy: %w", err)
	}

	now := time.Now().UTC()
	migrations := copyMigrations(report.Migrations)
	waitDone := make(chan struct{})

	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		transport.CloseIdleConnections()
		return err
	}
	s.gen++
	myGen := s.gen
	s.redactor = redactor
	s.state = StateStarting
	s.starting = true
	s.pid = 0
	s.port = port
	s.backendURL = backendURL
	s.migrations = migrations
	s.startedAt = &now
	s.lastError = ""
	s.exitCode = nil
	s.stopping = false
	s.waitDone = waitDone
	s.startCancel = cancelStart
	s.proxy = nil
	s.proxyTransport = transport
	s.appendLogLocked("system", fmt.Sprintf("starting backend on %s", backendURL))
	startingSnap := s.snapshotLocked(s.dbExists())
	s.mu.Unlock()
	s.emitChange(startingSnap)

	if err := cmd.Start(); err != nil {
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		transport.CloseIdleConnections()
		errMsg := redactor.redact(fmt.Sprintf("failed to start backend process: %v", err))
		var snap Status
		emit := false
		s.mu.Lock()
		if s.gen == myGen {
			s.starting = false
			s.port = 0
			s.backendURL = ""
			s.startedAt = nil
			s.lastError = errMsg
			s.waitDone = nil
			s.startCancel = nil
			s.proxyTransport = nil
			s.appendLogLocked("system", errMsg)
			if !fromAutoRestart {
				s.state = StateCrashed
				snap = s.snapshotLocked(s.dbExists())
				emit = true
			}
		}
		s.mu.Unlock()
		close(waitDone)
		if emit {
			s.emitChange(snap)
		}
		return errors.New(errMsg)
	}

	s.mu.Lock()
	s.cmd = cmd
	s.pid = cmd.Process.Pid
	s.mu.Unlock()

	var ioWG sync.WaitGroup
	ioWG.Add(2)
	go s.streamLogs("stdout", stdoutPipe, &ioWG)
	go s.streamLogs("stderr", stderrPipe, &ioWG)

	ioDone := make(chan struct{})
	go func() {
		ioWG.Wait()
		close(ioDone)
	}()

	go s.waitForExit(myGen, cmd, stdoutPipe, stderrPipe, ioDone, waitDone)

	healthErr := s.waitForHealth(startCtx, backendURL+s.healthPath, waitDone)
	if healthErr != nil {
		// Determine whether the child died on its own before we terminate it.
		exitedEarly := false
		select {
		case <-waitDone:
			exitedEarly = true
		default:
		}

		s.mu.Lock()
		if !exitedEarly {
			s.stopping = true
		}
		s.startCancel = nil
		s.mu.Unlock()

		if !exitedEarly {
			_ = killProcessTree(cmd, waitDone)
		}
		transport.CloseIdleConnections()

		finalErrMsg := s.formatStartupError(healthErr)

		var snap Status
		emit := false
		s.mu.Lock()
		if s.gen == myGen {
			s.starting = false
			s.cmd = nil
			s.pid = 0
			s.port = 0
			s.backendURL = ""
			s.proxy = nil
			s.proxyTransport = nil
			s.waitDone = nil
			s.stopping = false
			s.lastError = finalErrMsg
			s.appendLogLocked("system", finalErrMsg)
			if !fromAutoRestart {
				if exitedEarly || s.state == StateCrashed {
					s.state = StateCrashed
				} else {
					s.state = StateUnhealthy
				}
				snap = s.snapshotLocked(s.dbExists())
				emit = true
			}
		}
		s.mu.Unlock()
		if emit {
			s.emitChange(snap)
		}
		return errors.New(finalErrMsg)
	}

	earlyExit := false
	select {
	case <-waitDone:
		earlyExit = true
	default:
	}

	s.mu.Lock()
	if s.gen != myGen {
		s.starting = false
		s.startCancel = nil
		s.mu.Unlock()
		transport.CloseIdleConnections()
		return errors.New("backend start superseded")
	}
	if earlyExit || s.cmd == nil || s.state == StateCrashed {
		s.starting = false
		s.startCancel = nil
		s.cmd = nil
		s.pid = 0
		s.port = 0
		s.backendURL = ""
		s.proxy = nil
		s.proxyTransport = nil
		s.waitDone = nil
		s.mu.Unlock()
		transport.CloseIdleConnections()
		return s.earlyExitError()
	}
	s.starting = false
	s.startCancel = nil
	s.proxy = proxy
	s.state = StateHealthy
	s.healthyAt = time.Now()
	s.lastError = ""
	s.appendLogLocked("system", fmt.Sprintf("backend healthy on %s (pid %d)", backendURL, cmd.Process.Pid))
	healthySnap := s.snapshotLocked(s.dbExists())
	s.mu.Unlock()
	s.emitChange(healthySnap)
	return nil
}

// Restart stops the backend cleanly (preserving its database file), increments Restarts, and starts it again.
func (s *Supervisor) Restart(ctx context.Context) error {
	for {
		s.cancelAutoRestartAndWait()
		s.opMu.Lock()
		s.mu.Lock()
		if s.restartPending {
			s.mu.Unlock()
			s.opMu.Unlock()
			continue
		}
		s.mu.Unlock()

		if err := s.stopLocked(); err != nil {
			s.opMu.Unlock()
			return err
		}
		s.mu.Lock()
		s.restarts++
		s.autoRestarts = 0
		s.healthyAt = time.Time{}
		s.mu.Unlock()
		err := s.startLocked(ctx, false)
		s.opMu.Unlock()
		return err
	}
}

// Stop terminates the backend process tree cleanly and is safe to call repeatedly.
func (s *Supervisor) Stop() error {
	for {
		s.cancelAutoRestartAndWait()
		s.opMu.Lock()
		s.mu.Lock()
		pending := s.restartPending
		s.mu.Unlock()
		if pending {
			s.opMu.Unlock()
			continue
		}
		err := s.stopLocked()
		s.opMu.Unlock()
		return err
	}
}

func (s *Supervisor) cancelPendingAutoRestartAndWait() {
	for {
		s.mu.Lock()
		if !s.restartPending && s.restartDoneCh == nil {
			s.mu.Unlock()
			return
		}
		startCancel := s.startCancel
		restartCancel := s.restartCancel
		if s.restartStopCh != nil {
			close(s.restartStopCh)
			s.restartStopCh = nil
		}
		s.gen++
		doneCh := s.restartDoneCh
		s.mu.Unlock()

		if startCancel != nil {
			startCancel()
		}
		if restartCancel != nil {
			restartCancel()
		}
		if doneCh != nil {
			<-doneCh
		}
	}
}

func (s *Supervisor) cancelAutoRestartAndWait() {
	for {
		s.mu.Lock()
		startCancel := s.startCancel
		restartCancel := s.restartCancel
		if s.restartStopCh != nil {
			close(s.restartStopCh)
			s.restartStopCh = nil
		}
		if s.restartPending {
			s.gen++
		}
		doneCh := s.restartDoneCh
		s.mu.Unlock()

		if startCancel != nil {
			startCancel()
		}
		if restartCancel != nil {
			restartCancel()
		}
		if doneCh != nil {
			<-doneCh
			continue
		}
		return
	}
}

func (s *Supervisor) stopLocked() error {
	s.mu.Lock()
	cmd := s.cmd
	waitDone := s.waitDone
	transport := s.proxyTransport
	wasRunning := cmd != nil
	wasChanged := wasRunning || s.state != StateStopped || s.proxy != nil || s.port != 0 || s.lastError != ""
	s.stopping = true
	s.starting = false
	s.startCancel = nil
	s.restartCancel = nil
	s.proxy = nil
	s.mu.Unlock()

	if cmd != nil {
		_ = killProcessTree(cmd, waitDone)
	}
	if transport != nil {
		transport.CloseIdleConnections()
	}

	var snap Status
	emit := false
	s.mu.Lock()
	s.cmd = nil
	s.pid = 0
	s.port = 0
	s.backendURL = ""
	s.proxy = nil
	s.proxyTransport = nil
	s.waitDone = nil
	s.stopping = false
	if wasChanged {
		s.state = StateStopped
		s.lastError = ""
		if wasRunning {
			s.appendLogLocked("system", "backend stopped")
		}
		snap = s.snapshotLocked(s.dbExists())
		emit = true
	}
	s.mu.Unlock()

	if emit {
		s.emitChange(snap)
	}
	return nil
}

// Status returns a thread-safe snapshot of the backend status.
func (s *Supervisor) Status() Status {
	exists := s.dbExists()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(exists)
}

// Logs returns a thread-safe copy of the bounded log ring buffer.
func (s *Supervisor) Logs() []LogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]LogEntry, len(s.logs))
	copy(out, s.logs)
	return out
}

// ClearLogs empties the in-memory log buffer.
func (s *Supervisor) ClearLogs() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = make([]LogEntry, 0)
}

// MatchesAPIPath reports whether urlPath matches one of the declared API prefixes.
func (s *Supervisor) MatchesAPIPath(urlPath string) bool {
	if urlPath == "" {
		return false
	}
	clean := path.Clean(urlPath)
	if !strings.HasPrefix(clean, "/") {
		clean = "/" + clean
	}
	for _, prefix := range s.apiPrefixes {
		if prefix == "/" {
			return true
		}
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

// ProxyHandler returns an HTTP handler forwarding requests to the running backend.
func (s *Supervisor) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		state := s.state
		proxy := s.proxy
		s.mu.Unlock()

		if proxy == nil || state != StateHealthy {
			writeJSONError(w, http.StatusServiceUnavailable, "Backend is not running.")
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

func (s *Supervisor) waitForExit(
	myGen uint64,
	cmd *exec.Cmd,
	stdoutPipe io.ReadCloser,
	stderrPipe io.ReadCloser,
	ioDone <-chan struct{},
	waitDone chan struct{},
) {
	waitErr := cmd.Wait()

	// Ensure final output (e.g. crash tracebacks) is drained without hanging on orphaned grandchildren.
	select {
	case <-ioDone:
	case <-time.After(ioDrainTimeout):
		_ = stdoutPipe.Close()
		_ = stderrPipe.Close()
		select {
		case <-ioDone:
		case <-time.After(500 * time.Millisecond):
		}
	}

	var codePtr *int
	if cmd.ProcessState != nil {
		code := cmd.ProcessState.ExitCode()
		codePtr = &code
	}

	var (
		snap          Status
		transport     *http.Transport
		emit          bool
		restartGen    uint64
		restartStopCh chan struct{}
		restartDoneCh chan struct{}
		launchRestart bool
	)

	s.mu.Lock()
	if s.gen == myGen {
		s.exitCode = codePtr
		s.cmd = nil
		s.pid = 0
		s.port = 0
		s.backendURL = ""
		s.proxy = nil
		transport = s.proxyTransport
		s.proxyTransport = nil

		if s.stopping {
			if s.state != StateStopped {
				s.state = StateStopped
				snap = s.snapshotLocked(s.dbExists())
				emit = true
			}
		} else if s.starting {
			s.state = StateCrashed
			if s.lastError == "" {
				s.lastError = formatExitError(codePtr, waitErr, s.redactor)
			}
			s.appendLogLocked("system", s.lastError)
		} else if s.isOnFailureRestartEnabled() {
			if !s.healthyAt.IsZero() && time.Since(s.healthyAt) >= autoRestartResetWindow {
				s.autoRestarts = 0
			}
			if s.autoRestarts < MaxAutoRestarts {
				s.autoRestarts++
				s.restarts++
				attempt := s.autoRestarts
				s.state = StateStarting
				s.lastError = ""
				s.appendLogLocked("system", fmt.Sprintf("backend exited unexpectedly (%s); auto-restarting (attempt %d/%d)...", formatExitCodeDesc(codePtr), attempt, MaxAutoRestarts))
				restartStopCh = make(chan struct{})
				restartDoneCh = make(chan struct{})
				s.restartStopCh = restartStopCh
				s.restartDoneCh = restartDoneCh
				s.restartPending = true
				restartGen = myGen
				launchRestart = true
				snap = s.snapshotLocked(s.dbExists())
				emit = true
			} else {
				s.state = StateCrashed
				s.lastError = fmt.Sprintf("backend exited unexpectedly; auto-restart limit (%d) reached", MaxAutoRestarts)
				s.appendLogLocked("system", s.lastError)
				snap = s.snapshotLocked(s.dbExists())
				emit = true
			}
		} else {
			s.state = StateCrashed
			if s.lastError == "" {
				s.lastError = formatExitError(codePtr, waitErr, s.redactor)
			}
			s.appendLogLocked("system", s.lastError)
			snap = s.snapshotLocked(s.dbExists())
			emit = true
		}
	}
	close(waitDone)
	s.mu.Unlock()

	if transport != nil {
		transport.CloseIdleConnections()
	}
	if launchRestart {
		go s.runAutoRestart(restartGen, restartStopCh, restartDoneCh)
	}
	if emit {
		s.emitChange(snap)
	}
}

func (s *Supervisor) isOnFailureRestartEnabled() bool {
	if s.cfg.Manifest == nil || s.cfg.Manifest.Backend == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(s.cfg.Manifest.Backend.RestartPolicy), "on-failure")
}

func (s *Supervisor) clearRestartLocked(doneCh chan struct{}) {
	if s.restartDoneCh == doneCh {
		s.restartPending = false
		s.restartDoneCh = nil
		s.restartStopCh = nil
	}
}

func (s *Supervisor) runAutoRestart(expectedGen uint64, stopCh <-chan struct{}, doneCh chan struct{}) {
	defer close(doneCh)

	for {
		timer := time.NewTimer(autoRestartDelay)
		select {
		case <-stopCh:
			timer.Stop()
			s.mu.Lock()
			s.clearRestartLocked(doneCh)
			s.mu.Unlock()
			return
		case <-timer.C:
		}

		s.opMu.Lock()
		s.mu.Lock()
		canceled := s.gen != expectedGen || s.stopping
		if !canceled {
			select {
			case <-stopCh:
				canceled = true
			default:
			}
		}
		if canceled {
			s.clearRestartLocked(doneCh)
			s.mu.Unlock()
			s.opMu.Unlock()
			return
		}

		restartCtx, cancelRestart := context.WithCancel(context.Background())
		s.restartCancel = cancelRestart
		s.mu.Unlock()

		err := s.startLocked(restartCtx, true)
		cancelRestart()

		if err == nil {
			s.mu.Lock()
			s.restartCancel = nil
			s.clearRestartLocked(doneCh)
			s.mu.Unlock()
			s.opMu.Unlock()
			return
		}

		s.mu.Lock()
		s.restartCancel = nil
		stopped := s.stopping
		if !stopped {
			select {
			case <-stopCh:
				stopped = true
			default:
			}
		}
		if stopped {
			s.clearRestartLocked(doneCh)
			s.mu.Unlock()
			s.opMu.Unlock()
			return
		}

		expectedGen = s.gen
		if s.autoRestarts < MaxAutoRestarts {
			s.autoRestarts++
			s.restarts++
			attempt := s.autoRestarts
			s.state = StateStarting
			s.lastError = ""
			s.appendLogLocked("system", fmt.Sprintf("backend restart failed (%v); auto-restarting (attempt %d/%d)...", err, attempt, MaxAutoRestarts))
			snap := s.snapshotLocked(s.dbExists())
			s.mu.Unlock()
			s.opMu.Unlock()
			s.emitChange(snap)
			continue
		}

		s.state = StateCrashed
		s.lastError = fmt.Sprintf("backend exited unexpectedly; auto-restart limit (%d) reached", MaxAutoRestarts)
		s.appendLogLocked("system", s.lastError)
		s.clearRestartLocked(doneCh)
		snap := s.snapshotLocked(s.dbExists())
		s.mu.Unlock()
		s.opMu.Unlock()
		s.emitChange(snap)
		return
	}
}

func formatExitCodeDesc(codePtr *int) string {
	if codePtr != nil {
		return fmt.Sprintf("code %d", *codePtr)
	}
	return "unexpected exit"
}

func formatExitError(codePtr *int, waitErr error, redactor secretRedactor) string {
	if codePtr != nil {
		return fmt.Sprintf("backend process exited unexpectedly (exit code %d)", *codePtr)
	}
	if waitErr != nil {
		return redactor.redact(fmt.Sprintf("backend process exited unexpectedly: %v", waitErr))
	}
	return "backend process exited unexpectedly"
}

func (s *Supervisor) streamLogs(stream string, r io.Reader, wg *sync.WaitGroup) {
	defer wg.Done()
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, maxScannerLineBytes)
	scanner.Buffer(buf, maxScannerLineBytes)
	for scanner.Scan() {
		line := scanner.Text()
		s.mu.Lock()
		s.appendLogLocked(stream, line)
		s.mu.Unlock()
	}
	if err := scanner.Err(); err != nil {
		s.mu.Lock()
		if errors.Is(err, bufio.ErrTooLong) {
			s.appendLogLocked("system", fmt.Sprintf("%s log line exceeded %d bytes; stream reader stopped", stream, maxScannerLineBytes))
		} else {
			s.appendLogLocked("system", fmt.Sprintf("%s log reader error: %v", stream, err))
		}
		s.mu.Unlock()
	}
}

func (s *Supervisor) waitForHealth(ctx context.Context, healthURL string, waitDone <-chan struct{}) error {
	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		DialContext: (&net.Dialer{
			Timeout: 1 * time.Second,
		}).DialContext,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   1 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	deadline := time.Now().Add(s.healthTimeout)
	var lastProbeErr error

	check := func() bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			lastProbeErr = err
			return false
		}
		resp, err := client.Do(req)
		if err != nil {
			lastProbeErr = err
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			return true
		}
		lastProbeErr = fmt.Errorf("health check %s returned HTTP %d", healthURL, resp.StatusCode)
		return false
	}

	ticker := time.NewTicker(healthPollInterval)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("backend startup canceled: %w", err)
		}
		select {
		case <-waitDone:
			return s.earlyExitError()
		default:
		}

		if check() {
			return nil
		}

		if time.Now().After(deadline) {
			if lastProbeErr != nil {
				return fmt.Errorf("backend health check timed out after %s: %w", s.healthTimeout, lastProbeErr)
			}
			return fmt.Errorf("backend health check timed out after %s at %s", s.healthTimeout, healthURL)
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("backend startup canceled: %w", ctx.Err())
		case <-waitDone:
			return s.earlyExitError()
		case <-ticker.C:
		}
	}
}

func (s *Supervisor) earlyExitError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exitCode != nil {
		return fmt.Errorf("backend exited before becoming healthy (exit code %d)", *s.exitCode)
	}
	return errors.New("backend exited before becoming healthy")
}

func (s *Supervisor) formatStartupError(baseErr error) string {
	s.mu.Lock()
	msg := s.redactor.redact(baseErr.Error())
	const maxTail = 8
	start := len(s.logs) - maxTail
	if start < 0 {
		start = 0
	}
	tail := make([]string, 0, len(s.logs)-start)
	for _, entry := range s.logs[start:] {
		tail = append(tail, fmt.Sprintf("[%s] %s", entry.Stream, entry.Line))
	}
	s.mu.Unlock()

	if len(tail) == 0 {
		return msg
	}
	return msg + "\nRecent logs:\n" + strings.Join(tail, "\n")
}

func (s *Supervisor) buildChildEnv(port int) ([]string, []string) {
	caseInsensitive := goruntime.GOOS == "windows"
	entries := make([]string, 0, len(safeInheritedEnvVars)+len(s.cfg.Manifest.Backend.EnvKeys)+8)
	index := make(map[string]int, 32)

	set := func(k, v string) {
		if k == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, '\x00') {
			return
		}
		norm := k
		if caseInsensitive {
			norm = strings.ToUpper(k)
		}
		kv := k + "=" + v
		if idx, exists := index[norm]; exists {
			entries[idx] = kv
			return
		}
		index[norm] = len(entries)
		entries = append(entries, kv)
	}

	for _, key := range safeInheritedEnvVars {
		if val, ok := os.LookupEnv(key); ok {
			set(key, val)
		}
	}
	set("PYTHONUNBUFFERED", "1")

	secrets := make([]string, 0, len(s.cfg.Manifest.Backend.EnvKeys))
	for _, rawKey := range s.cfg.Manifest.Backend.EnvKeys {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		var (
			val string
			ok  bool
		)
		if v, exists := s.envCopy[key]; exists {
			val, ok = v, true
		} else if v, exists := os.LookupEnv(key); exists {
			val, ok = v, true
		}
		if ok {
			set(key, val)
			if len(val) >= minRedactLength {
				secrets = append(secrets, val)
			}
		}
	}

	set("PORT", strconv.Itoa(port))
	set("HOST", "127.0.0.1")
	set("POCKETDEPLOY_MANAGED", "1")

	if s.dbPath != "" {
		set("DATABASE_PATH", s.dbPath)
		set("DATABASE_URL", "file:"+filepath.ToSlash(s.dbPath))
	}
	if s.migrationsDir != "" {
		set("MIGRATIONS_DIR", s.migrationsDir)
	}

	return entries, secrets
}

func (s *Supervisor) buildReverseProxy(backendURL string) (*httputil.ReverseProxy, *http.Transport, error) {
	target, err := url.Parse(backendURL)
	if err != nil {
		return nil, nil, err
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          32,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: 100 * time.Millisecond,
		Director: func(req *http.Request) {
			origHost := req.Host
			req.URL.Scheme = target.Scheme
			req.URL.Host = target.Host
			req.Host = target.Host
			if origHost != "" {
				req.Header.Set("X-Forwarded-Host", origHost)
			}
			req.Header.Set("X-Forwarded-Proto", "http")
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.mu.Lock()
			msg := s.redactor.redact(err.Error())
			s.mu.Unlock()
			writeJSONError(w, http.StatusBadGateway, "Backend proxy request failed: "+msg)
		},
	}
	return proxy, transport, nil
}

func (s *Supervisor) appendLogLocked(stream, line string) {
	entry := LogEntry{
		Time:   time.Now().UTC(),
		Stream: stream,
		Line:   s.redactor.redact(line),
	}
	if len(s.logs) >= s.maxLogLines {
		copy(s.logs, s.logs[1:])
		s.logs[len(s.logs)-1] = entry
		return
	}
	s.logs = append(s.logs, entry)
}

func (s *Supervisor) snapshotLocked(dbExists bool) Status {
	prefixes := make([]string, len(s.apiPrefixes))
	copy(prefixes, s.apiPrefixes)

	migs := copyMigrations(s.migrations)

	var startedAt *time.Time
	if s.startedAt != nil {
		t := *s.startedAt
		startedAt = &t
	}
	var exitCode *int
	if s.exitCode != nil {
		c := *s.exitCode
		exitCode = &c
	}

	return Status{
		State:        s.state,
		PID:          s.pid,
		Port:         s.port,
		BackendURL:   s.backendURL,
		APIPrefixes:  prefixes,
		DBPath:       s.dbPath,
		DBExists:     dbExists,
		Migrations:   migs,
		StartedAt:    startedAt,
		Restarts:     s.restarts,
		AutoRestarts: s.autoRestarts,
		LastError:    s.lastError,
		ExitCode:     exitCode,
	}
}

func (s *Supervisor) emitChange(snap Status) {
	if s.onChange != nil {
		s.onChange(snap)
	}
}

func (s *Supervisor) dbExists() bool {
	if s.dbPath == "" {
		return false
	}
	info, err := os.Stat(s.dbPath)
	return err == nil && !info.IsDir()
}

func findAvailablePort(preferred int) (int, error) {
	if preferred >= 1024 && preferred <= 65535 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferred))
		if err == nil {
			port := ln.Addr().(*net.TCPAddr).Port
			_ = ln.Close()
			return port, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func normalizePrefixes(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		p = path.Clean(p)
		if p != "/" {
			p = strings.TrimRight(p, "/")
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func copyMigrations(src []manifest.MigrationFile) []manifest.MigrationFile {
	out := make([]manifest.MigrationFile, len(src))
	copy(out, src)
	return out
}

func resolveSafePath(raw string, allowedRoots ...string) (string, error) {
	cleaned := filepath.Clean(raw)
	var candidate string
	if filepath.IsAbs(cleaned) {
		candidate = cleaned
	} else {
		candidate = filepath.Join(allowedRoots[0], cleaned)
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	for _, root := range allowedRoots {
		if root == "" {
			continue
		}
		if isPathWithin(root, abs) {
			return abs, nil
		}
	}
	return "", fmt.Errorf("path %q escapes allowed project/data directory", raw)
}

func isPathWithin(root, target string) bool {
	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func formatValidationIssues(issues []manifest.ValidationIssue) string {
	parts := make([]string, 0, len(issues))
	for _, issue := range issues {
		if issue.Severity != "error" {
			continue
		}
		if issue.Field != "" {
			parts = append(parts, issue.Field+": "+issue.Message)
		} else {
			parts = append(parts, issue.Message)
		}
	}
	if len(parts) == 0 {
		return "unknown validation error"
	}
	return strings.Join(parts, "; ")
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
