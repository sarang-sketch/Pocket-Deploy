package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/manifest"
	"pocketdeploy/internal/runtime"
)

const defaultRuntimeStartTimeout = 30 * time.Second

type runtimeView struct {
	ManifestName    string                    `json:"manifestName"`
	ProjectDir      string                    `json:"projectDir"`
	HasBackend      bool                      `json:"hasBackend"`
	Command         []string                  `json:"command"`
	Validation      manifest.ValidationReport `json:"validation"`
	Status          runtime.Status            `json:"status"`
	RequiredEnvKeys []string                  `json:"requiredEnvKeys"`
	EnvKeysSet      []string                  `json:"envKeysSet"`
}

type runtimeSnapshot struct {
	m          *manifest.Manifest
	projectDir string
	sup        *runtime.Supervisor
	envKeysSet []string
	lanIP      string
}

func filterDeclaredEnv(m *manifest.Manifest, raw map[string]string) (map[string]string, []string) {
	filtered := make(map[string]string)
	if m == nil || m.Backend == nil || len(m.Backend.EnvKeys) == 0 || len(raw) == 0 {
		return filtered, []string{}
	}
	allowed := make(map[string]struct{}, len(m.Backend.EnvKeys))
	for _, k := range m.Backend.EnvKeys {
		k = strings.TrimSpace(k)
		if k != "" {
			allowed[k] = struct{}{}
		}
	}
	keysSet := make([]string, 0, len(allowed))
	for k, v := range raw {
		if _, ok := allowed[k]; !ok {
			continue
		}
		filtered[k] = v
		if strings.TrimSpace(v) != "" {
			keysSet = append(keysSet, k)
		}
	}
	sort.Strings(keysSet)
	return filtered, keysSet
}

func runtimeStartTimeout(m *manifest.Manifest) time.Duration {
	timeout := defaultRuntimeStartTimeout
	if m != nil && m.Backend != nil && m.Backend.HealthTimeoutSec > 0 {
		candidate := time.Duration(m.Backend.HealthTimeoutSec)*time.Second + 5*time.Second
		if candidate > timeout {
			timeout = candidate
		}
	}
	return timeout
}

func (s *Server) newSupervisor(m *manifest.Manifest, projectDir string, filteredEnv map[string]string) (*runtime.Supervisor, error) {
	return runtime.New(runtime.Config{
		Manifest:   m,
		ProjectDir: projectDir,
		Env:        filteredEnv,
		OnChange: func(_ runtime.Status) {
			s.mu.Lock()
			if !s.closed {
				s.revision++
			}
			s.mu.Unlock()
		},
	})
}

func formatManifestErrors(issues []manifest.ValidationIssue) string {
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
		return "manifest validation failed"
	}
	return strings.Join(parts, "; ")
}

func (s *Server) buildRuntimeView(snap *runtimeSnapshot) *runtimeView {
	if snap == nil || snap.m == nil {
		return nil
	}
	valReport := manifest.Validate(snap.m, snap.projectDir)
	if valReport.GoogleProfile != nil {
		configured := make(map[string]struct{}, len(snap.envKeysSet))
		for _, k := range snap.envKeysSet {
			configured[k] = struct{}{}
		}
		envLookup := func(key string) (string, bool) {
			if _, ok := configured[key]; ok {
				return "configured", true
			}
			return os.LookupEnv(key)
		}
		gp := manifest.ValidateGoogleProfile(snap.m, snap.projectDir, snap.lanIP, envLookup)
		valReport.GoogleProfile = &gp
		if valReport.AuthProvider == "google-oauth" || valReport.AuthProvider == "firebase-auth" {
			valReport.AuthConfigured = gp.Configured
		}
	}

	cmd := []string{}
	if snap.m.Backend != nil {
		if resolved, err := manifest.ResolveCommand(snap.m.Backend); err == nil {
			cmd = resolved
		}
	}

	var status runtime.Status
	if snap.sup != nil {
		status = snap.sup.Status()
	} else {
		prefixes := []string{}
		if snap.m.Backend != nil && len(snap.m.Backend.APIPrefixes) > 0 {
			prefixes = slices.Clone(snap.m.Backend.APIPrefixes)
		}
		migs := valReport.Migrations
		if migs == nil {
			migs = []manifest.MigrationFile{}
		}
		var dbPath string
		var dbExists bool
		if snap.m.Database != nil && snap.m.Database.Type == "sqlite" && strings.TrimSpace(snap.m.Database.Path) != "" && snap.projectDir != "" {
			rel := filepath.FromSlash(strings.ReplaceAll(snap.m.Database.Path, "\\", "/"))
			absDB := filepath.Clean(filepath.Join(snap.projectDir, rel))
			if relCheck, err := filepath.Rel(snap.projectDir, absDB); err == nil && relCheck != ".." && !strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
				dbPath = absDB
				if _, err := os.Stat(absDB); err == nil {
					dbExists = true
				}
			}
		}
		status = runtime.Status{
			State:       runtime.StateStopped,
			APIPrefixes: prefixes,
			DBPath:      dbPath,
			DBExists:    dbExists,
			Migrations:  migs,
		}
	}

	reqKeys := valReport.RequiredEnvKeys
	if reqKeys == nil {
		reqKeys = []string{}
	}
	envSet := slices.Clone(snap.envKeysSet)
	if envSet == nil {
		envSet = []string{}
	}

	return &runtimeView{
		ManifestName:    snap.m.Name,
		ProjectDir:      snap.projectDir,
		HasBackend:      snap.m.Backend != nil,
		Command:         cmd,
		Validation:      valReport,
		Status:          status,
		RequiredEnvKeys: reqKeys,
		EnvKeysSet:      envSet,
	}
}

// AttachManifest attaches a validated manifest to the active workspace project
// and optionally starts its managed backend subprocess using only declared env keys.
func (s *Server) AttachManifest(m *manifest.Manifest, projectDir string, autoStart bool, env map[string]string) error {
	if m == nil {
		return errors.New("manifest is required")
	}
	absDir := ""
	if strings.TrimSpace(projectDir) != "" {
		var err error
		absDir, err = filepath.Abs(filepath.Clean(projectDir))
		if err != nil {
			return fmt.Errorf("resolve project directory: %w", err)
		}
	}

	report := manifest.Validate(m, absDir)
	if !report.Valid {
		return fmt.Errorf("manifest validation failed: %s", formatManifestErrors(report.Issues))
	}

	filteredEnv, keysSet := filterDeclaredEnv(m, env)
	defer clear(filteredEnv)

	var sup *runtime.Supervisor
	if m.Backend != nil && autoStart {
		var err error
		sup, err = s.newSupervisor(m, absDir, filteredEnv)
		clear(filteredEnv)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), defaultRuntimeStartTimeout)
		err = sup.Start(ctx)
		cancel()
		if err != nil {
			_ = sup.Stop()
			return err
		}
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if sup != nil {
			_ = sup.Stop()
		}
		return http.ErrServerClosed
	}
	cur := s.current()
	if cur == nil {
		s.mu.Unlock()
		if sup != nil {
			_ = sup.Stop()
		}
		return errors.New("no active workspace project")
	}
	oldSup := cur.runtimeSup
	cur.manifest = m
	cur.projectDir = absDir
	cur.envKeysSet = keysSet
	cur.runtimeSup = sup
	s.revision++
	s.mu.Unlock()

	if oldSup != nil && oldSup != sup {
		_ = oldSup.Stop()
	}
	return nil
}

func (s *Server) startRuntime(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	var req struct {
		Approved              bool              `json:"approved"`
		AllowUnconfiguredAuth bool              `json:"allowUnconfiguredAuth"`
		Env                   map[string]string `json:"env"`
	}
	if err := readJSON(w, r, &req); err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Approved {
		clear(req.Env)
		problem(w, http.StatusBadRequest, "Explicit approval is required before starting a backend command.")
		return
	}

	revision := r.Header.Get("X-PocketDeploy-Revision")
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		clear(req.Env)
		problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		return
	}
	if s.changed(revision) {
		s.mu.Unlock()
		clear(req.Env)
		problem(w, http.StatusConflict, errChanged.Error())
		return
	}
	cur := s.current()
	if cur == nil || cur.manifest == nil {
		s.mu.Unlock()
		clear(req.Env)
		problem(w, http.StatusBadRequest, "No manifest is attached to this project.")
		return
	}
	if cur.manifest.Backend == nil {
		s.mu.Unlock()
		clear(req.Env)
		problem(w, http.StatusBadRequest, "This manifest does not declare a backend command.")
		return
	}
	m, projectDir, existingSup, existingKeysSet := cur.manifest, cur.projectDir, cur.runtimeSup, slices.Clone(cur.envKeysSet)
	lanIP := ""
	if s.active != nil && !s.active.localOnly {
		lanIP = s.active.lanIP
	}
	s.mu.Unlock()

	filteredEnv, keysSet := filterDeclaredEnv(m, req.Env)
	clear(req.Env)
	defer clear(filteredEnv)

	effectiveKeysSet := keysSet
	if existingSup != nil && len(filteredEnv) == 0 {
		effectiveKeysSet = existingKeysSet
	}

	report := manifest.Validate(m, projectDir)
	if report.GoogleProfile != nil && (len(effectiveKeysSet) > 0 || lanIP != "") {
		configured := make(map[string]struct{}, len(effectiveKeysSet))
		for _, k := range effectiveKeysSet {
			configured[k] = struct{}{}
		}
		envLookup := func(key string) (string, bool) {
			if _, ok := configured[key]; ok {
				return "configured", true
			}
			return os.LookupEnv(key)
		}
		gp := manifest.ValidateGoogleProfile(m, projectDir, lanIP, envLookup)
		report.GoogleProfile = &gp
		if report.AuthProvider == "google-oauth" || report.AuthProvider == "firebase-auth" {
			report.AuthConfigured = gp.Configured
		}
	}
	authRequested := report.AuthProvider == "google-oauth" || report.AuthProvider == "firebase-auth"
	if authRequested && report.GoogleProfile != nil && report.GoogleProfile.Enabled && !report.AuthConfigured && !req.AllowUnconfiguredAuth {
		problem(w, http.StatusBadRequest, "Google sign-in is not configured yet (missing env keys or origins). Configure the keys above or enable local-only fallback to start without Google sign-in.")
		return
	}

	var (
		sup      *runtime.Supervisor
		created  bool
		toStop   *runtime.Supervisor
		hasEnvIn = len(filteredEnv) > 0
	)
	if existingSup != nil && !hasEnvIn {
		sup = existingSup
		if sup.Status().State != runtime.StateHealthy {
			_ = sup.Stop()
		}
	} else {
		var err error
		sup, err = s.newSupervisor(m, projectDir, filteredEnv)
		clear(filteredEnv)
		if err != nil {
			problem(w, http.StatusBadRequest, err.Error())
			return
		}
		created = true
		toStop = existingSup
	}

	if toStop != nil {
		_ = toStop.Stop()
	}

	ctx, cancel := context.WithTimeout(r.Context(), runtimeStartTimeout(m))
	startErr := sup.Start(ctx)
	cancel()

	s.mu.Lock()
	if s.closed || s.current() != cur || cur.manifest != m {
		closed := s.closed
		s.mu.Unlock()
		if created {
			_ = sup.Stop()
		}
		if closed {
			problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		} else {
			problem(w, http.StatusConflict, errChanged.Error())
		}
		return
	}
	if created {
		cur.runtimeSup = sup
		cur.envKeysSet = keysSet
	} else {
		cur.runtimeSup = sup
	}
	s.revision++
	s.mu.Unlock()

	if startErr != nil {
		jsonReply(w, http.StatusInternalServerError, map[string]any{
			"error": startErr.Error(),
			"logs":  sup.Logs(),
		})
		return
	}
	s.state(w, r)
}

func (s *Server) restartRuntime(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	revision := r.Header.Get("X-PocketDeploy-Revision")
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		return
	}
	if s.changed(revision) {
		s.mu.Unlock()
		problem(w, http.StatusConflict, errChanged.Error())
		return
	}
	cur := s.current()
	if cur == nil || cur.runtimeSup == nil {
		s.mu.Unlock()
		problem(w, http.StatusBadRequest, "No backend runtime has been started for this project.")
		return
	}
	m, sup := cur.manifest, cur.runtimeSup
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), runtimeStartTimeout(m))
	err := sup.Restart(ctx)
	cancel()

	s.mu.Lock()
	if !s.closed {
		s.revision++
	}
	s.mu.Unlock()

	if err != nil {
		jsonReply(w, http.StatusInternalServerError, map[string]any{
			"error": err.Error(),
			"logs":  sup.Logs(),
		})
		return
	}
	s.state(w, r)
}

func (s *Server) stopRuntime(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	revision := r.Header.Get("X-PocketDeploy-Revision")
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		return
	}
	if s.changed(revision) {
		s.mu.Unlock()
		problem(w, http.StatusConflict, errChanged.Error())
		return
	}
	cur := s.current()
	if cur == nil || cur.manifest == nil {
		s.mu.Unlock()
		problem(w, http.StatusBadRequest, "No manifest is attached to this project.")
		return
	}
	sup := cur.runtimeSup
	s.mu.Unlock()

	if sup != nil {
		_ = sup.Stop()
	}

	s.mu.Lock()
	if !s.closed {
		s.revision++
	}
	s.mu.Unlock()
	s.state(w, r)
}

func (s *Server) runtimeLogs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var sup *runtime.Supervisor
	if cur := s.current(); cur != nil {
		sup = cur.runtimeSup
	}
	s.mu.Unlock()

	logs := []runtime.LogEntry{}
	if sup != nil {
		logs = sup.Logs()
	}
	jsonReply(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) clearRuntimeLogs(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	s.mu.Lock()
	var sup *runtime.Supervisor
	if cur := s.current(); cur != nil {
		sup = cur.runtimeSup
	}
	s.mu.Unlock()

	if sup != nil {
		sup.ClearLogs()
	}
	jsonReply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) mergeData(w http.ResponseWriter, r *http.Request) {
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ != "application/json" {
		problem(w, http.StatusBadRequest, "expected JSON")
		return
	}
	const maxMergeBody = int64(bundle.MaxDataBackupBytes)*2 + (64 << 10)
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMergeBody))
	d.DisallowUnknownFields()
	d.UseNumber()

	var req struct {
		Local    *bundle.DataBackup `json:"local"`
		Incoming *bundle.DataBackup `json:"incoming"`
	}
	err := d.Decode(&req)
	if err == nil {
		if trailErr := d.Decode(new(any)); trailErr != io.EOF {
			if trailErr == nil {
				err = errors.New("unexpected trailing JSON")
			} else {
				err = trailErr
			}
		}
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			problem(w, http.StatusRequestEntityTooLarge, "Each backup must be 16 MiB or smaller.")
			return
		}
		problem(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := bundle.MergeBackups(req.Local, req.Incoming)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	jsonReply(w, http.StatusOK, res)
}
