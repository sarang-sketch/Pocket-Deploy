package main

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
	"pocketdeploy/internal/manifest"
	"pocketdeploy/internal/packet"
)

func captureRun(t *testing.T, args []string) (stdout, stderr string, err error) {
	t.Helper()
	origOut := os.Stdout
	origErr := os.Stderr
	outR, outW, errPipe := os.Pipe()
	if errPipe != nil {
		t.Fatal(errPipe)
	}
	errR, errW, errPipe := os.Pipe()
	if errPipe != nil {
		outR.Close()
		outW.Close()
		t.Fatal(errPipe)
	}
	os.Stdout = outW
	os.Stderr = errW
	defer func() {
		os.Stdout = origOut
		os.Stderr = origErr
	}()

	err = run(args)

	outW.Close()
	errW.Close()
	outBytes, _ := io.ReadAll(outR)
	errBytes, _ := io.ReadAll(errR)
	outR.Close()
	errR.Close()
	return string(outBytes), string(errBytes), err
}

func writeTestSite(t *testing.T, dir, html string) string {
	t.Helper()
	siteDir := filepath.Join(dir, "site")
	if err := os.MkdirAll(siteDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte(html), 0644); err != nil {
		t.Fatal(err)
	}
	return siteDir
}

func writeTestPacket(t *testing.T, path string, siteDir string) *packet.Packet {
	t.Helper()
	proj, err := bundle.FromPath(siteDir)
	if err != nil {
		t.Fatal(err)
	}
	pkt := packet.New("test", proj, 2, []packet.Note{
		{
			ID:       1,
			Build:    1,
			Resolved: false,
			Message:  "Hike distance is missing",
			Width:    390,
			Height:   844,
			Spot:     &packet.Spot{X: 120, Y: 240},
			Device:   "Phone",
			Created:  time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
			Route:    "/vote",
			Category: "content",
			Steps:    "Open home page and look at Forest hike.",
		},
		{
			ID:       2,
			Build:    2,
			Resolved: true,
			Message:  "Header padding fixed",
			Width:    1440,
			Height:   900,
			Device:   "Desktop",
			Created:  time.Date(2026, 12, 30, 12, 5, 0, 0, time.UTC),
		},
	})
	raw, err := packet.Marshal(pkt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	return pkt
}

func TestCheckJSON(t *testing.T) {
	dir := t.TempDir()
	ready := writeTestSite(t, filepath.Join(dir, "ready"), `<!doctype html><html><body><h1>Ready</h1></body></html>`)
	out, _, err := captureRun(t, []string{"check", "--json", ready})
	if err != nil {
		t.Fatalf("ready check --json failed: %v", err)
	}
	var readyReport map[string]any
	if err := json.Unmarshal([]byte(out), &readyReport); err != nil {
		t.Fatalf("invalid JSON from check --json: %v\noutput: %s", err, out)
	}
	if len(readyReport) == 0 {
		t.Fatal("expected non-empty JSON compatibility report")
	}

	degraded := writeTestSite(t, filepath.Join(dir, "degraded"), `<!doctype html><html><body><img src="missing.png"></body></html>`)
	out, _, err = captureRun(t, []string{"check", "--json", degraded})
	if err != nil {
		t.Fatalf("non-strict degraded check --json should succeed: %v", err)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("invalid JSON for degraded site: %s", out)
	}

	out, _, err = captureRun(t, []string{"check", "--strict", "--json", degraded})
	if err == nil {
		t.Fatal("expected error from check --strict --json on missing asset")
	}
	var strictReport map[string]any
	if err := json.Unmarshal([]byte(out), &strictReport); err != nil {
		t.Fatalf("check --strict --json must still emit valid JSON on stdout: %v\noutput: %s", err, out)
	}
	if !strings.Contains(out, "missing.png") {
		t.Fatalf("expected missing.png warning in JSON output, got: %s", out)
	}
}

func TestPackJSON(t *testing.T) {
	dir := t.TempDir()
	site := writeTestSite(t, dir, `<!doctype html><html><body><h1>Pack</h1></body></html>`)
	archive := filepath.Join(dir, "site.zip")

	out, stderr, err := captureRun(t, []string{"pack", "--strict", "--json", "-o", archive, site})
	if err != nil {
		t.Fatalf("pack --json failed: %v (stderr: %s)", err, stderr)
	}
	var res packJSON
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid pack JSON: %v\noutput: %s", err, out)
	}
	if res.Output != archive || res.Files != 1 || res.Bytes == 0 || !strings.HasPrefix(res.Fingerprint, "sha256:") || res.Warnings == nil {
		t.Fatalf("unexpected pack JSON payload: %+v", res)
	}

	if _, _, err := captureRun(t, []string{"pack", "--json", "-o", archive, site}); err == nil {
		t.Fatal("pack must refuse to overwrite an existing ZIP")
	}

	badSite := writeTestSite(t, filepath.Join(dir, "bad"), `<img src="absent.png">`)
	badArchive := filepath.Join(dir, "bad.zip")
	out, _, err = captureRun(t, []string{"pack", "--strict", "--json", "-o", badArchive, badSite})
	if err == nil {
		t.Fatal("expected pack --strict --json to fail on missing asset")
	}
	var badRes packJSON
	if err := json.Unmarshal([]byte(out), &badRes); err != nil {
		t.Fatalf("expected JSON on strict pack failure: %v\noutput: %s", err, out)
	}
	if badRes.Output != "" || len(badRes.Warnings) == 0 {
		t.Fatalf("expected empty output and warnings on strict pack failure: %+v", badRes)
	}
	if _, statErr := os.Stat(badArchive); !os.IsNotExist(statErr) {
		t.Fatal("failed strict pack must not leave an archive")
	}
}

func TestBundleHTML(t *testing.T) {
	dir := t.TempDir()
	site := writeTestSite(t, dir, `<!doctype html><html><head><link rel="stylesheet" href="app.css"></head><body><h1>Offline</h1></body></html>`)
	if err := os.WriteFile(filepath.Join(site, "app.css"), []byte("body { color: #182544; }"), 0644); err != nil {
		t.Fatal(err)
	}

	outHTML := filepath.Join(dir, "app.html")
	reportPath := filepath.Join(dir, "report.json")
	out, _, err := captureRun(t, []string{"bundle-html", "--json", "--report", reportPath, "-o", outHTML, site})
	if err != nil {
		t.Fatalf("bundle-html failed: %v", err)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("expected valid JSON stdout, got: %s", out)
	}
	htmlBytes, err := os.ReadFile(outHTML)
	if err != nil || !bytes.Contains(htmlBytes, []byte("Offline")) {
		t.Fatalf("expected bundled HTML containing site content, err=%v", err)
	}
	reportBytes, err := os.ReadFile(reportPath)
	if err != nil || !json.Valid(reportBytes) {
		t.Fatalf("expected valid JSON report file, err=%v", err)
	}

	// Refuses overwrite for HTML and report.
	if _, _, err := captureRun(t, []string{"bundle-html", "-o", outHTML, site}); err == nil {
		t.Fatal("bundle-html must refuse to overwrite existing HTML")
	}
	freshHTML := filepath.Join(dir, "fresh.html")
	if _, _, err := captureRun(t, []string{"bundle-html", "--report", reportPath, "-o", freshHTML, site}); err == nil {
		t.Fatal("bundle-html must refuse to overwrite existing report")
	}
	if _, statErr := os.Stat(freshHTML); !os.IsNotExist(statErr) {
		t.Fatal("bundle-html must remove newly created HTML if writing --report fails")
	}

	// Portable data flag succeeds.
	portableHTML := filepath.Join(dir, "portable.html")
	if _, _, err := captureRun(t, []string{"bundle-html", "--portable-data", "-o", portableHTML, site}); err != nil {
		t.Fatalf("bundle-html --portable-data failed: %v", err)
	}
	if _, err := os.Stat(portableHTML); err != nil {
		t.Fatalf("expected portable HTML output: %v", err)
	}

	// Strict failure on missing asset leaves no HTML file.
	badSite := writeTestSite(t, filepath.Join(dir, "bad"), `<img src="missing.png">`)
	badHTML := filepath.Join(dir, "bad.html")
	badReport := filepath.Join(dir, "bad-report.json")
	out, _, err = captureRun(t, []string{"bundle-html", "--strict", "--json", "--report", badReport, "-o", badHTML, badSite})
	if err == nil {
		t.Fatal("expected bundle-html --strict to fail on missing asset")
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("expected JSON report on strict failure, got: %s", out)
	}
	if _, statErr := os.Stat(badHTML); !os.IsNotExist(statErr) {
		t.Fatal("strict bundle-html failure must not leave an HTML file")
	}
	if badRepBytes, statErr := os.ReadFile(badReport); statErr != nil || !json.Valid(badRepBytes) {
		t.Fatalf("expected valid report written on strict failure, err=%v", statErr)
	}
}

func TestReviewVerifyAndReport(t *testing.T) {
	dir := t.TempDir()
	siteV1 := writeTestSite(t, filepath.Join(dir, "v1"), `<h1>Build 1</h1>`)
	siteV2 := writeTestSite(t, filepath.Join(dir, "v2"), `<h1>Build 2</h1>`)
	pktPath := filepath.Join(dir, "review.pocketreview")
	pkt := writeTestPacket(t, pktPath, siteV1)

	// Verify matching build.
	out, _, err := captureRun(t, []string{"review", "verify", "--packet", pktPath, siteV1})
	if err != nil {
		t.Fatalf("review verify match failed: %v", err)
	}
	if !strings.Contains(out, "Match:") {
		t.Fatalf("expected Match summary, got: %s", out)
	}

	// Verify matching build with --json.
	out, _, err = captureRun(t, []string{"review", "verify", "--packet", pktPath, "--json", siteV1})
	if err != nil {
		t.Fatalf("review verify --json match failed: %v", err)
	}
	var vr packet.VerifyResult
	if err := json.Unmarshal([]byte(out), &vr); err != nil {
		t.Fatalf("invalid verify JSON: %v\noutput: %s", err, out)
	}
	if !vr.Matched || vr.Status != "match" || vr.TotalNotes != 2 || vr.OpenNotes != 1 {
		t.Fatalf("unexpected verify match payload: %+v", vr)
	}

	// Verify mismatched build fails and still emits JSON.
	out, _, err = captureRun(t, []string{"review", "verify", "--packet", pktPath, "--json", siteV2})
	if err == nil {
		t.Fatal("expected review verify to fail on mismatched site")
	}
	var mismatch packet.VerifyResult
	if err := json.Unmarshal([]byte(out), &mismatch); err != nil {
		t.Fatalf("invalid verify mismatch JSON: %v\noutput: %s", err, out)
	}
	if mismatch.Matched || mismatch.Status != "mismatch" {
		t.Fatalf("unexpected verify mismatch payload: %+v", mismatch)
	}

	// Report without --site.
	repPlain := filepath.Join(dir, "plain.md")
	out, _, err = captureRun(t, []string{"review", "report", "--packet", pktPath, "--json", "-o", repPlain})
	if err != nil {
		t.Fatalf("review report plain failed: %v", err)
	}
	var plainJSON reviewReportJSON
	if err := json.Unmarshal([]byte(out), &plainJSON); err != nil {
		t.Fatalf("invalid report JSON: %v", err)
	}
	if plainJSON.Output != repPlain || plainJSON.PacketFingerprint != pkt.Project.Fingerprint || plainJSON.Verified || plainJSON.Matched || plainJSON.TotalNotes != 2 || plainJSON.OpenNotes != 1 {
		t.Fatalf("unexpected plain report JSON: %+v", plainJSON)
	}
	if _, _, err := captureRun(t, []string{"review", "report", "--packet", pktPath, "-o", repPlain}); err == nil {
		t.Fatal("review report must refuse to overwrite existing Markdown")
	}

	// Report with matching --site.
	repMatch := filepath.Join(dir, "match.md")
	out, _, err = captureRun(t, []string{"review", "report", "--packet", pktPath, "--site", siteV1, "--json", "-o", repMatch})
	if err != nil {
		t.Fatalf("review report match failed: %v", err)
	}
	var matchJSON reviewReportJSON
	if err := json.Unmarshal([]byte(out), &matchJSON); err != nil {
		t.Fatalf("invalid match report JSON: %v", err)
	}
	if !matchJSON.Verified || !matchJSON.Matched {
		t.Fatalf("expected verified & matched report JSON: %+v", matchJSON)
	}
	mdMatch, err := os.ReadFile(repMatch)
	if err != nil || !strings.Contains(string(mdMatch), "Verification: Match") {
		t.Fatalf("expected match verification line in report, err=%v content=%s", err, mdMatch)
	}

	// Report with mismatched --site succeeds and records mismatch.
	repMismatch := filepath.Join(dir, "mismatch.md")
	out, _, err = captureRun(t, []string{"review", "report", "--packet", pktPath, "--site", siteV2, "--json", "-o", repMismatch})
	if err != nil {
		t.Fatalf("review report mismatch should succeed: %v", err)
	}
	var mismatchJSON reviewReportJSON
	if err := json.Unmarshal([]byte(out), &mismatchJSON); err != nil {
		t.Fatalf("invalid mismatch report JSON: %v", err)
	}
	if !mismatchJSON.Verified || mismatchJSON.Matched {
		t.Fatalf("expected verified & unmatched report JSON: %+v", mismatchJSON)
	}
	mdMismatch, err := os.ReadFile(repMismatch)
	if err != nil || !strings.Contains(string(mdMismatch), "Verification: Mismatch") {
		t.Fatalf("expected mismatch verification line in report, err=%v content=%s", err, mdMismatch)
	}
}

func TestLaunchPacketValidation(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := captureRun(t, []string{"--allow-mismatch"}); err == nil {
		t.Fatal("--allow-mismatch without --packet must be rejected")
	}
	badPkt := filepath.Join(dir, "bad.pocketreview")
	if err := os.WriteFile(badPkt, []byte(`{"not":"a packet"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := captureRun(t, []string{"--no-open", "--packet", badPkt}); err == nil {
		t.Fatal("invalid packet must be rejected on launch")
	}
	oversized := filepath.Join(dir, "huge.pocketreview")
	if err := os.WriteFile(oversized, make([]byte, packet.MaxPacketBytes+1), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := captureRun(t, []string{"--no-open", "--packet", oversized}); err == nil {
		t.Fatal("oversized packet must be rejected on launch")
	}

	siteV1 := writeTestSite(t, filepath.Join(dir, "v1"), `<h1>Build 1</h1>`)
	siteV2 := writeTestSite(t, filepath.Join(dir, "v2"), `<h1>Build 2</h1>`)
	pktPath := filepath.Join(dir, "review.pocketreview")
	writeTestPacket(t, pktPath, siteV1)
	if _, _, err := captureRun(t, []string{"--no-open", "--port", "0", "--packet", pktPath, siteV2}); err == nil {
		t.Fatal("mismatched packet without --allow-mismatch must be rejected on launch")
	}
}

func captureRunWithStdin(t *testing.T, args []string, stdinData string) (stdout, stderr string, err error) {
	t.Helper()
	origIn := os.Stdin
	origOut := os.Stdout
	origErr := os.Stderr

	inR, inW, errPipe := os.Pipe()
	if errPipe != nil {
		t.Fatal(errPipe)
	}
	outR, outW, errPipe := os.Pipe()
	if errPipe != nil {
		inR.Close()
		inW.Close()
		t.Fatal(errPipe)
	}
	errR, errW, errPipe := os.Pipe()
	if errPipe != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		t.Fatal(errPipe)
	}

	os.Stdin = inR
	os.Stdout = outW
	os.Stderr = errW
	defer func() {
		os.Stdin = origIn
		os.Stdout = origOut
		os.Stderr = origErr
	}()

	go func() {
		_, _ = io.WriteString(inW, stdinData)
		_ = inW.Close()
	}()

	err = run(args)

	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()
	outBytes, _ := io.ReadAll(outR)
	errBytes, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(outBytes), string(errBytes), err
}

func writeTestBackup(t *testing.T, path, fingerprint, exportedAt string, records map[string]bundle.DataRecord) {
	t.Helper()
	raw, err := bundle.MarshalBackup(&bundle.DataBackup{
		Schema:      bundle.DataSchemaVersion,
		Version:     bundle.DataFormatVersion,
		Fingerprint: fingerprint,
		ExportedAt:  exportedAt,
		Records:     records,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestManifestCheck(t *testing.T) {
	boardDir := filepath.Join("examples", "fullstack-board")

	out, _, err := captureRun(t, []string{"manifest", "check", boardDir})
	if err != nil {
		t.Fatalf("manifest check on FieldBoard failed: %v\noutput: %s", err, out)
	}
	if !strings.Contains(out, "FieldBoard") || !strings.Contains(out, "valid") || !strings.Contains(out, "sqlite") || !strings.Contains(out, "1 migration") {
		t.Fatalf("unexpected manifest check summary: %s", out)
	}

	out, _, err = captureRun(t, []string{"manifest", "check", "--json", boardDir})
	if err != nil {
		t.Fatalf("manifest check --json on FieldBoard failed: %v", err)
	}
	var report manifest.ValidationReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid manifest check JSON: %v\noutput: %s", err, out)
	}
	if !report.Valid || !report.HasBackend || report.DatabaseType != "sqlite" || len(report.Migrations) < 1 {
		t.Fatalf("unexpected manifest report: %+v", report)
	}

	out, _, err = captureRun(t, []string{"manifest", "check", "--lan-ip", "192.168.1.25", "--json", boardDir})
	if err != nil {
		t.Fatalf("manifest check --lan-ip --json failed: %v", err)
	}
	var lanReport manifest.ValidationReport
	if err := json.Unmarshal([]byte(out), &lanReport); err != nil {
		t.Fatalf("invalid manifest --lan-ip JSON: %v\noutput: %s", err, out)
	}
	if lanReport.GoogleProfile == nil {
		t.Fatal("expected googleProfile to be populated when --lan-ip is supplied")
	}

	// Google OAuth manifest with localhost-only allowedOrigins triggers LAN callback warning.
	dir := t.TempDir()
	siteDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(siteDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("<h1>OAuth</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	googleMan := `{
  "schema": "pocketdeploy-app/v1",
  "version": 1,
  "name": "GoogleDemo",
  "frontend": {"dir": "dist"},
  "auth": {
    "provider": "google-oauth",
    "clientIdEnv": "GOOGLE_CLIENT_ID",
    "clientSecretEnv": "GOOGLE_CLIENT_SECRET",
    "callbackPath": "/auth/callback",
    "allowedOrigins": ["http://localhost:8080"]
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "pocketdeploy.json"), []byte(googleMan), 0644); err != nil {
		t.Fatal(err)
	}
	out, _, err = captureRun(t, []string{"manifest", "check", "--lan-ip", "192.168.1.25", "--json", dir})
	if err != nil {
		t.Fatalf("google manifest check should remain valid structurally: %v", err)
	}
	var gReport manifest.ValidationReport
	if err := json.Unmarshal([]byte(out), &gReport); err != nil {
		t.Fatalf("invalid google manifest JSON: %v\noutput: %s", err, out)
	}
	if gReport.GoogleProfile == nil || !gReport.GoogleProfile.LANCallbackWarning {
		t.Fatalf("expected LANCallbackWarning=true for localhost-only allowedOrigins, got: %+v", gReport.GoogleProfile)
	}

	// Invalid manifest still emits JSON and returns an error.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "pocketdeploy.json"), []byte(`{"schema":"wrong/v0","version":9,"name":"","frontend":{"dir":"missing"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	out, _, err = captureRun(t, []string{"manifest", "check", "--json", badDir})
	if err == nil {
		t.Fatal("expected invalid manifest check to return error")
	}
	var badReport manifest.ValidationReport
	if err := json.Unmarshal([]byte(out), &badReport); err != nil {
		t.Fatalf("expected valid JSON on invalid manifest check: %v\noutput: %s", err, out)
	}
	if badReport.Valid || len(badReport.Issues) == 0 {
		t.Fatalf("expected Valid=false with issues, got: %+v", badReport)
	}
}

func TestDataMerge(t *testing.T) {
	dir := t.TempDir()
	fp := "sha256:" + strings.Repeat("a", 64)
	fpOther := "sha256:" + strings.Repeat("b", 64)

	baseVal := "v1"
	baseHash := bundle.RecordHash(baseVal, false)

	// Clean merge: unchanged local-only, incoming descendant update, incoming new key.
	localClean := filepath.Join(dir, "local-clean.json")
	incomingClean := filepath.Join(dir, "incoming-clean.json")
	mergedClean := filepath.Join(dir, "merged-clean.json")
	writeTestBackup(t, localClean, fp, "2026-12-30T10:00:00.000Z", map[string]bundle.DataRecord{
		"keep": {Value: "local", Rev: 1, UpdatedAt: "2026-12-30T09:00:00.000Z"},
		"item": {Value: baseVal, Rev: 1, UpdatedAt: "2026-12-30T09:00:00.000Z"},
	})
	writeTestBackup(t, incomingClean, fp, "2026-12-30T11:00:00.000Z", map[string]bundle.DataRecord{
		"item": {Value: "v2", Rev: 2, UpdatedAt: "2026-12-30T10:30:00.000Z", BaseHash: baseHash},
		"new":  {Value: "added", Rev: 1, UpdatedAt: "2026-12-30T10:45:00.000Z"},
	})

	out, _, err := captureRun(t, []string{"data", "merge", "--local", localClean, "--incoming", incomingClean, "-o", mergedClean})
	if err != nil {
		t.Fatalf("clean data merge failed: %v", err)
	}
	if !strings.Contains(out, "+1 added") || !strings.Contains(out, "~1 updated") || !strings.Contains(out, "=1 unchanged") || !strings.Contains(out, "!0 conflicts") {
		t.Fatalf("unexpected clean merge summary: %s", out)
	}
	mergedRaw, err := os.ReadFile(mergedClean)
	if err != nil {
		t.Fatalf("expected merged output file: %v", err)
	}
	mergedParsed, err := bundle.ParseBackup(mergedRaw)
	if err != nil {
		t.Fatalf("invalid merged backup file: %v", err)
	}
	if mergedParsed.Records["item"].Value != "v2" || mergedParsed.Records["new"].Value != "added" || mergedParsed.Records["keep"].Value != "local" {
		t.Fatalf("unexpected merged records: %+v", mergedParsed.Records)
	}

	// Refuse overwrite on existing output file.
	if _, _, err := captureRun(t, []string{"data", "merge", "--local", localClean, "--incoming", incomingClean, "-o", mergedClean}); err == nil {
		t.Fatal("data merge must refuse to overwrite an existing output file")
	}

	// Conflict detection + --fail-on-conflict + --json.
	localConflict := filepath.Join(dir, "local-conflict.json")
	incomingConflict := filepath.Join(dir, "incoming-conflict.json")
	mergedConflict := filepath.Join(dir, "merged-conflict.json")
	writeTestBackup(t, localConflict, fp, "2026-12-30T10:00:00.000Z", map[string]bundle.DataRecord{
		"shared": {Value: "local-edit", Rev: 2, UpdatedAt: "2026-12-30T10:00:00.000Z", BaseHash: baseHash},
	})
	writeTestBackup(t, incomingConflict, fp, "2026-12-30T10:05:00.000Z", map[string]bundle.DataRecord{
		"shared": {Value: "remote-edit", Rev: 2, UpdatedAt: "2026-12-30T10:05:00.000Z", BaseHash: baseHash},
	})

	out, _, err = captureRun(t, []string{"data", "merge", "--local", localConflict, "--incoming", incomingConflict, "--json"})
	if err != nil {
		t.Fatalf("conflict merge without --fail-on-conflict should succeed: %v", err)
	}
	var conflictRes bundle.MergeResult
	if err := json.Unmarshal([]byte(out), &conflictRes); err != nil {
		t.Fatalf("invalid conflict merge JSON: %v\noutput: %s", err, out)
	}
	if len(conflictRes.Conflicts) != 1 || conflictRes.Conflicts[0].Key != "shared" || conflictRes.Merged.Records["shared"].Value != "local-edit" {
		t.Fatalf("unexpected conflict merge result: %+v", conflictRes)
	}

	out, _, err = captureRun(t, []string{"data", "merge", "--local", localConflict, "--incoming", incomingConflict, "-o", mergedConflict, "--fail-on-conflict"})
	if err == nil {
		t.Fatal("expected error with --fail-on-conflict when conflicts exist")
	}
	if !strings.Contains(out, "!1 conflicts") {
		t.Fatalf("expected conflict count in summary, got: %s", out)
	}
	if _, statErr := os.Stat(mergedConflict); statErr != nil {
		t.Fatalf("expected merged file saved for inspection even on --fail-on-conflict: %v", statErr)
	}

	// Fingerprint mismatch error.
	otherFP := filepath.Join(dir, "other.json")
	writeTestBackup(t, otherFP, fpOther, "2026-12-30T10:00:00.000Z", map[string]bundle.DataRecord{})
	if _, _, err := captureRun(t, []string{"data", "merge", "--local", localClean, "--incoming", otherFP}); err == nil {
		t.Fatal("expected fingerprint mismatch error")
	}
}

func TestMCPStdioRoundTrip(t *testing.T) {
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping","params":{}}`,
	}, "\n") + "\n"

	out, stderr, err := captureRunWithStdin(t, []string{"mcp"}, input)
	if err != nil {
		t.Fatalf("mcp command failed: %v (stderr: %s)", err, stderr)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 JSON-RPC response lines, got %d:\n%s", len(lines), out)
	}

	var initResp struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Result  struct {
			ProtocolVersion string `json:"protocolVersion"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatalf("invalid initialize response: %v\nline: %s", err, lines[0])
	}
	if initResp.JSONRPC != "2.0" || initResp.ID != 1 || initResp.Result.ProtocolVersion != "2024-11-05" || initResp.Result.ServerInfo.Name != "pocketdeploy" {
		t.Fatalf("unexpected initialize response: %+v", initResp)
	}

	var listResp struct {
		ID     int `json:"id"`
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatalf("invalid tools/list response: %v\nline: %s", err, lines[1])
	}
	seen := map[string]bool{}
	for _, tool := range listResp.Result.Tools {
		seen[tool.Name] = true
	}
	for _, want := range []string{"check_site", "verify_packet", "bundle_offline_html", "validate_manifest", "deploy_site"} {
		if !seen[want] {
			t.Fatalf("missing expected MCP tool %q in response: %s", want, lines[1])
		}
	}

	var pingResp struct {
		JSONRPC string         `json:"jsonrpc"`
		ID      int            `json:"id"`
		Result  map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &pingResp); err != nil {
		t.Fatalf("invalid ping response: %v\nline: %s", err, lines[2])
	}
	if pingResp.JSONRPC != "2.0" || pingResp.ID != 3 || len(pingResp.Result) != 0 {
		t.Fatalf("unexpected ping response: %+v", pingResp)
	}

	if _, _, err := captureRun(t, []string{"mcp", "extra"}); err == nil {
		t.Fatal("mcp must reject unexpected positional arguments")
	}
}

func TestMultiPathValidation(t *testing.T) {
	dir := t.TempDir()
	site1 := writeTestSite(t, filepath.Join(dir, "s1"), `<h1>One</h1>`)
	site2 := writeTestSite(t, filepath.Join(dir, "s2"), `<h1>Two</h1>`)
	pktPath := filepath.Join(dir, "review.pocketreview")
	writeTestPacket(t, pktPath, site1)

	if _, _, err := captureRun(t, []string{"--no-open", "--packet", pktPath, site1, site2}); err == nil {
		t.Fatal("--packet combined with multiple project paths must be rejected")
	}
	if _, _, err := captureRun(t, []string{"--no-open", "--spa", site1, site2}); err == nil {
		t.Fatal("--spa combined with multiple project paths must be rejected")
	}

	tooMany := make([]string, 0, maxWorkspaceProjects+1)
	for i := 0; i < maxWorkspaceProjects+1; i++ {
		tooMany = append(tooMany, site1)
	}
	if _, _, err := captureRun(t, append([]string{"--no-open"}, tooMany...)); err == nil {
		t.Fatalf("passing %d project paths must be rejected", maxWorkspaceProjects+1)
	}
}

func TestStrictCheckConsistencyAndJSONErrors(t *testing.T) {
	dir := t.TempDir()

	// 1. fetch("./data.json") must fail check --strict identically with and without --json.
	fetchSite := writeTestSite(t, filepath.Join(dir, "fetch-site"), `<!doctype html><body><script>fetch("./data.json")</script></body>`)
	if err := os.WriteFile(filepath.Join(fetchSite, "data.json"), []byte(`{"ok":true}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := captureRun(t, []string{"check", "--strict", fetchSite}); err == nil {
		t.Fatal("check --strict must fail on relative fetch()")
	}
	out, _, err := captureRun(t, []string{"check", "--strict", "--json", fetchSite})
	if err == nil {
		t.Fatal("check --strict --json must fail on relative fetch()")
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("check --strict --json did not output valid JSON: %s", out)
	}

	// 2. Multi-page <a href="about.html"> fails offline bundle-html --strict & check --strict,
	// while hosted static site pack --strict still succeeds cleanly.
	multiSite := writeTestSite(t, filepath.Join(dir, "multi"), `<!doctype html><body><a href="about.html">About</a></body>`)
	if err := os.WriteFile(filepath.Join(multiSite, "about.html"), []byte(`<!doctype html><body>About</body>`), 0644); err != nil {
		t.Fatal(err)
	}
	zipOut := filepath.Join(dir, "multi.zip")
	if _, _, err := captureRun(t, []string{"pack", "--strict", "-o", zipOut, multiSite}); err != nil {
		t.Fatalf("hosted multi-page pack --strict should remain allowed: %v", err)
	}
	if _, _, err := captureRun(t, []string{"bundle-html", "--strict", "-o", filepath.Join(dir, "multi.html"), multiSite}); err == nil {
		t.Fatal("bundle-html --strict must reject local <a href> link")
	}

	// 3. Missing input with --json emits a parseable {"error":...} JSON object on stdout and exits non-zero.
	missingPath := filepath.Join(dir, "does-not-exist")
	for _, args := range [][]string{
		{"check", "--json", missingPath},
		{"manifest", "check", "--json", missingPath},
		{"review", "verify", "--packet", filepath.Join(dir, "missing.pocketreview"), "--json", missingPath},
	} {
		errOut, _, err := captureRun(t, args)
		if err == nil {
			t.Fatalf("%v should fail on missing path", args)
		}
		var errObj map[string]string
		if jsonErr := json.Unmarshal([]byte(errOut), &errObj); jsonErr != nil || errObj["error"] == "" {
			t.Fatalf("%v with --json must emit parseable {\"error\":...} on stdout, got: %q (err=%v)", args, errOut, jsonErr)
		}
	}

	// 4. Google OAuth manifest check distinguishes manifest valid=true from authConfigured=false.
	oauthDir := filepath.Join(dir, "oauth-app")
	oauthSite := writeTestSite(t, oauthDir, `<h1>OAuth</h1>`)
	_ = oauthSite
	oauthMan := `{
  "schema": "pocketdeploy-app/v1",
  "version": 1,
  "name": "OAuthCheck",
  "frontend": {"dir": "site"},
  "auth": {
    "provider": "google-oauth",
    "clientIdEnv": "MISSING_CLIENT_ID_XYZ",
    "clientSecretEnv": "MISSING_CLIENT_SECRET_XYZ",
    "callbackPath": "/auth/callback",
    "allowedOrigins": ["https://preview.example.org"]
  }
}`
	if err := os.WriteFile(filepath.Join(oauthDir, "pocketdeploy.json"), []byte(oauthMan), 0644); err != nil {
		t.Fatal(err)
	}
	out, _, err = captureRun(t, []string{"manifest", "check", "--lan-ip", "192.168.1.25", "--json", oauthDir})
	if err != nil {
		t.Fatalf("manifest check should return structurally valid=true: %v", err)
	}
	var vr manifest.ValidationReport
	if err := json.Unmarshal([]byte(out), &vr); err != nil {
		t.Fatal(err)
	}
	if !vr.Valid || vr.AuthConfigured || vr.GoogleProfile == nil || !vr.GoogleProfile.LANCallbackWarning {
		t.Fatalf("expected valid=true authConfigured=false lanCallbackWarning=true, got %+v", vr)
	}
}

func TestReviewVerifyAndReportPreserveOriginalBuildAcrossCycles(t *testing.T) {
	dir := t.TempDir()
	b1Dir := writeTestSite(t, filepath.Join(dir, "b1"), `<h1>Build 1</h1>`)
	b2Dir := writeTestSite(t, filepath.Join(dir, "b2"), `<h1>Build 2</h1>`)

	p1, err := bundle.FromPath(b1Dir)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := bundle.FromPath(b2Dir)
	if err != nil {
		t.Fatal(err)
	}

	pkt := packet.New("0.4.0", p2, 2, []packet.Note{{
		ID: 1, Build: 1, Resolved: true, Message: "Button alignment",
		Width: 390, Height: 844, Device: "iPhone", Created: time.Now().UTC(),
		OriginName: p1.Name, OriginFingerprint: p1.Fingerprint(), OriginBuild: 1,
	}})
	pkt.Source = &packet.OriginMeta{Name: p1.Name, Fingerprint: p1.Fingerprint(), Build: 1}
	pkt.Sources = packet.Origins(pkt)

	raw, err := packet.Marshal(pkt)
	if err != nil {
		t.Fatal(err)
	}
	pktFile := filepath.Join(dir, "attached.pocketreview")
	if err := os.WriteFile(pktFile, raw, 0644); err != nil {
		t.Fatal(err)
	}

	out, _, err := captureRun(t, []string{"review", "verify", "--packet", pktFile, "--json", b2Dir})
	if err != nil {
		t.Fatalf("review verify failed on attached target match: %v", err)
	}
	var vr packet.VerifyResult
	if err := json.Unmarshal([]byte(out), &vr); err != nil {
		t.Fatal(err)
	}
	if !vr.Matched || !vr.OriginDiffers || vr.SourceFingerprint != p1.Fingerprint() || vr.PacketFingerprint != p2.Fingerprint() {
		t.Fatalf("unexpected CLI verify provenance: %+v", vr)
	}

	reportOut := filepath.Join(dir, "report.md")
	if _, _, err := captureRun(t, []string{"review", "report", "--packet", pktFile, "--site", b2Dir, "-o", reportOut}); err != nil {
		t.Fatalf("review report failed: %v", err)
	}
	mdBytes, err := os.ReadFile(reportOut)
	if err != nil {
		t.Fatal(err)
	}
	md := string(mdBytes)
	if !strings.Contains(md, p1.Fingerprint()) || !strings.Contains(md, p2.Fingerprint()) || !strings.Contains(md, "does not confirm fixes") {
		t.Fatalf("expected original & current identities plus honest distinction in Markdown:\n%s", md)
	}
}
