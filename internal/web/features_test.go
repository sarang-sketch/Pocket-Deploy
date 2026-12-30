package web

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/packet"
)

type fullState struct {
	Revision int
	Preview  string
	Sharing  *struct {
		URL       string
		Visitors  int
		LocalOnly bool
	}
	Notes   []note
	Project struct {
		Build         int
		SPA           bool
		Sample        bool
		Name          string
		Warnings      []string
		Fingerprint   string
		Compatibility struct {
			Status         string
			MissingCount   int
			ExternalCount  int
			APICount       int
			LocalhostCount int
		}
	}
	PacketInfo *struct {
		Name        string
		Fingerprint string
		Build       int
		Status      string
		Matched     bool
		SavedAt     time.Time
	}
	PreviousBuild *struct {
		Build   int
		Preview string
		Diff    bundle.BuildDiff
	}
	FailedRequests []packet.FailedRequest
}

func requestPacketUpload(host, endpoint string, data []byte) *http.Request {
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	part, _ := m.CreateFormFile("file", "review.pocketreview")
	part.Write(data)
	m.Close()
	req, _ := http.NewRequest(http.MethodPost, host+endpoint, &buf)
	req.Header.Set("Origin", host)
	req.Header.Set("Content-Type", m.FormDataContentType())
	req.Header.Set("X-PocketDeploy", "1")
	return req
}

func TestBuildComparisonAndPreviousSnapshot(t *testing.T) {
	host, desktop := launch(t), browser()
	var state fullState

	// Import build 1 with SPA enabled.
	v1Req := requestUpload(host, "folder",
		folderFile("site/index.html", "<h1>Build 1</h1>"),
		folderFile("site/old.txt", "remove me"),
		folderFile("site/app.js", "console.log(1)"),
	)
	exchange(t, desktop, v1Req, 200, &state)
	build1Preview := state.Preview
	if state.PreviousBuild != nil {
		t.Fatalf("expected no previousBuild on fresh import, got %+v", state.PreviousBuild)
	}
	exchange(t, desktop, post(host+"/api/settings", `{"spa":true}`), 200, &state)

	// Record a host 404 on build 1; it must reset when build 2 replaces it.
	get(t, desktop, build1Preview+"missing.js?secret=1", 404, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.FailedRequests) != 1 || state.FailedRequests[0].Path != "/missing.js" || state.FailedRequests[0].Status != 404 {
		t.Fatalf("unexpected host failedRequests: %+v", state.FailedRequests)
	}

	// Update build to build 2.
	v2Req := requestUpload(host, "folder",
		folderFile("site/index.html", "<h1>Build 2 updated</h1>"),
		folderFile("site/app.js", "console.log(1)"),
		folderFile("site/new.css", "body{color:red}"),
	)
	v2Req.URL.RawQuery = "keep=1"
	exchange(t, desktop, v2Req, 200, &state)
	if state.PreviousBuild == nil {
		t.Fatal("expected previousBuild after update")
	}
	if state.PreviousBuild.Build != 1 || state.PreviousBuild.Preview != build1Preview {
		t.Fatalf("unexpected previousBuild metadata: %+v", state.PreviousBuild)
	}
	if len(state.FailedRequests) != 0 {
		t.Fatalf("expected host failedRequests to reset on update, got %+v", state.FailedRequests)
	}
	diff := state.PreviousBuild.Diff
	if len(diff.Added) != 1 || diff.Added[0] != "new.css" ||
		len(diff.Removed) != 1 || diff.Removed[0] != "old.txt" ||
		len(diff.Changed) != 1 || diff.Changed[0] != "index.html" ||
		diff.Unchanged != 1 {
		t.Fatalf("unexpected build diff: %+v", diff)
	}

	// Previous build listener serves old bytes; current serves new bytes.
	if got := string(get(t, desktop, state.PreviousBuild.Preview, 200, nil)); got != "<h1>Build 1</h1>" {
		t.Fatalf("previous preview served %q", got)
	}
	if got := string(get(t, desktop, state.Preview, 200, nil)); got != "<h1>Build 2 updated</h1>" {
		t.Fatalf("current preview served %q", got)
	}

	// Hitting a 404 on previousBuild must not pollute current failedRequests.
	get(t, desktop, state.PreviousBuild.Preview+"old-only-404.png", 404, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.FailedRequests) != 0 {
		t.Fatalf("previousBuild 404 leaked into current failedRequests: %+v", state.FailedRequests)
	}

	// Toggling SPA off on build 2 must not change build 1's snapshot SPA mode.
	exchange(t, desktop, post(host+"/api/settings", `{"spa":false}`), 200, &state)
	reqSPAOld, _ := http.NewRequest("GET", state.PreviousBuild.Preview+"route", nil)
	reqSPAOld.Header.Set("Accept", "text/html")
	if got := string(exchange(t, desktop, reqSPAOld, 200, nil)); got != "<h1>Build 1</h1>" {
		t.Fatalf("previous snapshot lost its SPA setting, got %q", got)
	}
	reqSPANew, _ := http.NewRequest("GET", state.Preview+"route", nil)
	reqSPANew.Header.Set("Accept", "text/html")
	exchange(t, desktop, reqSPANew, 404, nil)

	// Start fresh clears previousBuild, failedRequests, and closes old prev listener.
	oldPrevURL := state.PreviousBuild.Preview
	exchange(t, desktop, requestFile(host, "fresh.html", "<h1>Fresh</h1>"), 200, &state)
	if state.PreviousBuild != nil || len(state.FailedRequests) != 0 {
		t.Fatalf("expected fresh import to clear previousBuild and failedRequests: %+v", state)
	}
	if resp, err := desktop.Get(oldPrevURL); err == nil {
		resp.Body.Close()
		t.Fatal("previous build listener still reachable after fresh import")
	}
}

func TestBuildUpdateRotatesPrevAndRefreshesPacketMatch(t *testing.T) {
	host, desktop := launch(t), browser()
	var state fullState
	exchange(t, desktop, requestFile(host, "v1.html", "<p>v1</p>"), 200, &state)
	v1Preview := state.Preview
	pktBytes := get(t, desktop, host+"/api/packet", 200, nil)
	exchange(t, desktop, requestPacketUpload(host, "/api/packet/import", pktBytes), 200, &state)
	if state.PacketInfo == nil || !state.PacketInfo.Matched || state.PacketInfo.Status != "match" {
		t.Fatalf("expected matched packetInfo, got %+v", state.PacketInfo)
	}

	// Update to v2: packetInfo stays visible but Matched flips honestly to false.
	v2 := requestFile(host, "v2.html", "<p>v2</p>")
	v2.URL.RawQuery = "keep=1"
	exchange(t, desktop, v2, 200, &state)
	if state.PacketInfo == nil || state.PacketInfo.Matched || state.PacketInfo.Status != "mismatch" {
		t.Fatalf("expected mismatch after build update, got %+v", state.PacketInfo)
	}
	v2Preview := state.Preview

	// Update to v3: v1 listener is closed and previousBuild rotates to v2.
	v3 := requestFile(host, "v3.html", "<p>v3</p>")
	v3.URL.RawQuery = "keep=1"
	exchange(t, desktop, v3, 200, &state)
	if state.PreviousBuild == nil || state.PreviousBuild.Build != 2 || state.PreviousBuild.Preview != v2Preview {
		t.Fatalf("expected previousBuild to rotate to build 2, got %+v", state.PreviousBuild)
	}
	if resp, err := desktop.Get(v1Preview); err == nil {
		resp.Body.Close()
		t.Fatal("build 1 listener should have closed after rotating to build 3")
	}
}

func TestGuestDiagnosticsIsolationAndNoteContext(t *testing.T) {
	host, desktop, guestA, guestB := launch(t), browser(), browser(), browser()
	var state fullState
	exchange(t, desktop, post(host+"/api/start", `{"ip":"127.0.0.1"}`), 200, &state)
	link := state.Sharing.URL
	base, _, _ := strings.Cut(link, "/join/")

	// Unauthenticated diagnostics request must fail.
	get(t, guestA, base+"/_pd/diagnostics", 403, nil)

	get(t, guestA, link, 200, nil)
	get(t, guestB, link, 200, nil)
	var guestState struct{ Preview string }
	get(t, guestA, base+"/_pd/state", 200, &guestState)

	// Guest A hits missing.js twice with a secret query string and fragment.
	get(t, guestA, guestState.Preview+"missing.js?token=supersecret#section", 404, nil)
	get(t, guestA, guestState.Preview+"missing.js?token=othersecret", 404, nil)
	// Guest B hits a different missing resource.
	get(t, guestB, guestState.Preview+"other.css?key=private", 404, nil)

	var diagA, diagB struct {
		FailedRequests []packet.FailedRequest `json:"failedRequests"`
	}
	rawA := get(t, guestA, base+"/_pd/diagnostics", 200, &diagA)
	rawB := get(t, guestB, base+"/_pd/diagnostics", 200, &diagB)
	if strings.Contains(string(rawA), "supersecret") || strings.Contains(string(rawA), "other.css") {
		t.Fatalf("guest A diagnostics leaked query or guest B path: %s", rawA)
	}
	if len(diagA.FailedRequests) != 1 || diagA.FailedRequests[0] != (packet.FailedRequest{Path: "/missing.js", Status: 404, Count: 2}) {
		t.Fatalf("unexpected guest A diagnostics: %+v", diagA.FailedRequests)
	}
	if strings.Contains(string(rawB), "private") || strings.Contains(string(rawB), "missing.js") {
		t.Fatalf("guest B diagnostics leaked query or guest A path: %s", rawB)
	}
	if len(diagB.FailedRequests) != 1 || diagB.FailedRequests[0] != (packet.FailedRequest{Path: "/other.css", Status: 404, Count: 1}) {
		t.Fatalf("unexpected guest B diagnostics: %+v", diagB.FailedRequests)
	}

	// Validation errors.
	exchange(t, guestA, post(base+"/_pd/notes", `{"message":"Bad cat","width":320,"height":640,"category":"urgent"}`), 400, nil)
	longSteps := strings.Repeat("a", packet.MaxStepsRunes+1)
	exchange(t, guestA, post(base+"/_pd/notes", `{"message":"Long steps","width":320,"height":640,"steps":"`+longSteps+`"}`), 400, nil)
	exchange(t, guestA, post(base+"/_pd/notes", `{"message":"Bad load","width":320,"height":640,"includeDiagnostics":true,"loadTimeMs":-5}`), 400, nil)

	// Opt-out (includeDiagnostics: false) omits diagnostics even after 404s.
	note1 := `{"message":"Button misaligned","width":390,"height":844,"route":"/checkout?session=abc#top","category":"VISUAL","steps":"  Tap Pay  ","includeDiagnostics":false,"loadTimeMs":999,"pixelRatio":3}`
	exchange(t, guestA, post(base+"/_pd/notes", note1), 200, nil)
	// Opt-in on guest B attaches ONLY guest B's failed requests.
	note2 := `{"message":"Style missing","width":390,"height":844,"route":"/cart?coupon=vip","category":"interaction","steps":"Open cart","includeDiagnostics":true,"loadTimeMs":420,"pixelRatio":2}`
	exchange(t, guestB, post(base+"/_pd/notes", note2), 200, nil)

	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.Notes) != 2 {
		t.Fatalf("expected 2 notes, got %d", len(state.Notes))
	}
	// Notes are newest-first.
	withDiag := state.Notes[0]
	withoutDiag := state.Notes[1]
	if withoutDiag.Route != "/checkout" || withoutDiag.Category != "visual" || withoutDiag.Steps != "Tap Pay" || withoutDiag.Diagnostics != nil {
		t.Fatalf("unexpected opt-out note: %+v", withoutDiag)
	}
	if withDiag.Route != "/cart" || withDiag.Category != "interaction" || withDiag.Diagnostics == nil {
		t.Fatalf("unexpected opt-in note: %+v", withDiag)
	}
	if withDiag.Diagnostics.LoadTimeMs != 420 || withDiag.Diagnostics.PixelRatio != 2 ||
		len(withDiag.Diagnostics.FailedRequests) != 1 || withDiag.Diagnostics.FailedRequests[0].Path != "/other.css" {
		t.Fatalf("unexpected attached diagnostics: %+v", withDiag.Diagnostics)
	}
}

func TestHostDiagnosticsClear(t *testing.T) {
	host, desktop := launch(t), browser()
	var state fullState
	get(t, desktop, host+"/api/state", 200, &state)
	get(t, desktop, state.Preview+"nope.js?tok=xyz", 404, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.FailedRequests) != 1 || state.FailedRequests[0].Path != "/nope.js" {
		t.Fatalf("expected sanitized host 404, got %+v", state.FailedRequests)
	}

	// Origin guard and stale revision check.
	badOrigin := post(host+"/api/diagnostics/clear", "{}")
	badOrigin.Header.Set("Origin", "http://evil.invalid")
	exchange(t, desktop, badOrigin, 403, nil)

	stale := post(host+"/api/diagnostics/clear", "{}")
	stale.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision-1))
	exchange(t, desktop, stale, 409, nil)

	clearReq := post(host+"/api/diagnostics/clear", "{}")
	clearReq.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision))
	exchange(t, desktop, clearReq, 200, &state)
	if len(state.FailedRequests) != 0 {
		t.Fatalf("expected cleared host failedRequests, got %+v", state.FailedRequests)
	}
}

func TestPacketRoundTripInspectImportAndReport(t *testing.T) {
	host, desktop, guest := launch(t), browser(), browser()
	var state fullState
	const siteHTML = `<!doctype html><html><body>UNIQUE_SOURCE_SENTINEL</body></html>`
	exchange(t, desktop, requestFile(host, "alpha.html", siteHTML), 200, &state)
	exchange(t, desktop, post(host+"/api/start", `{"ip":"127.0.0.1"}`), 200, &state)
	link := state.Sharing.URL
	base, _, _ := strings.Cut(link, "/join/")
	get(t, guest, link, 200, nil)
	exchange(t, guest, post(base+"/_pd/notes", `{"message":"Fix heading","width":375,"height":667,"route":"/about?ref=1","category":"content","steps":"Scroll down","includeDiagnostics":true,"loadTimeMs":150,"pixelRatio":2}`), 200, nil)
	get(t, desktop, host+"/api/state", 200, &state)

	// Export packet and verify privacy invariants.
	resp, err := desktop.Get(host + "/api/packet")
	if err != nil {
		t.Fatal(err)
	}
	pktData, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /api/packet failed: %d %v", resp.StatusCode, err)
	}
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err != nil || params["filename"] != "alpha"+packet.Extension {
		t.Fatalf("unexpected packet Content-Disposition: %q (%v)", resp.Header.Get("Content-Disposition"), err)
	}
	if strings.Contains(string(pktData), "/join/") || strings.Contains(string(pktData), "UNIQUE_SOURCE_SENTINEL") || strings.Contains(string(pktData), "pd_") {
		t.Fatalf("packet leaked sensitive content: %s", pktData)
	}
	pkt, err := packet.Parse(pktData)
	if err != nil {
		t.Fatalf("exported packet failed Parse: %v", err)
	}

	// Inspect does not mutate state or revision.
	revBefore := state.Revision
	var inspected struct {
		Packet       *packet.Packet      `json:"packet"`
		Verification packet.VerifyResult `json:"verification"`
	}
	exchange(t, desktop, requestPacketUpload(host, "/api/packet/inspect", pktData), 200, &inspected)
	if !inspected.Verification.Matched || inspected.Verification.Status != "match" || inspected.Packet.Project.Name != "alpha" {
		t.Fatalf("unexpected inspect response: %+v", inspected)
	}
	get(t, desktop, host+"/api/state", 200, &state)
	if state.Revision != revBefore {
		t.Fatal("inspect mutated server revision")
	}

	// Origin check on packet endpoints.
	badInspect := requestPacketUpload(host, "/api/packet/inspect", pktData)
	badInspect.Header.Del("X-PocketDeploy")
	exchange(t, desktop, badInspect, 403, nil)

	// Load a different project -> inspect shows mismatch, import rejects with 409.
	exchange(t, desktop, requestFile(host, "beta.html", "<h1>Beta</h1>"), 200, &state)
	exchange(t, desktop, requestPacketUpload(host, "/api/packet/inspect", pktData), 200, &inspected)
	if inspected.Verification.Matched || inspected.Verification.Status != "mismatch" {
		t.Fatalf("expected mismatch inspect, got %+v", inspected.Verification)
	}
	var mismatchResp struct {
		Error        string              `json:"error"`
		Verification packet.VerifyResult `json:"verification"`
	}
	exchange(t, desktop, requestPacketUpload(host, "/api/packet/import", pktData), 409, &mismatchResp)
	if mismatchResp.Verification.Status != "mismatch" || mismatchResp.Error == "" {
		t.Fatalf("unexpected mismatch error body: %+v", mismatchResp)
	}

	// Attach mismatched packet explicitly.
	exchange(t, desktop, requestPacketUpload(host, "/api/packet/import?mode=attach", pktData), 200, &state)
	if len(state.Notes) != 1 || state.Notes[0].Message != "Fix heading" || state.PacketInfo == nil || state.PacketInfo.Matched || state.PacketInfo.Status != "mismatch" {
		t.Fatalf("unexpected state after attach import: %+v", state)
	}

	// Markdown report includes route, category, steps, verification, and fingerprint.
	reportResp, err := desktop.Get(host + "/api/report")
	if err != nil {
		t.Fatal(err)
	}
	reportBytes, _ := io.ReadAll(reportResp.Body)
	reportResp.Body.Close()
	if reportResp.StatusCode != 200 {
		t.Fatalf("GET /api/report status %d", reportResp.StatusCode)
	}
	md := string(reportBytes)
	for _, want := range []string{
		"Project fingerprint: " + state.Project.Fingerprint,
		"Verification: Mismatch",
		"Route: /about",
		"Category: Content",
		"Scroll down",
		"Load time: 150 ms",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report missing %q:\n%s", want, md)
		}
	}

	// Re-open alpha, verify stale revision 409, then exact match import.
	exchange(t, desktop, requestFile(host, "alpha.html", siteHTML), 200, &state)
	staleImport := requestPacketUpload(host, "/api/packet/import", pktData)
	staleImport.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision-1))
	exchange(t, desktop, staleImport, 409, nil)

	okImport := requestPacketUpload(host, "/api/packet/import", pktData)
	okImport.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision))
	exchange(t, desktop, okImport, 200, &state)
	if state.PacketInfo == nil || !state.PacketInfo.Matched || state.PacketInfo.Status != "match" || len(state.Notes) != 1 {
		t.Fatalf("unexpected state after matching import: %+v", state)
	}

	// New note ID after import must not collide with imported note ID (pkt.Notes[0].ID == 1).
	exchange(t, desktop, post(host+"/api/solo", "{}"), 200, &state)
	get(t, guest, state.Sharing.URL, 200, nil)
	soloBase, _, _ := strings.Cut(state.Sharing.URL, "/join/")
	exchange(t, guest, post(soloBase+"/_pd/notes", `{"message":"Second note","width":375,"height":667}`), 200, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.Notes) != 2 || state.Notes[0].ID == state.Notes[1].ID || state.Notes[0].ID <= pkt.Notes[0].ID {
		t.Fatalf("expected non-colliding incremented note ID, got %+v", state.Notes)
	}
}

func TestServerLoadPacketDirect(t *testing.T) {
	projA, err := bundle.Load("a.html", []byte("<h1>A</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	projB, err := bundle.Load("b.html", []byte("<h1>B</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New("test", 0, projA)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	pkt := packet.New("test", projB, 3, []packet.Note{
		{
			ID:      7,
			Build:   3,
			Message: "Original",
			Width:   360,
			Height:  640,
			Spot:    &packet.Spot{X: 10, Y: 20},
			Device:  "iPhone",
			Created: time.Now().UTC(),
			Diagnostics: &packet.DiagnosticSummary{
				FailedRequests: []packet.FailedRequest{{Path: "/a.js", Status: 404, Count: 1}},
				LoadTimeMs:     120,
			},
		},
	})
	if _, err := s.LoadPacket(pkt, false); err == nil {
		t.Fatal("expected LoadPacket to reject mismatch when allowMismatch=false")
	}
	res, err := s.LoadPacket(pkt, true)
	if err != nil || res.Matched || res.Status != "mismatch" {
		t.Fatalf("unexpected LoadPacket result: res=%+v err=%v", res, err)
	}
	// Mutating caller's packet must not affect server state (deep clone check).
	pkt.Notes[0].Message = "Mutated"
	pkt.Notes[0].Spot.X = 99
	pkt.Notes[0].Diagnostics.FailedRequests[0].Path = "/mutated"
	s.mu.Lock()
	if s.nextID != 7 || s.notes[0].Message != "Original" || s.notes[0].Spot.X != 10 || s.notes[0].Diagnostics.FailedRequests[0].Path != "/a.js" {
		s.mu.Unlock()
		t.Fatalf("LoadPacket did not deep-clone notes or update nextID: nextID=%d notes=%+v", s.nextID, s.notes)
	}
	s.mu.Unlock()

	// Empty notes keep non-nil slice and reset nextID.
	empty := packet.New("test", projA, 1, nil)
	res, err = s.LoadPacket(empty, false)
	if err != nil || !res.Matched {
		t.Fatalf("unexpected empty LoadPacket result: res=%+v err=%v", res, err)
	}
	s.mu.Lock()
	if s.notes == nil || len(s.notes) != 0 || s.nextID != 0 {
		s.mu.Unlock()
		t.Fatalf("expected non-nil empty notes slice and nextID=0, got %#v nextID=%d", s.notes, s.nextID)
	}
	s.mu.Unlock()
}

func TestCompatibilityAndSingleFileExport(t *testing.T) {
	host, desktop := launch(t), browser()
	var state fullState
	page := `<!doctype html><html><head><link rel="stylesheet" href="app.css"></head><body><h1>Hello</h1><img src="missing.png"><script src="https://cdn.example.com/lib.js"></script><script>fetch("/api/items")</script></body></html>`
	req := requestUpload(host, "folder",
		folderFile("demo/index.html", page),
		folderFile("demo/app.css", "body{background:#fff}"),
		folderFile("demo/data.json", `{"ok":true}`),
	)
	exchange(t, desktop, req, 200, &state)

	var compat bundle.CompatibilityReport
	get(t, desktop, host+"/api/compatibility", 200, &compat)
	if compat.Fingerprint != state.Project.Fingerprint ||
		len(compat.MissingAssets) != state.Project.Compatibility.MissingCount ||
		len(compat.ExternalHosts) != state.Project.Compatibility.ExternalCount ||
		len(compat.APIRefs) != state.Project.Compatibility.APICount ||
		compat.Status != state.Project.Compatibility.Status {
		t.Fatalf("compatibility mismatch: state=%+v report=%+v", state.Project.Compatibility, compat)
	}
	if len(compat.MissingAssets) == 0 || len(compat.ExternalHosts) == 0 {
		t.Fatalf("expected missing asset and external host findings: %+v", compat)
	}

	// Default offline export succeeds with attachment header.
	resp, err := desktop.Get(host + "/api/export-html")
	if err != nil {
		t.Fatal(err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(htmlBytes), "Hello") {
		t.Fatalf("unexpected export-html response: %d", resp.StatusCode)
	}
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err != nil || params["filename"] != "demo-offline.html" {
		t.Fatalf("unexpected export-html Content-Disposition: %q (%v)", resp.Header.Get("Content-Disposition"), err)
	}

	// Report endpoint (portable=1 and strict=1).
	var htmlReport struct {
		Error  string                  `json:"error"`
		Report bundle.SingleFileReport `json:"report"`
	}
	get(t, desktop, host+"/api/export-html-report?portable=1", 200, &htmlReport)
	if !htmlReport.Report.PortableDataIncluded || htmlReport.Error != "" {
		t.Fatalf("unexpected portable report: %+v", htmlReport)
	}
	get(t, desktop, host+"/api/export-html-report?strict=1", 200, &htmlReport)
	if htmlReport.Error == "" {
		t.Fatalf("expected strict error in report preview, got %+v", htmlReport)
	}

	// Actual strict export returns 400 with error and report.
	rawStrict := get(t, desktop, host+"/api/export-html?strict=1", 400, &htmlReport)
	if htmlReport.Error == "" || len(htmlReport.Report.UnembeddedAssets)+len(htmlReport.Report.ExternalRefs)+len(htmlReport.Report.APIRefs) == 0 {
		t.Fatalf("unexpected strict export 400 response: %s", rawStrict)
	}

	// Clean self-contained site succeeds with ?portable=1 and ?strict=1.
	exchange(t, desktop, requestFile(host, "clean.html", "<!doctype html><html><body>Clean</body></html>"), 200, &state)
	resp, err = desktop.Get(host + "/api/export-html?strict=1&portable=1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Clean") {
		t.Fatalf("expected clean strict+portable export to succeed, got %d: %s", resp.StatusCode, body)
	}

	// Verify /api/export uses SafeFilename.
	expResp, err := desktop.Get(host + "/api/export")
	if err != nil {
		t.Fatal(err)
	}
	expResp.Body.Close()
	if _, params, err := mime.ParseMediaType(expResp.Header.Get("Content-Disposition")); err != nil || params["filename"] != bundle.SafeFilename("clean")+".zip" {
		t.Fatalf("unexpected export filename: %q (%v)", expResp.Header.Get("Content-Disposition"), err)
	}
}

func TestSafeExportFilenameSanitized(t *testing.T) {
	p, err := bundle.Load("safe.html", []byte("<h1>Safe</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "CON:bad/name"
	s, err := New("test", 0, p)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	t.Cleanup(func() {
		s.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	resp, err := browser().Get(s.host.url + "/api/export")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	want := bundle.SafeFilename(p.Name) + ".zip"
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err != nil || params["filename"] != want {
		t.Fatalf("got filename %v, want %q (%v)", params["filename"], want, err)
	}
	var decoded json.RawMessage
	get(t, browser(), s.host.url+"/api/compatibility", 200, &decoded)
}

func TestPacketImportConcurrencyMergeExactResumeAndOfflineSandbox(t *testing.T) {
	const siteHTML = `<!doctype html><html><body><h1>Build 2</h1><script>console.log("ok")</script></body></html>`
	p1, err := bundle.Load("site.html", []byte(siteHTML))
	if err != nil {
		t.Fatal(err)
	}
	p1.SPA = true
	_, host := startServerForTest(t, p1)
	desktop, guest := browser(), browser()

	var state fullState
	exchange(t, desktop, post(host+"/api/solo", "{}"), 200, &state)
	get(t, guest, state.Sharing.URL, 200, nil)
	base, _, _ := strings.Cut(state.Sharing.URL, "/join/")

	// Guest submission idempotency via clientId (immediate retry inside 1s window does not duplicate).
	dupPayload := `{"message":"Idempotent note","width":390,"height":800,"clientId":"req-abc-1"}`
	exchange(t, guest, post(base+"/_pd/notes", dupPayload), 200, nil)
	var dupResp struct {
		OK        bool `json:"ok"`
		Duplicate bool `json:"duplicate"`
	}
	exchange(t, guest, post(base+"/_pd/notes", dupPayload), 200, &dupResp)
	if !dupResp.OK || !dupResp.Duplicate {
		t.Fatalf("expected duplicate=true on retried clientId, got %+v", dupResp)
	}
	// Distinct clientId still creates a second note after 1s rate limit.
	time.Sleep(1100 * time.Millisecond)
	exchange(t, guest, post(base+"/_pd/notes", `{"message":"Second distinct note","width":390,"height":800,"clientId":"req-abc-2"}`), 200, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.Notes) != 2 {
		t.Fatalf("expected 2 notes after dedup + second note, got %d", len(state.Notes))
	}

	// Save packet at Build 1, then send a 3rd note while confirmation dialog is simulated open.
	inspectRevision := strconv.Itoa(state.Revision)
	pktData := get(t, desktop, host+"/api/packet", 200, nil)
	time.Sleep(1100 * time.Millisecond)
	exchange(t, guest, post(base+"/_pd/notes", `{"message":"Third note in flight","width":390,"height":800}`), 200, nil)

	// Stale revision on packet import must return 409 and preserve all 3 notes.
	staleImport := requestPacketUpload(host, "/api/packet/import?mode=exact&action=replace", pktData)
	staleImport.Header.Set("X-PocketDeploy-Revision", inspectRevision)
	exchange(t, desktop, staleImport, 409, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.Notes) != 3 {
		t.Fatalf("stale packet import dropped live note; have %d notes", len(state.Notes))
	}

	// Merge action appends incoming notes with fresh distinct IDs and keeps existing 3 notes.
	mergeReq := requestPacketUpload(host, "/api/packet/import?mode=exact&action=merge", pktData)
	mergeReq.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision))
	exchange(t, desktop, mergeReq, 200, &state)
	if len(state.Notes) != 5 {
		t.Fatalf("expected 5 merged notes (3 existing + 2 incoming), got %d", len(state.Notes))
	}
	seenIDs := map[int]bool{}
	for _, n := range state.Notes {
		if seenIDs[n.ID] {
			t.Fatalf("duplicate note ID %d after packet merge", n.ID)
		}
		seenIDs[n.ID] = true
	}

	// Exact-match LoadPacketWithOptions restores Build 2 and SPA=true, and next update becomes Build 3.
	freshProj, err := bundle.Load("fresh.html", []byte(siteHTML))
	if err != nil {
		t.Fatal(err)
	}
	s2, host2 := startServerForTest(t, freshProj)
	b2Pkt := packet.New("test", freshProj, 2, state.Notes[:1])
	b2Pkt.Project.SPA = true
	if res, err := s2.LoadPacketWithOptions(b2Pkt, PacketLoadOptions{}); err != nil || !res.Matched {
		t.Fatalf("expected exact resume match: res=%+v err=%v", res, err)
	}
	var st2 fullState
	get(t, desktop, host2+"/api/state", 200, &st2)
	if st2.Project.Build != 2 || !st2.Project.SPA {
		t.Fatalf("expected resumed Build 2 + SPA=true, got %+v", st2.Project)
	}
	update := requestFile(host2, "fresh.html", "<h1>Build 3</h1>")
	update.URL.RawQuery = "keep=1"
	exchange(t, desktop, update, 200, &st2)
	if st2.Project.Build != 3 || !st2.Project.SPA {
		t.Fatalf("expected next update after Build 2 resume to be Build 3 with SPA=true, got %+v", st2.Project)
	}

	// Offline sandbox test endpoint serves only "/" with strict connect-src 'none' CSP and 404 elsewhere.
	var offlineResp struct {
		URL    string                  `json:"url"`
		Report bundle.SingleFileReport `json:"report"`
	}
	exchange(t, desktop, post(host2+"/api/offline-test", `{"portable":true}`), 200, &offlineResp)
	if !strings.HasPrefix(offlineResp.URL, "http://127.0.0.1:") || !offlineResp.Report.PortableDataIncluded {
		t.Fatalf("unexpected /api/offline-test response: %+v", offlineResp)
	}
	resp, err := desktop.Get(offlineResp.URL)
	if err != nil {
		t.Fatal(err)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(csp, "connect-src 'none'") {
		t.Fatalf("offline sandbox status=%d csp=%q", resp.StatusCode, csp)
	}
	get(t, desktop, offlineResp.URL+"missing.json", 404, nil)
}

func TestEditedRetryConflictAndAttachedPacketTwoCycles(t *testing.T) {
	b1, err := bundle.Load("b1.html", []byte(`<!doctype html><h1>Site Build 1</h1><a href="checkout.html">Go</a>`))
	if err != nil {
		t.Fatal(err)
	}
	b2, err := bundle.Load("b2.html", []byte(`<!doctype html><h1>Site Build 2</h1>`))
	if err != nil {
		t.Fatal(err)
	}
	b3, err := bundle.Load("b3.html", []byte(`<!doctype html><h1>Site Build 3</h1>`))
	if err != nil {
		t.Fatal(err)
	}

	// Part A: Same clientId deduplicates identical content, but rejects modified text/route/steps/spot with 409.
	s1, host1 := startServerForTest(t, b1)
	desktop := browser()
	guest := browser()
	var st1 fullState
	exchange(t, desktop, post(host1+"/api/solo", "{}"), 200, &st1)
	get(t, guest, st1.Sharing.URL, 200, nil)
	base, _, _ := strings.Cut(st1.Sharing.URL, "/join/")

	origPayload := `{"message":"Initial note","width":390,"height":844,"route":"/checkout.html","steps":"1. Open","spot":{"x":50,"y":60},"clientId":"retry-edit-id"}`
	exchange(t, guest, post(base+"/_pd/notes", origPayload), 200, nil)
	// Exact unchanged retry returns duplicate=true even within 1s window.
	var dupResp struct {
		OK        bool `json:"ok"`
		Duplicate bool `json:"duplicate"`
	}
	exchange(t, guest, post(base+"/_pd/notes", origPayload), 200, &dupResp)
	if !dupResp.OK || !dupResp.Duplicate {
		t.Fatalf("expected duplicate=true on unchanged retry, got %+v", dupResp)
	}
	// Editing message, route, steps, or spot with the SAME clientId must NOT return 200 duplicate.
	time.Sleep(1100 * time.Millisecond)
	for _, mutated := range []string{
		`{"message":"Initial note with edit","width":390,"height":844,"route":"/checkout.html","steps":"1. Open","spot":{"x":50,"y":60},"clientId":"retry-edit-id"}`,
		`{"message":"Initial note","width":390,"height":844,"route":"/other.html","steps":"1. Open","spot":{"x":50,"y":60},"clientId":"retry-edit-id"}`,
		`{"message":"Initial note","width":390,"height":844,"route":"/checkout.html","steps":"1. Edited step","spot":{"x":50,"y":60},"clientId":"retry-edit-id"}`,
		`{"message":"Initial note","width":390,"height":844,"route":"/checkout.html","steps":"1. Open","spot":{"x":80,"y":60},"clientId":"retry-edit-id"}`,
	} {
		exchange(t, guest, post(base+"/_pd/notes", mutated), 409, nil)
	}
	// Sending edited note with a fresh clientId succeeds so both notes exist on host.
	exchange(t, guest, post(base+"/_pd/notes", `{"message":"Initial note with edit","width":390,"height":844,"clientId":"retry-fresh-id"}`), 200, nil)

	// Part B: Save Build 1 packet -> attach to Build 2 -> save P2 -> reopen P2 on Build 2 -> save P3 -> reopen P3 on Build 3!
	pkt1Bytes := get(t, desktop, host1+"/api/packet", 200, nil)
	pkt1, err := packet.Parse(pkt1Bytes)
	if err != nil {
		t.Fatal(err)
	}
	s1.Close()

	s2, host2 := startServerForTest(t, b2)
	exchange(t, desktop, requestPacketUpload(host2, "/api/packet/import?mode=attach", pkt1Bytes), 200, nil)
	pkt2Bytes := get(t, desktop, host2+"/api/packet", 200, nil)
	pkt2, err := packet.Parse(pkt2Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if pkt2.Source == nil || pkt2.Source.Fingerprint != pkt1.Project.Fingerprint || pkt2.Source.Build != 1 {
		t.Fatalf("expected P2 to preserve Build 1 source %s, got %+v", pkt1.Project.Fingerprint, pkt2.Source)
	}
	s2.Close()

	// Cycle 2: reopen P2 on identical Build 2, then save P3 on Build 3.
	s2b, host2b := startServerForTest(t, b2)
	if res, err := s2b.LoadPacketWithOptions(pkt2, PacketLoadOptions{AllowMismatch: false}); err != nil || !res.Matched || !res.OriginDiffers {
		t.Fatalf("expected Cycle 2 match against b2 target with OriginDiffers=true: res=%+v err=%v", res, err)
	}
	var st2b fullState
	get(t, desktop, host2b+"/api/state", 200, &st2b)
	if st2b.PacketInfo == nil || st2b.PacketInfo.Fingerprint != pkt1.Project.Fingerprint {
		t.Fatalf("expected live dashboard packetInfo to keep original fp1 %s, got %+v", pkt1.Project.Fingerprint, st2b.PacketInfo)
	}
	report2 := string(get(t, desktop, host2b+"/api/report", 200, nil))
	if !strings.Contains(report2, pkt1.Project.Fingerprint) || !strings.Contains(report2, "Original reviewed build:") {
		t.Fatalf("expected Cycle 2 Markdown report to contain original Build 1 identity %s:\n%s", pkt1.Project.Fingerprint, report2)
	}
	s2b.Close()

	s3, host3 := startServerForTest(t, b3)
	exchange(t, desktop, requestPacketUpload(host3, "/api/packet/import?mode=attach", pkt2Bytes), 200, nil)
	pkt3Bytes := get(t, desktop, host3+"/api/packet", 200, nil)
	pkt3, err := packet.Parse(pkt3Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if pkt3.Source == nil || pkt3.Source.Fingerprint != pkt1.Project.Fingerprint {
		t.Fatalf("expected Cycle 2 resave P3 to still carry Build 1 fp1 %s, got %+v", pkt1.Project.Fingerprint, pkt3.Source)
	}
	if len(pkt3.Notes) != 2 || pkt3.Notes[0].OriginFingerprint != pkt1.Project.Fingerprint {
		t.Fatalf("expected note origins retained after 2 cycles: %+v", pkt3.Notes)
	}
	s3.Close()
}
