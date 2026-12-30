package bundle

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSafeFilename(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"Weekend vote", "Weekend vote"},
		{"my/site\\demo:v1", "my-site-demo-v1"},
		{"  a<>:\"|?*b  ", "a-b"},
		{"trailing...   ", "trailing"},
		{"foo---bar   baz", "foo-bar baz"},
		{"hello\x00\n\tworld", "hello-world"},
		{"CON", "site-CON"},
		{"nul.html", "site-nul.html"},
		{"com1", "site-com1"},
		{"LPT9.zip", "site-LPT9.zip"},
		{"...", "site"},
		{"   ", "site"},
		{"", "site"},
		{"///:::***", "site"},
		{"a/b", "a-b"},
	}
	for _, tc := range cases {
		if got := SafeFilename(tc.in); got != tc.want {
			t.Errorf("SafeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Verify 80-rune cap preserves valid UTF-8 runes.
	long := strings.Repeat("é", 120)
	got := SafeFilename(long)
	if len([]rune(got)) != 80 {
		t.Errorf("SafeFilename(long) rune len = %d, want 80", len([]rune(got)))
	}

	// Device name prefixing must also obey the 80-rune cap.
	longDevice := "CON." + strings.Repeat("x", 100)
	gotDevice := SafeFilename(longDevice)
	if !strings.HasPrefix(gotDevice, "site-CON.") || len([]rune(gotDevice)) > 80 {
		t.Errorf("SafeFilename(%q) = %q (rune len %d)", longDevice, gotDevice, len([]rune(gotDevice)))
	}
}

func TestFingerprintDeterminismAndBoundaryCollision(t *testing.T) {
	var nilProj *Project
	emptyFP := nilProj.Fingerprint()
	if !strings.HasPrefix(emptyFP, "sha256:") || len(emptyFP) != 7+64 {
		t.Fatalf("unexpected nil fingerprint: %q", emptyFP)
	}
	if got := (&Project{}).Fingerprint(); got != emptyFP {
		t.Fatalf("empty project fingerprint %q != nil fingerprint %q", got, emptyFP)
	}

	// Length-prefixing prevents boundary collisions across adjacent path/data splits.
	a := &Project{Name: "alpha", Files: map[string][]byte{
		"a":  []byte("bc"),
		"de": []byte("f"),
	}}
	b := &Project{Name: "beta", Files: map[string][]byte{
		"ab": []byte("c"),
		"de": []byte("f"),
	}}
	c := &Project{Name: "completely different name", Files: map[string][]byte{
		"de": []byte("f"),
		"a":  []byte("bc"),
	}}
	if a.Fingerprint() == b.Fingerprint() {
		t.Fatalf("collision between projects with different path/content boundaries: %s", a.Fingerprint())
	}
	if a.Fingerprint() != c.Fingerprint() {
		t.Fatalf("fingerprint changed across Name/map order: %s vs %s", a.Fingerprint(), c.Fingerprint())
	}
	if a.Fingerprint() != strings.ToLower(a.Fingerprint()) {
		t.Fatalf("fingerprint must be lowercase hex: %s", a.Fingerprint())
	}

	// Wrapper directories stripped on Load produce identical fingerprints.
	wrapped, err := Load("wrapped.zip", zipFiles(t, "dist/index.html", "dist/app.js"))
	if err != nil {
		t.Fatal(err)
	}
	flat, err := FromFS("flat", fstest.MapFS{
		"index.html": {Data: []byte("dist/index.html")},
		"app.js":     {Data: []byte("dist/app.js")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if wrapped.Fingerprint() != flat.Fingerprint() {
		t.Fatalf("wrapper dir changed fingerprint: %s vs %s", wrapped.Fingerprint(), flat.Fingerprint())
	}
}

func TestAnalyzeCompatibilityAndBreakdown(t *testing.T) {
	// Ready project with all asset categories.
	ready, err := FromFS("Ready", fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html>
			<link rel="stylesheet" href="app.css">
			<img src="pic.png" srcset="pic.png 1x, pic.svg 2x">
			<script defer src="app.js"></script>
			<p>Prose mentioning fetch() and new WebSocket() is not code.</p>
			<!-- <img src="commented-out.png"> -->`)},
		"app.css":    {Data: []byte(`body { background: url("font.woff2"); }`)},
		"app.js":     {Data: []byte(`console.log("offline ready");`)},
		"pic.png":    {Data: []byte{1, 2, 3}},
		"pic.svg":    {Data: []byte(`<svg></svg>`)},
		"font.woff2": {Data: []byte{4, 5, 6, 7}},
		"clip.mp4":   {Data: []byte{8, 9}},
		"data.json":  {Data: []byte(`{}`)},
		"doc.pdf":    {Data: []byte("%PDF")},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := ready.Analyze()
	if r.Status != "ready" {
		t.Fatalf("expected ready status, got %q (warnings=%v dynamic=%v missing=%v ext=%v api=%v local=%v src=%v)",
			r.Status, r.Warnings, r.DynamicWarnings, r.MissingAssets, r.ExternalHosts, r.APIRefs, r.LocalhostRefs, r.SourceRefs)
	}
	if r.Breakdown.HTML.Files != 1 || r.Breakdown.CSS.Files != 1 || r.Breakdown.JS.Files != 1 ||
		r.Breakdown.Images.Files != 2 || r.Breakdown.Fonts.Files != 1 || r.Breakdown.Media.Files != 1 ||
		r.Breakdown.Data.Files != 1 || r.Breakdown.Other.Files != 1 {
		t.Fatalf("unexpected breakdown: %+v", r.Breakdown)
	}
	if r.Files != 9 || r.Fingerprint != ready.Fingerprint() {
		t.Fatalf("unexpected report header: %+v", r)
	}

	// Verify all slices serialize as [] rather than null.
	rawJSON, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawJSON), ":null") {
		t.Fatalf("report JSON must initialize all slices non-nil: %s", rawJSON)
	}

	// Degraded project with missing srcset asset, external host, /api, localhost, and dynamic patterns.
	degraded := &Project{Name: "Degraded", Files: map[string][]byte{
		"index.html": []byte(`<img srcset="ok.png 1x, missing-2x.png 2x">
			<link rel="stylesheet" href="https://CDN.Example.COM/a.css">
			<script>
				navigator.serviceWorker.register('/sw.js');
				new WebSocket('wss://ws.example.org/live');
				new EventSource('/api/events');
				fetch('http://localhost:3000/items');
				import('./chunk-' + name + '.js');
			</script>`),
		"ok.png": []byte{1},
	}}
	dr := degraded.Analyze()
	if dr.Status != "degraded" {
		t.Fatalf("expected degraded status, got %q", dr.Status)
	}
	if len(dr.MissingAssets) != 1 || dr.MissingAssets[0] != "missing-2x.png" {
		t.Errorf("unexpected missingAssets: %v", dr.MissingAssets)
	}
	if strings.Join(dr.ExternalHosts, ",") != "cdn.example.com,ws.example.org" {
		t.Errorf("unexpected externalHosts: %v", dr.ExternalHosts)
	}
	if len(dr.APIRefs) == 0 || len(dr.LocalhostRefs) == 0 {
		t.Errorf("expected apiRefs and localhostRefs, got api=%v local=%v", dr.APIRefs, dr.LocalhostRefs)
	}
	if len(dr.DynamicWarnings) < 5 {
		t.Errorf("expected 5 dynamic warnings (SW, WS, EventSource, fetch, dynamic import), got %v", dr.DynamicWarnings)
	}

	// Unsupported: references unbuilt source file.
	srcProj := &Project{Name: "Source", Files: map[string][]byte{
		"index.html": []byte(`<script type="module" src="/src/App.tsx"></script>`),
	}}
	sr := srcProj.Analyze()
	if sr.Status != "unsupported" || len(sr.SourceRefs) != 1 || sr.SourceRefs[0] != "src/App.tsx" {
		t.Fatalf("expected unsupported with src/App.tsx, got %+v", sr)
	}

	// Unsupported: missing index.html.
	noIndex := &Project{Name: "NoIndex", Files: map[string][]byte{
		"app.js": []byte(`console.log(1)`),
	}}
	nr := noIndex.Analyze()
	if nr.Status != "unsupported" {
		t.Fatalf("expected unsupported for missing index.html, got %+v", nr)
	}

	// Nil project is safe.
	var nilP *Project
	nilRep := nilP.Analyze()
	if nilRep.Status != "unsupported" || nilRep.MissingAssets == nil || nilRep.Warnings == nil {
		t.Fatalf("unexpected nil Analyze report: %+v", nilRep)
	}
}

func TestDiff(t *testing.T) {
	prev := &Project{Files: map[string][]byte{
		"index.html": []byte("hello"),
		"old.css":    []byte("body{}"),
		"app.js":     []byte("v1"),
	}}
	next := &Project{Files: map[string][]byte{
		"index.html": []byte("hello"),
		"new.png":    []byte{1, 2, 3, 4},
		"app.js":     []byte("v222"),
	}}
	d := Diff(prev, next)
	if d.PrevBytes != 13 || d.NextBytes != 13 || d.ByteDelta != 0 {
		t.Errorf("unexpected byte totals: %+v", d)
	}
	if strings.Join(d.Added, ",") != "new.png" ||
		strings.Join(d.Removed, ",") != "old.css" ||
		strings.Join(d.Changed, ",") != "app.js" ||
		d.Unchanged != 1 {
		t.Errorf("unexpected diff: %+v", d)
	}

	// Nil sides produce non-nil empty slices.
	empty := Diff(nil, nil)
	if empty.Added == nil || empty.Removed == nil || empty.Changed == nil || empty.ByteDelta != 0 {
		t.Errorf("unexpected empty diff: %+v", empty)
	}
}

func TestRejectPocketDeployManifestInStaticUpload(t *testing.T) {
	_, err := Load("app.zip", zipFiles(t, "index.html", "pocketdeploy.json"))
	if err == nil || !strings.Contains(err.Error(), "pocketdeploy run") {
		t.Fatalf("expected actionable manifest error pointing to pocketdeploy run, got %v", err)
	}
}
