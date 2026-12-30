package web

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"pocketdeploy/internal/bundle"
)

// Run the actual listeners on loopback, including both guest origins. Tests
// don't require a LAN or expose a share outside the test machine.
func launch(t *testing.T) string {
	return launchWithNetworks(t, []network{{"Test", "127.0.0.1"}})
}

func launchWithNetworks(t *testing.T, networks []network) string {
	t.Helper()
	server, err := New("test", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.listNetworks = func() []network { return networks }
	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	t.Cleanup(func() {
		server.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return server.host.url
}

type dashboardState struct {
	Revision int
	Preview  string
	Sharing  *struct {
		URL       string
		Visitors  int
		LocalOnly bool
	}
	Notes   []note
	Project struct {
		Build    int
		SPA      bool
		Sample   bool
		Name     string
		Warnings []string
	}
}

func TestRetestBuild(t *testing.T) {
	host, desktop, guest := launch(t), browser(), browser()
	var state dashboardState
	exchange(t, desktop, requestFile(host, "one.html", "<p>Original</p>"), 200, &state)
	exchange(t, desktop, post(host+"/api/settings", `{"spa":true}`), 200, nil)
	exchange(t, desktop, post(host+"/api/solo", "{}"), 200, &state)
	first, link := state.Preview, state.Sharing.URL
	base, _, _ := strings.Cut(link, "/join/")
	get(t, guest, link, 200, nil)
	stale := strconv.Itoa(state.Revision)
	exchange(t, guest, post(base+"/_pd/notes", `{"message":"Add a price","width":320,"height":640,"spot":{"x":42,"y":99}}`), 200, nil)

	// A reviewer can post while the host's confirmation dialog is open.
	for _, req := range []*http.Request{post(host+"/api/clear", "{}"), requestFile(host, "oops.html", "Wrong")} {
		req.Header.Set("X-PocketDeploy-Revision", stale)
		exchange(t, desktop, req, 409, nil)
	}
	unchanged := requestFile(host, "renamed.html", "<p>Original</p>")
	unchanged.URL.RawQuery = "keep=1"
	exchange(t, desktop, unchanged, 400, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if state.Sharing == nil || state.Sharing.URL != link || state.Preview != first || len(state.Notes) != 1 || state.Project.Build != 1 {
		t.Fatal("rejected update disrupted the review")
	}
	update := requestFile(host, "two.html", "<p>Price: $12</p>")
	update.URL.RawQuery = "keep=1"
	update.Header.Set("X-PocketDeploy-Revision", strconv.Itoa(state.Revision))
	exchange(t, desktop, update, 200, &state)
	if state.Preview == first || state.Sharing != nil || state.Project.Build != 2 || !state.Project.SPA ||
		len(state.Notes) != 1 || state.Notes[0].Build != 1 || state.Notes[0].Spot == nil || *state.Notes[0].Spot != (spot{X: 42, Y: 99}) {
		t.Fatalf("unexpected updated review: %+v", state)
	}
	if got := string(get(t, desktop, state.Preview, 200, nil)); got != "<p>Price: $12</p>" {
		t.Fatal("old site still served")
	}
	if resp, err := guest.Get(link); err == nil {
		resp.Body.Close()
		t.Fatal("update left a previous invitation active")
	}
	for _, resolved := range []bool{true, false} {
		body := `{"id":1,"resolved":` + strconv.FormatBool(resolved) + "}"
		exchange(t, desktop, post(host+"/api/resolve", body), 200, nil)
		get(t, browser(), host+"/api/state", 200, &state)
		if state.Notes[0].Resolved != resolved {
			t.Fatal("status was not saved on the host")
		}
	}
	exchange(t, desktop, requestFile(host, "other.html", "<p>Start over</p>"), 200, &state)
	if len(state.Notes) != 0 || state.Project.Build != 1 || state.Project.SPA {
		t.Fatal("fresh project inherited the previous review")
	}
}

func browser() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, Timeout: 5 * time.Second}
}

func exchange(t *testing.T, client *http.Client, req *http.Request, status int, dst any) []byte {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Fatalf("%s: got %d, want %d: %.180s (%v)", req.URL.Path, resp.StatusCode, status, b, err)
	}
	if dst != nil {
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

func get(t *testing.T, c *http.Client, url string, status int, dst any) []byte {
	t.Helper()
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return exchange(t, c, req, status, dst)
}

func post(url, data string) *http.Request {
	r, _ := http.NewRequest("POST", url, strings.NewReader(data))
	r.Header.Set("Origin", "http://"+r.URL.Host)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-PocketDeploy", "1")
	return r
}

func requestFile(host, name, body string) *http.Request {
	return requestUpload(host, "import", uploadPart{"file", name, body})
}

type uploadPart struct{ field, filename, body string }

func folderFile(name, body string) uploadPart {
	return uploadPart{url.PathEscape(name), path.Base(name), body}
}

func requestUpload(host, action string, files ...uploadPart) *http.Request {
	var buf bytes.Buffer
	m := multipart.NewWriter(&buf)
	for _, file := range files {
		part, _ := m.CreateFormFile(file.field, file.filename)
		io.WriteString(part, file.body)
	}
	m.Close()
	req, _ := http.NewRequest("POST", host+"/api/"+action, &buf)
	req.Header.Set("Origin", host)
	req.Header.Set("Content-Type", m.FormDataContentType())
	req.Header.Set("X-PocketDeploy", "1")
	return req
}

func TestFolderImport(t *testing.T) {
	host, client := launch(t), browser()
	var state dashboardState
	exchange(t, client, post(host+"/api/start", `{"ip":"127.0.0.1"}`), 200, &state)
	first, link := state.Preview, state.Sharing.URL
	index := folderFile("dist/index.html", "Home")
	for _, files := range [][]uploadPart{
		{},
		{folderFile("dist/nested/index.html", "Not at root")},
		{index, folderFile("elsewhere/app.js", "")},
		{index, folderFile("dist/../app.js", "")},
		{index, folderFile("dist/package.json", "{}")},
		{index, index},
		{index, folderFile("dist/INDEX.html", "Other home")},
		{index, {"dist%2Gbad", "bad.js", ""}},
	} {
		exchange(t, client, requestUpload(host, "folder", files...), 400, nil)
	}
	get(t, client, host+"/api/state", 200, &state)
	if state.Preview != first || state.Sharing == nil || state.Sharing.URL != link {
		t.Fatal("a rejected folder changed the current preview or stopped sharing")
	}

	const page = `<img src="assets/50%25%20off.png"><script src="missing.js"></script>`
	const image = "\x89PNG\x00\xff"
	req := requestUpload(host, "folder",
		folderFile("Café + tea/assets/50% off.png", image),
		folderFile("Café + tea/.DS_Store", "metadata"),
		folderFile("Café + tea/index.html", page),
	)
	exchange(t, client, req, 200, &state)
	if state.Project.Sample || state.Project.Name != "Café + tea" || state.Preview == first || state.Sharing != nil {
		t.Fatalf("folder did not replace the sample and close the share: %+v", state)
	}
	if len(state.Project.Warnings) != 1 || !strings.Contains(state.Project.Warnings[0], "missing.js") {
		t.Fatalf("incorrect folder warnings: %v", state.Project.Warnings)
	}
	if string(get(t, client, state.Preview+"assets/50%25%20off.png", 200, nil)) != image {
		t.Fatal("nested asset did not survive upload")
	}
	project, err := bundle.Load("site.zip", get(t, client, host+"/api/export", 200, nil))
	if err != nil || len(project.Files) != 2 || string(project.Files["index.html"]) != page {
		t.Fatalf("unexpected exported folder: %v", err)
	}
}

func TestLocalReviewWithoutNetwork(t *testing.T) {
	host := launchWithNetworks(t, []network{})
	desktop, reviewer := browser(), browser()
	var state dashboardState
	exchange(t, desktop, post(host+"/api/solo", "{}"), 200, &state)
	if state.Sharing == nil || !state.Sharing.LocalOnly {
		t.Fatal("expected a local review with no network adapters")
	}
	link := state.Sharing.URL
	base, _, _ := strings.Cut(link, "/join/")
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatal("reviewer tab must stay on loopback")
	}
	get(t, desktop, host+"/api/qr.png", 404, nil)
	get(t, reviewer, link, 200, nil)
	var guest struct{ Preview string }
	get(t, reviewer, base+"/_pd/state", 200, &guest)
	if !strings.HasPrefix(guest.Preview, "http://127.0.0.1:") || guest.Preview == state.Preview {
		t.Fatal("expected a separate loopback preview")
	}
	get(t, reviewer, guest.Preview, 200, nil)
	payload := `{"message":"Add trail distance","width":390,"height":785,"spot":{"x":25,"y":320}}`
	exchange(t, reviewer, post(base+"/_pd/notes", payload), 200, nil)
	exchange(t, desktop, post(host+"/api/stop", "{}"), 200, &state)
	if state.Sharing != nil || len(state.Notes) != 1 || state.Notes[0].Spot == nil || *state.Notes[0].Spot != (spot{X: 25, Y: 320}) {
		t.Fatal("ending the local review should preserve the marked note")
	}
	if resp, err := reviewer.Get(link); err == nil {
		resp.Body.Close()
		t.Fatal("ended local review still reachable")
	}
}

func TestReviewLifecycle(t *testing.T) {
	host := launch(t)
	desktop, phone := browser(), browser()
	var state dashboardState
	get(t, desktop, host+"/api/state", 200, &state)
	if !state.Project.Sample || len(state.Project.Warnings) != 0 || strings.HasPrefix(state.Preview, host+"/") {
		t.Fatalf("unexpected initial state: %+v", state)
	}
	get(t, desktop, state.Preview, 200, nil)
	get(t, desktop, host+"/api/qr.png", 404, nil)
	start := host + "/api/start"
	exchange(t, desktop, post(start, `{"ip":"0.0.0.0"}`), 400, nil)
	exchange(t, desktop, post(start, `{"ip":"127.0.0.1"}`), 200, &state)
	if state.Sharing == nil || state.Sharing.LocalOnly {
		t.Fatal("no share link")
	}
	qr := get(t, desktop, host+"/api/qr.png", 200, nil)
	if _, err := png.Decode(bytes.NewReader(qr)); err != nil {
		t.Fatal(err)
	}
	link := state.Sharing.URL
	base, _, _ := strings.Cut(link, "/join/")
	get(t, phone, base+"/_pd/state", 403, nil)
	get(t, phone, link, 200, nil)
	var guest struct{ Name, Preview string }
	get(t, phone, base+"/_pd/state", 200, &guest)
	if guest.Name != state.Project.Name || guest.Preview == state.Preview || guest.Preview == base+"/" {
		t.Fatalf("incorrect guest preview: %+v", guest)
	}
	get(t, desktop, guest.Preview, 403, nil)
	get(t, phone, guest.Preview, 200, nil)
	get(t, phone, guest.Preview+"vote.js", 200, nil)
	get(t, phone, base+"/api/state", 404, nil)
	endpoint := base + "/_pd/notes"
	payload := `{"message":"  Bigger button please  ","width":393,"height":782}`
	exchange(t, desktop, post(endpoint, payload), 403, nil)
	exchange(t, phone, post(endpoint, `{"message":" "}`), 400, nil)
	exchange(t, phone, post(endpoint, payload), 200, nil)
	get(t, desktop, host+"/api/state", 200, &state)
	if state.Sharing.Visitors != 1 || len(state.Notes) != 1 || state.Notes[0].Width != 393 || state.Notes[0].Message != "Bigger button please" {
		t.Fatalf("unexpected feedback: %+v", state)
	}
	exchange(t, desktop, post(host+"/api/stop", "{}"), 200, &state)
	if state.Sharing != nil || len(state.Notes) != 1 {
		t.Fatal("stop should retire the link and preserve feedback")
	}
	for _, addr := range []string{link, guest.Preview} {
		if resp, err := phone.Get(addr); err == nil {
			resp.Body.Close()
			t.Error("stopped listener still reachable")
		}
	}
	exchange(t, desktop, post(host+"/api/clear", "{}"), 200, &state)
	if len(state.Notes) != 0 {
		t.Fatal("feedback not cleared")
	}
}

func TestFeedbackSpot(t *testing.T) {
	host, desktop, phone := launch(t), browser(), browser()
	var state dashboardState
	exchange(t, desktop, post(host+"/api/start", `{"ip":"127.0.0.1"}`), 200, &state)
	get(t, phone, state.Sharing.URL, 200, nil)
	base, _, _ := strings.Cut(state.Sharing.URL, "/join/")
	send := func(pt string, want int) {
		body := `{"message":"Clipped here","width":375,"height":720,"spot":` + pt + `}`
		exchange(t, phone, post(base+"/_pd/notes", body), want, nil)
	}
	send(`{"x":-1,"y":36}`, 400)
	send(`{"x":375,"y":0}`, 400)
	send(`{"x":34,"y":720}`, 400)
	send(`{"x":0,"y":719}`, 200)
	get(t, desktop, host+"/api/state", 200, &state)
	if len(state.Notes) != 1 || state.Notes[0].Spot == nil || *state.Notes[0].Spot != (spot{X: 0, Y: 719}) {
		t.Fatalf("expected a single mark at the lower left edge, got %+v", state.Notes)
	}
}

func TestReplaceAndExport(t *testing.T) {
	host, client := launch(t), browser()
	var state dashboardState
	exchange(t, client, post(host+"/api/start", `{"ip":"127.0.0.1"}`), 200, &state)
	first := state.Preview
	exchange(t, client, requestFile(host, "bad.zip", "invalid"), 400, nil)
	get(t, client, host+"/api/state", 200, &state)
	if state.Preview != first || state.Sharing == nil {
		t.Fatal("failed import disrupted current preview")
	}
	const content = "<h1>New project</h1>"
	exchange(t, client, requestFile(host, "hello.html", content), 200, &state)
	if state.Project.Sample || state.Project.Name != "hello" || state.Preview == first || state.Sharing != nil {
		t.Fatalf("import did not replace and stop: %+v", state)
	}
	exported := get(t, client, host+"/api/export", 200, nil)
	project, err := bundle.Load("roundtrip.zip", exported)
	if err != nil || len(project.Files) != 1 || string(project.Files["index.html"]) != content {
		t.Fatalf("invalid export: %v", err)
	}
	get(t, client, state.Preview+"about", 404, nil)
	exchange(t, client, post(host+"/api/settings", `{"spa":true}`), 200, nil)
	req, _ := http.NewRequest("GET", state.Preview+"about", nil)
	req.Header.Set("Accept", "text/html")
	if string(exchange(t, client, req, 200, nil)) != content {
		t.Fatal("routing did not use the project entry point")
	}
	exchange(t, client, post(host+"/api/sample", "{}"), 200, &state)
	if !state.Project.Sample {
		t.Fatal("could not restore example")
	}
}

func TestDashboardOrigin(t *testing.T) {
	host, client := launch(t), browser()
	req := post(host+"/api/stop", "{}")
	req.Header.Set("Origin", "http://other.invalid")
	exchange(t, client, req, 403, nil)
	req = post(host+"/api/stop", "{}")
	req.Header.Del("X-PocketDeploy")
	exchange(t, client, req, 403, nil)
	req, _ = http.NewRequest("GET", host+"/api/state", nil)
	req.Host = "other.invalid"
	exchange(t, client, req, 403, nil)
}
