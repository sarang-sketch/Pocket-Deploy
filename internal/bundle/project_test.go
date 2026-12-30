package bundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSnapshotAndExport(t *testing.T) {
	dir := t.TempDir()
	input := map[string][]byte{
		"index.html":      []byte(`<script src="assets/app.js?v=1"></script>`),
		"assets/app.js":   []byte(`console.log("hello")`),
		"assets/icon.png": {0, 8, 255, 50},
	}
	var size int64
	for name, data := range input {
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, data, 0600); err != nil {
			t.Fatal(err)
		}
		size += int64(len(data))
	}
	project, err := FromPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "index.html")); err != nil {
		t.Fatal(err)
	}
	if project.Size != size || len(project.Warnings) != 0 || !maps.EqualFunc(project.Files, input, bytes.Equal) {
		t.Fatalf("incorrect snapshot: %+v", project)
	}
	var first, second bytes.Buffer
	if err := project.WriteZip(&first); err != nil {
		t.Fatal(err)
	}
	copy, err := Load("my site.zip", first.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if copy.Name != "my site" || !maps.EqualFunc(copy.Files, input, bytes.Equal) {
		t.Fatalf("incorrect exported files: %+v", copy)
	}
	if err := copy.WriteZip(&second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Error("repackaging the same files changed the archive")
	}
}

func zipFiles(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range names {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "/") {
			if _, err := f.Write([]byte(name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestZIPWrapper(t *testing.T) {
	data := zipFiles(t, "__MACOSX/._dist", ".DS_Store", "build/dist/", "build/dist/index.html", "build/dist/js/app.mjs")
	project, err := Load("app.ZIP", data)
	if err != nil {
		t.Fatal(err)
	}
	if len(project.Files) != 2 || string(project.Files["js/app.mjs"]) != "build/dist/js/app.mjs" {
		t.Fatalf("unexpected wrapper handling: %v", project.Files)
	}
	if _, err := Load("ambiguous.zip", zipFiles(t, "a/index.html", "b/index.html")); err == nil {
		t.Fatal("a root was chosen despite multiple candidates")
	}
}

func TestRejectInvalidProjects(t *testing.T) {
	for _, name := range []string{
		"../outside.js", "/outside.js", "assets\\odd.js", ".git/config.json", "assets/.env",
		"node_modules/example/index.js", "project/package.json", "static/credentials.json", "server.py",
		"CON.js", "src/index.tsx", "index.html", "INDEX.HTML", "index.html/child.js",
	} {
		if _, err := Load("bad.zip", zipFiles(t, "index.html", name)); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for name, data := range map[string]string{"empty.html": "  ", "broken.zip": "x", "script.js": "x"} {
		if _, err := Load(name, []byte(data)); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	files := fstest.MapFS{
		"index.html":     {Data: []byte("test")},
		"assets/link.js": {Mode: fs.ModeSymlink, Data: []byte("../index.html")},
	}
	if _, err := FromFS("linked", files); err == nil {
		t.Error("accepted a symlink")
	}
}

func TestLimits(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("hi")}}
	for i := range MaxFiles {
		files[fmt.Sprintf("asset-%d.js", i)] = &fstest.MapFile{}
	}
	if _, err := FromFS("many", files); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("file count limit not enforced: %v", err)
	}
	// Test the final bytes of the shared limit without allocating a huge fixture.
	project := &Project{Size: MaxProjectBytes - 2, Files: make(map[string][]byte)}
	if err := project.read("asset.js", strings.NewReader("abc")); !errors.Is(err, errTooLarge) {
		t.Fatalf("unexpected limit error: %v", err)
	}
	if err := project.read("asset.js", strings.NewReader("ab")); err != nil {
		t.Fatalf("rejected a project exactly at the limit: %v", err)
	}
}

func TestReviewStylesheetAssets(t *testing.T) {
	files := fstest.MapFS{
		"index.html": {Data: []byte(`<link rel="stylesheet" href="css/main.css">`)},
		"css/main.css": {Data: []byte(`@import "./missing.css";
			body { background: url('../img/sun%20rise.png?v=1'); mask: url(#clip); }
			.a { background: url(/icons/flag.svg); }
			.b { background: url('/icons/flag.svg'); }
			@font-face { src: url(../font.woff2); }`)},
		"img/sun rise.png": {Data: []byte("example")},
	}
	p, err := FromFS("site", files)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Warnings) != 3 {
		t.Fatalf("expected three distinct missing paths: %v", p.Warnings)
	}
	for i, name := range []string{"css/missing.css", "icons/flag.svg", "font.woff2"} {
		if !strings.Contains(p.Warnings[i], name) || !strings.Contains(p.Warnings[i], "css/main.css") {
			t.Errorf("warning should identify %q and referring stylesheet: %s", name, p.Warnings[i])
		}
	}
}

func TestReviewResources(t *testing.T) {
	selfContained := []byte(`<a href="https://example.org">Visit</a>
		<svg xmlns="http://www.w3.org/2000/svg"></svg><img src="data:image/png;base64,AAM=">
		<script>document.createElementNS('http://www.w3.org/2000/svg','path')</script>`)
	project, err := Load("home.HTM", selfContained)
	if err != nil {
		t.Fatal(err)
	}
	selfContained[0] = '!'
	if len(project.Warnings) != 0 || project.Files["index.html"][0] != '<' {
		t.Fatalf("expected a clean, independent snapshot: %+v", project)
	}
	site := fstest.MapFS{
		"index.html": {Data: []byte(`<link rel=stylesheet href=/assets/site.css>
			<script src="/src/App.tsx"></script><img src="missing.png">
			<script>fetch("http://localhost:3000/data"); fetch('/api/users')</script>`)},
		"assets/site.css": {Data: []byte(`@import "https://fonts.example.com/a.css";`)},
	}
	project, err = FromFS("Review", site)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"unbuilt", "missing.png", "localhost", "/api", "another host"} {
		if !strings.Contains(strings.Join(project.Warnings, " "), text) {
			t.Errorf("expected warning containing %q, got %v", text, project.Warnings)
		}
	}
}
