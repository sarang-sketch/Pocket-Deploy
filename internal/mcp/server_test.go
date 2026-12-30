package mcp

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/packet"
)

type rawRPCResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

func runSession(t *testing.T, version string, lines ...string) []rawRPCResp {
	t.Helper()
	var in bytes.Buffer
	for _, line := range lines {
		in.WriteString(line)
		in.WriteByte('\n')
	}
	var out bytes.Buffer
	srv := New(version)
	if err := srv.Serve(&in, &out); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	var resps []rawRPCResp
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r rawRPCResp
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("invalid response JSON %q: %v", line, err)
		}
		resps = append(resps, r)
	}
	return resps
}

func runPipeSession(t *testing.T, version string, requests []string) []rawRPCResp {
	t.Helper()
	pr, pw := io.Pipe()
	var out bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- New(version).Serve(pr, &out)
	}()
	for _, req := range requests {
		if _, err := io.WriteString(pw, req+"\n"); err != nil {
			t.Fatalf("write request: %v", err)
		}
	}
	if err := pw.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("Serve pipe failed: %v", err)
	}
	var resps []rawRPCResp
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r rawRPCResp
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("invalid pipe response JSON %q: %v", line, err)
		}
		resps = append(resps, r)
	}
	return resps
}

func mustCallTool(t *testing.T, resp rawRPCResp) toolResult {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: code=%d msg=%s", resp.Error.Code, resp.Error.Message)
	}
	var res toolResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		t.Fatalf("decode toolResult: %v", err)
	}
	if len(res.Content) != 1 || res.Content[0].Type != "text" {
		t.Fatalf("expected 1 text content item, got %+v", res.Content)
	}
	return res
}

func makeStaticSite(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "index.html"), `<!doctype html><html><head><title>Demo</title><link rel="stylesheet" href="app.css"></head><body><h1>Hello</h1><script src="app.js"></script></body></html>`)
	writeTestFile(t, filepath.Join(dir, "app.css"), `body { color: #222; }`)
	writeTestFile(t, filepath.Join(dir, "app.js"), `document.querySelector("h1").textContent = "Ready";`)
	return dir
}

func makeWarningSite(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "index.html"), `<!doctype html><html><body><img src="https://example.invalid/logo.png"></body></html>`)
	return dir
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestProtocolLifecycleAndErrors(t *testing.T) {
	resps := runPipeSession(t, "1.2.3", []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0.1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/custom","params":{"x":1}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"unknown/method"}`,
		`{not-valid-json`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"does_not_exist","arguments":{}}}`,
	})

	// Notifications must produce zero responses (6 responses for 8 input lines).
	if len(resps) != 6 {
		t.Fatalf("expected 6 responses (2 notifications silent), got %d: %+v", len(resps), resps)
	}

	// initialize
	var initRes initializeResult
	if err := json.Unmarshal(resps[0].Result, &initRes); err != nil {
		t.Fatalf("decode init: %v", err)
	}
	if initRes.ProtocolVersion != "2024-11-05" {
		t.Fatalf("protocolVersion = %q, want 2024-11-05", initRes.ProtocolVersion)
	}
	if initRes.ServerInfo.Name != "pocketdeploy" || initRes.ServerInfo.Version != "1.2.3" {
		t.Fatalf("unexpected serverInfo: %+v", initRes.ServerInfo)
	}
	if initRes.Capabilities.Tools == nil {
		t.Fatalf("expected capabilities.tools object")
	}

	// ping
	if string(resps[1].ID) != "2" || string(resps[1].Result) != "{}" || resps[1].Error != nil {
		t.Fatalf("unexpected ping response: %+v", resps[1])
	}

	// tools/list
	var list toolsListResult
	if err := json.Unmarshal(resps[2].Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	wantTools := map[string]bool{
		"check_site":          false,
		"verify_packet":       false,
		"bundle_offline_html": false,
		"validate_manifest":   false,
		"deploy_site":         false,
	}
	for _, tool := range list.Tools {
		if _, ok := wantTools[tool.Name]; !ok {
			t.Fatalf("unexpected tool %q", tool.Name)
		}
		wantTools[tool.Name] = true
		if tool.InputSchema.Type != "object" || tool.InputSchema.AdditionalProperties {
			t.Fatalf("tool %q must have strict object schema", tool.Name)
		}
	}
	for name, seen := range wantTools {
		if !seen {
			t.Fatalf("missing tool %q in tools/list", name)
		}
	}

	// unknown method -> -32601
	if resps[3].Error == nil || resps[3].Error.Code != -32601 {
		t.Fatalf("expected -32601 for unknown method, got %+v", resps[3])
	}

	// invalid JSON -> -32700
	if resps[4].Error == nil || resps[4].Error.Code != -32700 || string(resps[4].ID) != "null" {
		t.Fatalf("expected -32700 with null id for invalid JSON, got %+v", resps[4])
	}

	// unknown tool -> -32602
	if resps[5].Error == nil || resps[5].Error.Code != -32602 {
		t.Fatalf("expected -32602 for unknown tool, got %+v", resps[5])
	}
}

func TestCheckSiteTool(t *testing.T) {
	cleanDir := makeStaticSite(t)
	warnDir := makeWarningSite(t)

	resps := runSession(t, "test",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"check_site","arguments":`+mustJSON(t, map[string]any{"sitePath": cleanDir, "strict": true})+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"check_site","arguments":`+mustJSON(t, map[string]any{"sitePath": warnDir, "strict": false})+`}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"check_site","arguments":`+mustJSON(t, map[string]any{"sitePath": warnDir, "strict": true})+`}}`,
	)

	r0 := mustCallTool(t, resps[0])
	if r0.IsError {
		t.Fatalf("clean strict check failed: %s", r0.Content[0].Text)
	}
	var report bundle.CompatibilityReport
	if err := json.Unmarshal([]byte(r0.Content[0].Text), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.Status != "ready" || !strings.HasPrefix(report.Fingerprint, "sha256:") {
		t.Fatalf("unexpected clean report: %+v", report)
	}

	r1 := mustCallTool(t, resps[1])
	if r1.IsError {
		t.Fatalf("non-strict warning check should not set isError: %s", r1.Content[0].Text)
	}

	r2 := mustCallTool(t, resps[2])
	if !r2.IsError {
		t.Fatalf("strict warning check must set isError=true: %s", r2.Content[0].Text)
	}
}

func TestVerifyPacketTool(t *testing.T) {
	siteDir := makeStaticSite(t)
	otherDir := makeWarningSite(t)

	proj, err := bundle.FromPath(siteDir)
	if err != nil {
		t.Fatalf("FromPath: %v", err)
	}
	pkt := packet.New("test", proj, 1, []packet.Note{
		{
			ID:      1,
			Build:   1,
			Message: "Check button padding",
			Width:   390,
			Height:  844,
			Device:  "Phone",
			Created: time.Now().UTC(),
		},
	})
	rawPkt, err := packet.Marshal(pkt)
	if err != nil {
		t.Fatalf("Marshal packet: %v", err)
	}
	pktPath := filepath.Join(t.TempDir(), "review.pocketreview")
	if err := os.WriteFile(pktPath, rawPkt, 0644); err != nil {
		t.Fatalf("write packet: %v", err)
	}

	resps := runSession(t, "test",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"verify_packet","arguments":`+mustJSON(t, map[string]any{"packetPath": pktPath, "sitePath": siteDir})+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"verify_packet","arguments":`+mustJSON(t, map[string]any{"packetPath": pktPath, "sitePath": otherDir})+`}}`,
	)

	matchTool := mustCallTool(t, resps[0])
	if matchTool.IsError {
		t.Fatalf("expected matching packet to succeed, got %s", matchTool.Content[0].Text)
	}
	var matchRes packet.VerifyResult
	if err := json.Unmarshal([]byte(matchTool.Content[0].Text), &matchRes); err != nil {
		t.Fatalf("decode match result: %v", err)
	}
	if !matchRes.Matched {
		t.Fatalf("expected Matched=true, got %+v", matchRes)
	}

	mismatchTool := mustCallTool(t, resps[1])
	if !mismatchTool.IsError {
		t.Fatalf("expected mismatch packet to set isError=true")
	}
	var mismatchRes packet.VerifyResult
	if err := json.Unmarshal([]byte(mismatchTool.Content[0].Text), &mismatchRes); err != nil {
		t.Fatalf("decode mismatch result: %v", err)
	}
	if mismatchRes.Matched {
		t.Fatalf("expected Matched=false, got %+v", mismatchRes)
	}
}

func TestBundleOfflineHTMLToolExclusiveCreate(t *testing.T) {
	siteDir := makeStaticSite(t)
	outPath := filepath.Join(t.TempDir(), "offline.html")

	resps := runSession(t, "test",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"bundle_offline_html","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "outputPath": outPath, "strict": true, "portableData": true})+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"bundle_offline_html","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "outputPath": outPath, "strict": true})+`}}`,
	)

	first := mustCallTool(t, resps[0])
	if first.IsError {
		t.Fatalf("bundle_offline_html failed: %s", first.Content[0].Text)
	}
	var out bundleOfflineHTMLOutput
	if err := json.Unmarshal([]byte(first.Content[0].Text), &out); err != nil {
		t.Fatalf("decode bundle output: %v", err)
	}
	if out.OutputPath != outPath || !out.PortableDataIncluded || out.OutputBytes <= 0 {
		t.Fatalf("unexpected bundle output: %+v", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil || !bytes.Contains(data, []byte("pocketdeploy-offline/v1")) {
		t.Fatalf("expected offline html file on disk, err=%v", err)
	}

	second := mustCallTool(t, resps[1])
	if !second.IsError {
		t.Fatalf("second bundle_offline_html must refuse to overwrite existing file")
	}
	// Original file must remain intact.
	after, err := os.ReadFile(outPath)
	if err != nil || !bytes.Equal(data, after) {
		t.Fatalf("existing file was modified on refused overwrite")
	}
}

func TestValidateManifestToolNoSecretLeak(t *testing.T) {
	dir := t.TempDir()
	siteDir := filepath.Join(dir, "dist")
	writeTestFile(t, filepath.Join(siteDir, "index.html"), `<!doctype html><html><body>ok</body></html>`)

	const secretVal = "SUPER_SECRET_TOKEN_VALUE_987654321"
	const envName = "POCKETDEPLOY_MCP_TEST_SECRET"
	t.Setenv(envName, secretVal)

	manifestContent := `{
  "schema": "pocketdeploy-app/v1",
  "version": 1,
  "name": "mcp-test-app",
  "frontend": {
    "dir": "dist"
  },
  "auth": {
    "provider": "google-oauth",
    "clientIdEnv": "` + envName + `",
    "clientSecretEnv": "` + envName + `",
    "callbackPath": "/auth/callback",
    "allowedOrigins": ["http://localhost:8080"]
  },
  "deploy": {
    "target": "firebase-hosting",
    "projectIdEnv": "` + envName + `"
  }
}`
	manifestPath := filepath.Join(dir, "pocketdeploy.json")
	writeTestFile(t, manifestPath, manifestContent)

	resps := runSession(t, "test",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"validate_manifest","arguments":`+mustJSON(t, map[string]any{"path": manifestPath, "lanIP": "192.168.1.42"})+`}}`,
	)

	res := mustCallTool(t, resps[0])
	if res.IsError {
		t.Fatalf("expected valid manifest, got error: %s", res.Content[0].Text)
	}
	if strings.Contains(res.Content[0].Text, secretVal) {
		t.Fatalf("validate_manifest leaked environment variable value!")
	}
	var decoded struct {
		Valid         bool `json:"valid"`
		GoogleProfile *struct {
			Enabled            bool `json:"enabled"`
			LANCallbackWarning bool `json:"lanCallbackWarning"`
		} `json:"googleProfile"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].Text), &decoded); err != nil {
		t.Fatalf("validate_manifest output must be valid JSON: %v (%s)", err, res.Content[0].Text)
	}
	if !decoded.Valid {
		t.Fatalf("expected valid=true in validate_manifest output, got: %s", res.Content[0].Text)
	}
	if decoded.GoogleProfile == nil || !decoded.GoogleProfile.Enabled {
		t.Fatalf("expected googleProfile.enabled=true, got: %s", res.Content[0].Text)
	}
	if !decoded.GoogleProfile.LANCallbackWarning {
		t.Fatalf("expected lanCallbackWarning=true for 192.168.1.42 not in allowedOrigins, got: %s", res.Content[0].Text)
	}
}

func TestDeploySiteLocalAndAuthorizationGate(t *testing.T) {
	siteDir := makeStaticSite(t)
	tmp := t.TempDir()
	outZip := filepath.Join(tmp, "clean.zip")
	outHTML := filepath.Join(tmp, "clean-offline.html")

	resps := runSession(t, "test",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "outputZip": outZip, "target": "static-zip"})+`}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "target": "firebase-hosting"})+`}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "target": "cloud-run", "authorized": true})+`}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "outputZip": outZip, "target": "static-zip"})+`}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "target": "static-zip"})+`}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "target": "offline-html"})+`}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"deploy_site","arguments":`+mustJSON(t, map[string]any{"sitePath": siteDir, "outputHtml": outHTML, "target": "offline-html"})+`}}`,
	)

	// 1. Local static ZIP creation.
	localTool := mustCallTool(t, resps[0])
	if localTool.IsError {
		t.Fatalf("local static-zip deploy_site failed: %s", localTool.Content[0].Text)
	}
	var localRes deploySiteResult
	if err := json.Unmarshal([]byte(localTool.Content[0].Text), &localRes); err != nil {
		t.Fatalf("decode local deploy result: %v", err)
	}
	if localRes.Status != "artifact_created" || localRes.RequiresAuthorization || localRes.URL != "" {
		t.Fatalf("unexpected local deploy result: %+v", localRes)
	}
	if len(localRes.ArtifactPaths) != 1 || localRes.ArtifactPaths[0] != outZip {
		t.Fatalf("expected artifactPaths=[%s], got %+v", outZip, localRes.ArtifactPaths)
	}
	if _, err := os.Stat(outZip); err != nil {
		t.Fatalf("expected ZIP at %s: %v", outZip, err)
	}

	// 2. Cloud target without explicit authorization.
	gateTool := mustCallTool(t, resps[1])
	if gateTool.IsError {
		t.Fatalf("awaiting_authorization should not be isError: %s", gateTool.Content[0].Text)
	}
	var gateRes deploySiteResult
	if err := json.Unmarshal([]byte(gateTool.Content[0].Text), &gateRes); err != nil {
		t.Fatalf("decode gate result: %v", err)
	}
	if gateRes.Status != "awaiting_authorization" || !gateRes.RequiresAuthorization || gateRes.URL != "" {
		t.Fatalf("expected awaiting_authorization gate with empty URL, got %+v", gateRes)
	}
	if len(gateRes.NextSteps) == 0 {
		t.Fatalf("expected nextSteps explaining authorization and CLI flow")
	}

	// 3. Cloud target even with authorized: true reports honest adapter requirement and empty URL.
	authTool := mustCallTool(t, resps[2])
	if authTool.IsError {
		t.Fatalf("provider_adapter_required should not be isError: %s", authTool.Content[0].Text)
	}
	var authRes deploySiteResult
	if err := json.Unmarshal([]byte(authTool.Content[0].Text), &authRes); err != nil {
		t.Fatalf("decode authorized cloud result: %v", err)
	}
	if authRes.Status != "provider_adapter_required" || authRes.URL != "" {
		t.Fatalf("expected provider_adapter_required with empty URL, got %+v", authRes)
	}
	if !strings.Contains(strings.Join(authRes.NextSteps, "\n"), "gcloud run deploy") {
		t.Fatalf("expected gcloud run deploy step in nextSteps, got %+v", authRes.NextSteps)
	}

	// 4. Refuses to overwrite existing outputZip.
	dupTool := mustCallTool(t, resps[3])
	if !dupTool.IsError {
		t.Fatalf("expected deploy_site to refuse overwriting existing outputZip")
	}
	var dupRes deploySiteResult
	if err := json.Unmarshal([]byte(dupTool.Content[0].Text), &dupRes); err != nil {
		t.Fatalf("decode dup result: %v", err)
	}
	if dupRes.Status != "blocked" || dupRes.URL != "" {
		t.Fatalf("expected blocked status and empty URL, got %+v", dupRes)
	}

	// 5. static-zip without outputZip returns ready_to_package with empty artifactPaths.
	zipPlanTool := mustCallTool(t, resps[4])
	var zipPlan deploySiteResult
	if err := json.Unmarshal([]byte(zipPlanTool.Content[0].Text), &zipPlan); err != nil {
		t.Fatalf("decode zip plan result: %v", err)
	}
	if zipPlan.Status != "ready_to_package" || len(zipPlan.ArtifactPaths) != 0 {
		t.Fatalf("expected ready_to_package with empty artifactPaths, got %+v", zipPlan)
	}

	// 6. offline-html without outputHtml directs to bundle_offline_html without claiming creation.
	htmlPlanTool := mustCallTool(t, resps[5])
	var htmlPlan deploySiteResult
	if err := json.Unmarshal([]byte(htmlPlanTool.Content[0].Text), &htmlPlan); err != nil {
		t.Fatalf("decode html plan result: %v", err)
	}
	if htmlPlan.Status != "ready_to_package" || len(htmlPlan.ArtifactPaths) != 0 || !strings.Contains(strings.Join(htmlPlan.NextSteps, " "), "bundle_offline_html") {
		t.Fatalf("unexpected offline-html plan result: %+v", htmlPlan)
	}

	// 7. offline-html with outputHtml writes real readable HTML artifact.
	htmlCreateTool := mustCallTool(t, resps[6])
	if htmlCreateTool.IsError {
		t.Fatalf("offline-html deploy_site failed: %s", htmlCreateTool.Content[0].Text)
	}
	var htmlCreated deploySiteResult
	if err := json.Unmarshal([]byte(htmlCreateTool.Content[0].Text), &htmlCreated); err != nil {
		t.Fatalf("decode html created result: %v", err)
	}
	if htmlCreated.Status != "artifact_created" || len(htmlCreated.ArtifactPaths) != 1 || htmlCreated.ArtifactPaths[0] != outHTML {
		t.Fatalf("expected artifact_created for %s, got %+v", outHTML, htmlCreated)
	}
	if info, err := os.Stat(outHTML); err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty HTML artifact at %s: %v", outHTML, err)
	}
}
