package web

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/manifest"
	pdrt "pocketdeploy/internal/runtime"
)

type workspaceTestState struct {
	fullState
	ActiveProjectID string             `json:"activeProjectId"`
	Workspace       []workspaceSummary `json:"workspace"`
	Runtime         *runtimeView       `json:"runtime"`
}

func startServerForTest(t *testing.T, initial *bundle.Project) (*Server, string) {
	t.Helper()
	s, err := New("test", 0, initial)
	if err != nil {
		t.Fatal(err)
	}
	s.listNetworks = func() []network { return []network{{"Test", "127.0.0.1"}} }
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	t.Cleanup(func() {
		s.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return s, s.host.url
}

func copyDirFiltered(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() && (name == "__pycache__" || name == ".pocketdeploy-data") {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copy fixture %s -> %s: %v", src, dst, err)
	}
}

func findWorkspaceEntry(ws []workspaceSummary, id string) (workspaceSummary, bool) {
	for _, entry := range ws {
		if entry.ID == id {
			return entry, true
		}
	}
	return workspaceSummary{}, false
}

func TestWorkspaceMultiProjectIsolation(t *testing.T) {
	projA, err := bundle.Load("alpha.html", []byte("<h1>Alpha v1</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	projB, err := bundle.Load("beta.html", []byte("<h1>Beta</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	projC, err := bundle.Load("gamma.html", []byte("<h1>Gamma</h1>"))
	if err != nil {
		t.Fatal(err)
	}

	s, host := startServerForTest(t, projA)
	desktop, guest := browser(), browser()

	idB, err := s.AddProject(projB)
	if err != nil {
		t.Fatal(err)
	}
	idC, err := s.AddProject(projC)
	if err != nil {
		t.Fatal(err)
	}
	if idB == "" || idC == "" || idB == idC {
		t.Fatalf("expected distinct workspace IDs, got %q and %q", idB, idC)
	}

	var state workspaceTestState
	get(t, desktop, host+"/api/state", 200, &state)
	if state.ActiveProjectID != "p1" || len(state.Workspace) != 3 || state.Project.Name != "alpha" {
		t.Fatalf("expected AddProject to keep p1 active with 3 entries, got active=%s len=%d name=%s",
			state.ActiveProjectID, len(state.Workspace), state.Project.Name)
	}

	// Add a 4th site via POST /api/workspace/add (selects newly added project).
	addReq := requestUpload(host, "workspace/add", uploadPart{"file", "delta.html", "<h1>Delta</h1>"})
	exchange(t, desktop, addReq, 200, &state)
	idD := state.ActiveProjectID
	if len(state.Workspace) != 4 || state.Project.Name != "delta" || idD == "p1" {
		t.Fatalf("expected workspace/add to append and select delta, got active=%s len=%d name=%s",
			idD, len(state.Workspace), state.Project.Name)
	}

	// Add a 5th site via POST /api/workspace/add-folder.
	addFolderReq := requestUpload(host, "workspace/add-folder",
		folderFile("epsilon/index.html", "<h1>Epsilon</h1>"),
		folderFile("epsilon/style.css", "body{color:black}"),
	)
	exchange(t, desktop, addFolderReq, 200, &state)
	idE := state.ActiveProjectID
	if len(state.Workspace) != 5 || state.Project.Name != "epsilon" {
		t.Fatalf("expected workspace/add-folder to append and select epsilon, got active=%s len=%d name=%s",
			idE, len(state.Workspace), state.Project.Name)
	}

	// Select p1, enable SPA, share solo, leave a note, and update to build 2 (creating previousBuild).
	exchange(t, desktop, post(host+"/api/workspace/select", `{"id":"p1"}`), 200, &state)
	if state.ActiveProjectID != "p1" || state.Project.Name != "alpha" {
		t.Fatalf("expected p1 active, got %s (%s)", state.ActiveProjectID, state.Project.Name)
	}
	exchange(t, desktop, post(host+"/api/settings", `{"spa":true}`), 200, &state)
	exchange(t, desktop, post(host+"/api/solo", "{}"), 200, &state)
	shareLink := state.Sharing.URL
	shareBase, _, _ := strings.Cut(shareLink, "/join/")
	get(t, guest, shareLink, 200, nil)
	exchange(t, guest, post(shareBase+"/_pd/notes", `{"message":"Alpha note","width":360,"height":640}`), 200, nil)

	// Switching to another project retires the active share link.
	exchange(t, desktop, post(host+"/api/workspace/select", `{"id":"`+idB+`"}`), 200, &state)
	if state.ActiveProjectID != idB || state.Sharing != nil || len(state.Notes) != 0 || state.Project.SPA || state.Project.Build != 1 {
		t.Fatalf("expected isolated beta state with retired share, got %+v", state)
	}
	if resp, err := guest.Get(shareLink); err == nil {
		resp.Body.Close()
		t.Fatal("switching workspace projects left previous share link active")
	}
	if entryA, ok := findWorkspaceEntry(state.Workspace, "p1"); !ok || entryA.OpenNotes != 1 || entryA.TotalNotes != 1 {
		t.Fatalf("expected p1 summary to retain 1 open note, got %+v", entryA)
	}

	// Return to p1, verify note + SPA preserved, then update build so compare view exists.
	exchange(t, desktop, post(host+"/api/workspace/select", `{"id":"p1"}`), 200, &state)
	if len(state.Notes) != 1 || state.Notes[0].Message != "Alpha note" || !state.Project.SPA {
		t.Fatalf("p1 lost its notes or SPA flag across switch: %+v", state)
	}
	upd := requestFile(host, "alpha-v2.html", "<h1>Alpha v2</h1>")
	upd.URL.RawQuery = "keep=1"
	exchange(t, desktop, upd, 200, &state)
	if state.Project.Build != 2 || state.PreviousBuild == nil {
		t.Fatalf("expected p1 build 2 with previousBuild, got build=%d prev=%v", state.Project.Build, state.PreviousBuild)
	}
	alphaPrevURL := state.PreviousBuild.Preview

	// Switching to beta and back keeps p1's build 2, compare view, SPA, and note intact.
	exchange(t, desktop, post(host+"/api/workspace/select", `{"id":"`+idB+`"}`), 200, &state)
	betaPreview := state.Preview
	if state.Project.Build != 1 || state.PreviousBuild != nil {
		t.Fatalf("p1 build history leaked into beta: build=%d prev=%v", state.Project.Build, state.PreviousBuild)
	}
	// Removing a non-active project (idC) closes its listener while keeping beta's active share running.
	exchange(t, desktop, post(host+"/api/solo", "{}"), 200, &state)
	betaShare := state.Sharing.URL
	exchange(t, desktop, post(host+"/api/workspace/remove", `{"id":"`+idC+`"}`), 200, &state)
	if len(state.Workspace) != 4 || state.Sharing == nil || state.Sharing.URL != betaShare {
		t.Fatalf("removing non-active project disrupted active share: len=%d sharing=%v", len(state.Workspace), state.Sharing)
	}

	// Select p1 and confirm previousBuild still serves Alpha v1.
	exchange(t, desktop, post(host+"/api/workspace/select", `{"id":"p1"}`), 200, &state)
	if got := string(get(t, desktop, alphaPrevURL, 200, nil)); got != "<h1>Alpha v1</h1>" {
		t.Fatalf("p1 previous build lost after workspace switches: %q", got)
	}
	if state.Project.Build != 2 || !state.Project.SPA || len(state.Notes) != 1 {
		t.Fatalf("p1 state corrupted after switching: %+v", state)
	}

	// Removing active p1 closes its preview + previousBuild listeners and switches to another project.
	p1Preview := state.Preview
	exchange(t, desktop, post(host+"/api/workspace/remove", `{"id":"p1"}`), 200, &state)
	for _, closedURL := range []string{p1Preview, alphaPrevURL} {
		if resp, err := desktop.Get(closedURL); err == nil {
			resp.Body.Close()
			t.Fatalf("removed project listener still reachable: %s", closedURL)
		}
	}

	// Remove down to the last project and confirm removing the final entry restores the sample.
	for _, id := range []string{idD, idE} {
		exchange(t, desktop, post(host+"/api/workspace/remove", `{"id":"`+id+`"}`), 200, &state)
	}
	if len(state.Workspace) != 1 || state.ActiveProjectID != idB {
		t.Fatalf("expected only beta remaining, got %+v", state.Workspace)
	}
	exchange(t, desktop, post(host+"/api/workspace/remove", `{"id":"`+idB+`"}`), 200, &state)
	if len(state.Workspace) != 1 || !state.Project.Sample || state.Project.Name != "Weekend vote" {
		t.Fatalf("removing last project did not restore sample: active=%s name=%s sample=%v",
			state.ActiveProjectID, state.Project.Name, state.Project.Sample)
	}
	if resp, err := desktop.Get(betaPreview); err == nil {
		resp.Body.Close()
		t.Fatal("removed final project's preview listener still reachable")
	}

	// Verify MaxWorkspaceProjects cap is enforced.
	for len(state.Workspace) < MaxWorkspaceProjects {
		idx := len(state.Workspace)
		req := requestUpload(host, "workspace/add", uploadPart{"file", "site-" + strconv.Itoa(idx) + ".html", "<p>ok</p>"})
		exchange(t, desktop, req, 200, &state)
	}
	overflow := requestUpload(host, "workspace/add", uploadPart{"file", "overflow.html", "<p>no</p>"})
	exchange(t, desktop, overflow, 400, nil)
	if _, err := s.AddProject(projA); err == nil {
		t.Fatal("expected AddProject to fail at MaxWorkspaceProjects")
	}
}

func TestRuntimeFullStackProxyAndPersistence(t *testing.T) {
	if _, ok := manifest.ResolvePythonExecutable(); !ok {
		t.Skip("python 3 executable not available")
	}
	srcDir := filepath.Join("..", "..", "examples", "fullstack-board")
	tmpDir := t.TempDir()
	copyDirFiltered(t, srcDir, tmpDir)

	m, projectDir, err := manifest.Load(tmpDir)
	if err != nil {
		t.Fatalf("manifest.Load: %v", err)
	}
	if pyExe, ok := manifest.ResolvePythonExecutable(); ok {
		m.Backend.Command = []string{pyExe, "server.py"}
	}
	frontendProj, err := bundle.FromFS(m.Name, os.DirFS(filepath.Join(projectDir, m.Frontend.Dir)))
	if err != nil {
		t.Fatalf("bundle.FromFS: %v", err)
	}

	s, host := startServerForTest(t, frontendProj)
	if err := s.AttachManifest(m, projectDir, false, nil); err != nil {
		t.Fatalf("AttachManifest: %v", err)
	}

	desktop, guestA, guestB, unauth := browser(), browser(), browser(), browser()
	var state workspaceTestState
	get(t, desktop, host+"/api/state", 200, &state)
	if state.Runtime == nil || !state.Runtime.HasBackend || state.Runtime.Status.State != pdrt.StateStopped {
		t.Fatalf("expected stopped runtime view after AttachManifest(autoStart=false), got %+v", state.Runtime)
	}
	if len(state.Runtime.RequiredEnvKeys) != 1 || state.Runtime.RequiredEnvKeys[0] != "BOARD_TITLE" {
		t.Fatalf("unexpected requiredEnvKeys: %+v", state.Runtime.RequiredEnvKeys)
	}
	if len(state.Runtime.EnvKeysSet) != 0 {
		t.Fatalf("expected empty envKeysSet before start, got %+v", state.Runtime.EnvKeysSet)
	}

	// Must reject start without explicit approval.
	exchange(t, desktop, post(host+"/api/runtime/start", `{"approved":false}`), 400, nil)

	// Start with declared BOARD_TITLE and an undeclared key that must be filtered out and never leaked.
	const secretVal = "SUPER_SECRET_VALUE_9876"
	rawState := exchange(t, desktop, post(host+"/api/runtime/start", `{"approved":true,"env":{"BOARD_TITLE":"Sprint Board","UNDECLARED_KEY":"`+secretVal+`"}}`), 200, &state)
	if state.Runtime == nil || state.Runtime.Status.State != pdrt.StateHealthy {
		t.Fatalf("expected healthy backend after approved start, got %+v", state.Runtime)
	}
	if len(state.Runtime.EnvKeysSet) != 1 || state.Runtime.EnvKeysSet[0] != "BOARD_TITLE" {
		t.Fatalf("expected only declared env key name in envKeysSet, got %+v", state.Runtime.EnvKeysSet)
	}
	if strings.Contains(string(rawState), secretVal) || strings.Contains(string(rawState), "UNDECLARED_KEY") || strings.Contains(string(rawState), "Sprint Board") {
		t.Fatalf("state leaked env value or undeclared key: %s", rawState)
	}

	// Start share link and authorize two independent guests.
	exchange(t, desktop, post(host+"/api/start", `{"ip":"127.0.0.1"}`), 200, &state)
	link := state.Sharing.URL
	base, _, _ := strings.Cut(link, "/join/")
	get(t, guestA, link, 200, nil)
	get(t, guestB, link, 200, nil)

	var guestState struct {
		Name      string `json:"name"`
		Preview   string `json:"preview"`
		FullStack bool   `json:"fullStack"`
	}
	get(t, guestA, base+"/_pd/state", 200, &guestState)
	if !guestState.FullStack {
		t.Fatalf("expected guest /_pd/state fullStack=true when backend healthy, got %+v", guestState)
	}
	guestOrigin := strings.TrimSuffix(guestState.Preview, "/")
	previewOrigin := strings.TrimSuffix(state.Preview, "/")

	// Unauthorized guest gets 403 on /api/items.
	get(t, unauth, guestOrigin+"/api/items", 403, nil)
	badAuthPost, _ := http.NewRequest(http.MethodPost, guestOrigin+"/api/items", strings.NewReader(`{"title":"blocked"}`))
	badAuthPost.Header.Set("Content-Type", "application/json")
	exchange(t, unauth, badAuthPost, 403, nil)

	// Cross-origin CSRF request from authorized guest gets 403.
	csrfReq, _ := http.NewRequest(http.MethodPost, guestOrigin+"/api/items", strings.NewReader(`{"title":"csrf"}`))
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Origin", "http://evil.invalid")
	exchange(t, guestA, csrfReq, 403, nil)

	// Create item via dashboard preview origin.
	deskPost, _ := http.NewRequest(http.MethodPost, previewOrigin+"/api/items", strings.NewReader(`{"title":"From Desktop","note":"host note","category":"idea","author":"Host"}`))
	deskPost.Header.Set("Content-Type", "application/json")
	deskPost.Header.Set("Origin", previewOrigin)
	exchange(t, desktop, deskPost, 201, nil)

	// Create item via guest A origin.
	guestPost, _ := http.NewRequest(http.MethodPost, guestOrigin+"/api/items", strings.NewReader(`{"title":"From Guest A","note":"phone note","category":"win","author":"Phone A"}`))
	guestPost.Header.Set("Content-Type", "application/json")
	guestPost.Header.Set("Origin", guestOrigin)
	exchange(t, guestA, guestPost, 201, nil)

	// Both items are visible to guest B and desktop through the unified proxy.
	var itemsResp struct {
		Board string `json:"board"`
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	get(t, guestB, guestOrigin+"/api/items", 200, &itemsResp)
	if itemsResp.Board != "Sprint Board" || len(itemsResp.Items) != 2 {
		t.Fatalf("unexpected guest B items response: %+v", itemsResp)
	}

	// Failed proxied API request is recorded sanitized in guest diagnostics.
	get(t, guestA, guestOrigin+"/api/does-not-exist?tok=secret123", 404, nil)
	var diag struct {
		FailedRequests []struct {
			Path   string `json:"path"`
			Status int    `json:"status"`
			Count  int    `json:"count"`
		} `json:"failedRequests"`
	}
	rawDiag := get(t, guestA, base+"/_pd/diagnostics", 200, &diag)
	if strings.Contains(string(rawDiag), "secret123") || len(diag.FailedRequests) != 1 || diag.FailedRequests[0].Path != "/api/does-not-exist" {
		t.Fatalf("unexpected guest diagnostics after proxied 404: %s", rawDiag)
	}

	// Restart backend and verify SQLite items persisted.
	exchange(t, desktop, post(host+"/api/runtime/restart", "{}"), 200, &state)
	if state.Runtime.Status.State != pdrt.StateHealthy || state.Runtime.Status.Restarts != 1 {
		t.Fatalf("unexpected status after restart: %+v", state.Runtime.Status)
	}
	get(t, desktop, previewOrigin+"/api/items", 200, &itemsResp)
	if len(itemsResp.Items) != 2 {
		t.Fatalf("expected 2 SQLite items persisted across restart, got %+v", itemsResp)
	}

	// Inspect and clear logs (confirming no secret leaked).
	var logsResp struct {
		Logs []pdrt.LogEntry `json:"logs"`
	}
	rawLogs := get(t, desktop, host+"/api/runtime/logs", 200, &logsResp)
	if len(logsResp.Logs) == 0 || strings.Contains(string(rawLogs), secretVal) {
		t.Fatalf("unexpected runtime logs: len=%d body=%s", len(logsResp.Logs), rawLogs)
	}
	exchange(t, desktop, post(host+"/api/runtime/logs/clear", "{}"), 200, nil)
	get(t, desktop, host+"/api/runtime/logs", 200, &logsResp)
	if len(logsResp.Logs) != 0 {
		t.Fatalf("expected cleared logs, got %+v", logsResp.Logs)
	}

	// Stop backend and confirm 503 on both origins and fullStack=false on /_pd/state.
	exchange(t, desktop, post(host+"/api/runtime/stop", "{}"), 200, &state)
	if state.Runtime.Status.State != pdrt.StateStopped {
		t.Fatalf("expected stopped state, got %+v", state.Runtime.Status)
	}
	get(t, desktop, previewOrigin+"/api/items", 503, nil)
	get(t, guestA, guestOrigin+"/api/items", 503, nil)
	get(t, guestA, base+"/_pd/state", 200, &guestState)
	if guestState.FullStack {
		t.Fatal("expected fullStack=false after backend stop")
	}
}

func TestDataMergeAPI(t *testing.T) {
	_, host := startServerForTest(t, nil)
	desktop := browser()

	hA := bundle.RecordHash("v1", false)
	hA2 := bundle.RecordHash("v2", false)
	hConflictLocal := bundle.RecordHash("local", false)
	hConflictIncoming := bundle.RecordHash("incoming", false)
	hNew := bundle.RecordHash("new", false)

	local := &bundle.DataBackup{
		Schema:      bundle.DataSchemaVersion,
		Version:     bundle.DataFormatVersion,
		Fingerprint: "fp-same",
		ExportedAt:  "2026-01-02T00:00:00.000Z",
		Records: map[string]bundle.DataRecord{
			"k-same":     {Value: "v1", Rev: 1, UpdatedAt: "2026-01-01T00:00:00.000Z", Hash: hA},
			"k-update":   {Value: "v1", Rev: 1, UpdatedAt: "2026-01-01T00:00:00.000Z", Hash: hA},
			"k-conflict": {Value: "local", Rev: 2, UpdatedAt: "2026-01-02T00:00:00.000Z", BaseHash: hA, Hash: hConflictLocal},
		},
	}
	incoming := &bundle.DataBackup{
		Schema:      bundle.DataSchemaVersion,
		Version:     bundle.DataFormatVersion,
		Fingerprint: "fp-same",
		ExportedAt:  "2026-01-03T00:00:00.000Z",
		Records: map[string]bundle.DataRecord{
			"k-same":     {Value: "v1", Rev: 1, UpdatedAt: "2026-01-01T00:00:00.000Z", Hash: hA},
			"k-update":   {Value: "v2", Rev: 2, UpdatedAt: "2026-01-03T00:00:00.000Z", BaseHash: hA, Hash: hA2},
			"k-conflict": {Value: "incoming", Rev: 2, UpdatedAt: "2026-01-03T00:00:00.000Z", BaseHash: hA, Hash: hConflictIncoming},
			"k-added":    {Value: "new", Rev: 1, UpdatedAt: "2026-01-03T00:00:00.000Z", Hash: hNew},
		},
	}

	payload, _ := json.Marshal(map[string]any{"local": local, "incoming": incoming})
	var res bundle.MergeResult
	exchange(t, desktop, post(host+"/api/data/merge", string(payload)), 200, &res)
	if res.Added != 1 || res.Updated != 1 || res.Unchanged != 1 || len(res.Conflicts) != 1 || res.Conflicts[0].Key != "k-conflict" {
		t.Fatalf("unexpected merge result: %+v", res)
	}
	if res.Merged.Records["k-conflict"].Value != "local" {
		t.Fatalf("expected conflict to preserve local value, got %+v", res.Merged.Records["k-conflict"])
	}

	// Fingerprint mismatch returns 400.
	incomingMismatch := *incoming
	incomingMismatch.Fingerprint = "fp-other"
	badPayload, _ := json.Marshal(map[string]any{"local": local, "incoming": &incomingMismatch})
	exchange(t, desktop, post(host+"/api/data/merge", string(badPayload)), 400, nil)

	// Origin / header guard returns 403.
	noHeader, _ := http.NewRequest(http.MethodPost, host+"/api/data/merge", bytes.NewReader(payload))
	noHeader.Header.Set("Origin", host)
	noHeader.Header.Set("Content-Type", "application/json")
	exchange(t, desktop, noHeader, 403, nil)
}

func TestWorkspaceRemoveStaleRevisionAndGoogleAuthGate(t *testing.T) {
	if _, ok := manifest.ResolvePythonExecutable(); !ok {
		t.Skip("python 3 executable not available")
	}
	srcDir := filepath.Join("..", "..", "examples", "fullstack-board")
	tmpDir := t.TempDir()
	copyDirFiltered(t, srcDir, tmpDir)

	m, projectDir, err := manifest.Load(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if pyExe, ok := manifest.ResolvePythonExecutable(); ok {
		m.Backend.Command = []string{pyExe, "server.py"}
	}
	m.Auth = &manifest.AuthConfig{
		Provider:        "google-oauth",
		ClientIDEnv:     "TEST_GOOGLE_CLIENT_ID",
		ClientSecretEnv: "TEST_GOOGLE_CLIENT_SECRET",
		CallbackPath:    "/auth/callback",
		AllowedOrigins:  []string{"https://preview.example.org"},
	}

	frontendProj, err := bundle.FromFS(m.Name, os.DirFS(filepath.Join(projectDir, m.Frontend.Dir)))
	if err != nil {
		t.Fatal(err)
	}
	s, host := startServerForTest(t, frontendProj)
	if err := s.AttachManifest(m, projectDir, false, nil); err != nil {
		t.Fatal(err)
	}
	extraProj, err := bundle.Load("extra.html", []byte("<h1>Extra</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	extraID, err := s.AddProject(extraProj)
	if err != nil {
		t.Fatal(err)
	}

	desktop := browser()
	var state workspaceTestState
	get(t, desktop, host+"/api/state", 200, &state)

	// Google OAuth unconfigured must block runtime start unless allowUnconfiguredAuth=true.
	exchange(t, desktop, post(host+"/api/runtime/start", `{"approved":true}`), 400, nil)
	exchange(t, desktop, post(host+"/api/runtime/start", `{"approved":true,"allowUnconfiguredAuth":true}`), 200, &state)
	if state.Runtime == nil || state.Runtime.Status.State != pdrt.StateHealthy {
		t.Fatalf("expected healthy state with allowUnconfiguredAuth=true, got %+v", state.Runtime)
	}

	// Stale revision on workspace/remove must return 409 and keep project in workspace.
	staleRemove := post(host+"/api/workspace/remove", `{"id":"`+extraID+`"}`)
	staleRemove.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision-1))
	exchange(t, desktop, staleRemove, 409, nil)

	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.Workspace) != 2 {
		t.Fatalf("expected stale workspace/remove to preserve both projects, got %d", len(state.Workspace))
	}
}
