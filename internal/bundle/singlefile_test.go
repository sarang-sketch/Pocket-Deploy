package bundle

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWriteSingleFileFullEmbedAndDeterminism(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>`)
	manifestBytes := []byte(`{"name":"Offline"}`)

	proj, err := FromFS("Demo", fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html>
<html>
<head>
  <link rel="icon" href="icon.svg" integrity="sha384-abc">
  <link rel="manifest" href="site.webmanifest">
  <link rel="stylesheet" href="css/main.css" media="screen" integrity="sha384-xyz" crossorigin="anonymous">
  <script defer src="js/deferred.js" integrity="sha384-def"></script>
  <script src="js/inline.js"></script>
  <script type="module" src="js/entry.js"></script>
</head>
<body>
  <div style="background-image: url('img/pic.png')"></div>
  <img src="img/pic.png" srcset="img/pic.png 1x, icon.svg 2x" alt="pic">
  <svg><rect clip-path="url(#clip)"/></svg>
  <a href="mailto:test@example.com">Mail</a>
  <img src="data:image/png;base64,AA==">
  <style>.inline { background: url("img/pic.png"); }</style>
</body>
</html>`)},
		"css/main.css": {Data: []byte(`@import "./sub/theme.css";
@import "./print.css" print;
/* url(missing-comment.png) */
.hero { background: url(../img/pic.png?v=1); mask: url(#clip); }`)},
		"css/sub/theme.css": {Data: []byte(`.theme { background: url("../../img/pic.png"); content: "</style>"; /* </style> */ }`)},
		"css/print.css":     {Data: []byte(`body { color: black; }`)},
		"js/deferred.js":    {Data: []byte(`window.deferredRan = true;`)},
		"js/inline.js":      {Data: []byte(`const endTag = "</script>"; window.inlineRan = endTag;`)},
		"js/entry.js":       {Data: []byte(`import { greet } from "./util.js"; export { greet } from "./reexport.js"; import "./side.js"; console.log(greet());`)},
		"js/util.js":        {Data: []byte(`export function greet() { return "hi"; }`)},
		"js/reexport.js":    {Data: []byte(`export { greet } from "./util.js";`)},
		"js/side.js":        {Data: []byte(`window.sideRan = true;`)},
		"img/pic.png":       {Data: pngBytes},
		"icon.svg":          {Data: svgBytes},
		"site.webmanifest":  {Data: manifestBytes},
	})
	if err != nil {
		t.Fatal(err)
	}

	first, rep1, err := proj.WriteSingleFile(SingleFileOptions{})
	if err != nil {
		t.Fatalf("WriteSingleFile failed: %v", err)
	}
	second, rep2, err := proj.WriteSingleFile(SingleFileOptions{})
	if err != nil {
		t.Fatalf("second WriteSingleFile failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("WriteSingleFile output is not deterministic")
	}
	if rep1.Schema != "pocketdeploy-offline/v1" || rep1.Status != "ready" {
		t.Fatalf("unexpected report: %+v", rep1)
	}
	if rep1.PortableDataIncluded || rep1.OutputBytes != int64(len(first)) || len(rep1.EmbeddedAssets) != len(rep2.EmbeddedAssets) {
		t.Fatalf("unexpected report metadata: %+v", rep1)
	}

	htmlOut := string(first)
	if !strings.Contains(htmlOut, `<meta name="generator" content="pocketdeploy-offline/v1">`) {
		t.Error("missing generator meta tag")
	}
	if strings.Contains(htmlOut, `data-pd-portable`) {
		t.Error("portable data script should not be injected when PortableData is false")
	}
	if strings.Contains(htmlOut, `integrity="sha384-`) {
		t.Error("integrity attributes should be stripped on embedded tags")
	}
	if !strings.Contains(htmlOut, `<style data-pd-src="css/main.css" media="screen">`) {
		t.Error("expected stylesheet inlined with preserved media attribute")
	}
	if !strings.Contains(htmlOut, `@media print {`) {
		t.Error("expected print @import wrapped in @media print")
	}
	if !strings.Contains(htmlOut, `data:image/png;base64,`+base64.StdEncoding.EncodeToString(pngBytes)) {
		t.Error("missing base64 PNG data URI")
	}
	if !strings.Contains(htmlOut, `data:image/svg+xml;base64,`+base64.StdEncoding.EncodeToString(svgBytes)) {
		t.Error("missing base64 SVG data URI")
	}
	if !strings.Contains(htmlOut, `data:application/manifest+json;base64,`+base64.StdEncoding.EncodeToString(manifestBytes)) {
		t.Error("missing base64 webmanifest data URI")
	}
	if !strings.Contains(htmlOut, `<script defer src="data:text/javascript;base64,`+base64.StdEncoding.EncodeToString([]byte(`window.deferredRan = true;`))+`"`) {
		t.Error("deferred classic script must preserve defer attribute via data: URI")
	}
	if !strings.Contains(htmlOut, `<\/script>`) || strings.Contains(strings.ToLower(htmlOut), `const endtag = "</script>"`) {
		t.Error("embedded </script> must be escaped")
	}
	if !strings.Contains(htmlOut, `content: "\3c/style>"`) || !strings.Contains(htmlOut, `/* <\/style> */`) || strings.Contains(strings.ToLower(htmlOut), `content: "</style>"`) {
		t.Error("embedded </style> inside CSS string and comment must be escaped")
	}
	if !strings.Contains(htmlOut, `url(#clip)`) || !strings.Contains(htmlOut, `mailto:test@example.com`) {
		t.Error("fragment and mailto URLs must remain untouched")
	}
	if strings.Contains(htmlOut, `src="./util.js"`) || strings.Contains(htmlOut, `from "./util.js"`) || strings.Contains(htmlOut, `from "./reexport.js"`) {
		t.Error("relative ES module imports should be rewritten to data: URIs")
	}
	// Ensure srcset descriptors are preserved.
	wantPNG := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes) + " 1x"
	wantSVG := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(svgBytes) + " 2x"
	if !strings.Contains(htmlOut, wantPNG+", "+wantSVG) {
		t.Errorf("srcset descriptors were not preserved properly in output")
	}
	// Ensure all slices serialize non-nil.
	b, _ := json.Marshal(rep1)
	if strings.Contains(string(b), ":null") {
		t.Fatalf("SingleFileReport contains null slice: %s", b)
	}
}

func TestWriteSingleFileCSSAndModuleCycles(t *testing.T) {
	proj, err := FromFS("Cycles", fstest.MapFS{
		"index.html": {Data: []byte(`<link rel="stylesheet" href="a.css"><script type="module" src="a.js"></script>`)},
		"a.css":      {Data: []byte(`@import "b.css"; .a{color:red}`)},
		"b.css":      {Data: []byte(`@import "a.css"; .b{color:blue}`)},
		"a.js":       {Data: []byte(`import "./b.js"; export const a = 1;`)},
		"b.js":       {Data: []byte(`import "./a.js"; export const b = 2;`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, rep, err := proj.WriteSingleFile(SingleFileOptions{})
	if err != nil {
		t.Fatalf("cycles should degrade gracefully, got error: %v", err)
	}
	if rep.Status != "degraded" {
		t.Fatalf("expected degraded status on cycles, got %q", rep.Status)
	}
	if !strings.Contains(string(out), "circular @import skipped") {
		t.Error("expected circular CSS @import comment marker")
	}
	joined := strings.Join(rep.Warnings, " | ")
	if !strings.Contains(joined, "Circular CSS @import") || !strings.Contains(joined, "Circular ES module import") {
		t.Errorf("expected both circular import warnings, got %v", rep.Warnings)
	}
}

func TestWriteSingleFileStrictModeAndPortableData(t *testing.T) {
	missingProj := &Project{Name: "Missing", Files: map[string][]byte{
		"index.html": []byte(`<img src="missing.png">`),
	}}
	if _, _, err := missingProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil {
		t.Fatal("strict mode must fail on missing asset")
	}
	if _, rep, err := missingProj.WriteSingleFile(SingleFileOptions{}); err != nil || rep.Status != "degraded" || len(rep.UnembeddedAssets) != 1 {
		t.Fatalf("non-strict missing asset should degrade: err=%v rep=%+v", err, rep)
	}

	extProj := &Project{Name: "External", Files: map[string][]byte{
		"index.html": []byte(`<script src="https://cdn.example.com/lib.js"></script>`),
	}}
	if _, _, err := extProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil {
		t.Fatal("strict mode must fail on external reference")
	}

	apiProj := &Project{Name: "API", Files: map[string][]byte{
		"index.html": []byte(`<script>fetch('/api/votes')</script>`),
	}}
	if _, _, err := apiProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil {
		t.Fatal("strict mode must fail on /api reference")
	}

	localProj := &Project{Name: "Local", Files: map[string][]byte{
		"index.html": []byte(`<script>fetch('http://localhost:8080/x')</script>`),
	}}
	if _, _, err := localProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil {
		t.Fatal("strict mode must fail on localhost reference")
	}

	// PortableData injection uses Shadow DOM, fingerprint namespace, and backup API.
	clean := &Project{Name: "My:Vote/App", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><html><head><meta name="generator" content="Custom"></head><body><p>Hi</p></body></html>`),
	}}
	out, rep, err := clean.WriteSingleFile(SingleFileOptions{PortableData: true, Strict: true})
	if err != nil {
		t.Fatalf("expected clean PortableData strict export, got: %v", err)
	}
	s := string(out)
	if !rep.PortableDataIncluded || rep.Status != "ready" {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if strings.Count(s, `name="generator"`) != 1 {
		t.Error("should not duplicate existing generator meta tag")
	}
	for _, want := range []string{
		`data-pd-portable="v1"`,
		`pocketdeploy-data/v1`,
		`pd_portable_`,
		`My-Vote-App`,
		`attachShadow`,
		`exportBackup`,
		`importBackup`,
		`mergeBackups`,
		`Data backup`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("portable data output missing %q", want)
		}
	}
}

func TestWriteSingleFileSizeCap(t *testing.T) {
	// Place a huge asset exceeding MaxSingleFileBytes after base64 expansion.
	big := make([]byte, MaxSingleFileBytes-1024)
	proj := &Project{Name: "Huge", Files: map[string][]byte{
		"index.html": []byte(`<img src="huge.png">`),
		"huge.png":   big,
	}}
	_, _, err := proj.WriteSingleFile(SingleFileOptions{})
	if err == nil {
		t.Fatal("expected size cap error")
	}
	if !strings.Contains(err.Error(), "huge.png") {
		t.Errorf("size cap error should name largest asset, got: %v", err)
	}
}

func TestWriteSingleFileSampleAndAdvancedModules(t *testing.T) {
	sample, err := FromPath("../web/sample")
	if err != nil {
		t.Fatal(err)
	}
	out, rep, err := sample.WriteSingleFile(SingleFileOptions{Strict: true})
	if err != nil {
		t.Fatalf("sample strict single-file export failed: %v", err)
	}
	if rep.Status != "ready" || len(rep.UnembeddedAssets) != 0 || len(rep.ExternalRefs) != 0 {
		t.Fatalf("unexpected sample report: %+v", rep)
	}
	if !strings.Contains(string(out), `<script defer src="data:text/javascript;base64,`) {
		t.Error("sample vote.js must keep defer via data: URI")
	}
	if len(rep.EmbeddedAssets) != 6 {
		t.Errorf("expected 6 unique embedded sample assets (vote.css, vote.js, picnic.svg, hike.svg, beach.svg, weekend.svg), got %d: %+v", len(rep.EmbeddedAssets), rep.EmbeddedAssets)
	}

	// Inline module script, dynamic non-literal import, and bare specifier.
	modProj := &Project{Name: "Modules", Files: map[string][]byte{
		"index.html": []byte(`<script type="module">import { x } from "./a.js"; console.log(x);</script>`),
		"a.js":       []byte(`export const x = 42; import("react"); import("./" + x + ".js");`),
	}}
	modOut, modRep, err := modProj.WriteSingleFile(SingleFileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if modRep.Status != "degraded" {
		t.Fatalf("expected degraded status for bare/dynamic module imports, got %q", modRep.Status)
	}
	if strings.Contains(string(modOut), `from "./a.js"`) {
		t.Error("inline module relative import must be rewritten to data: URI")
	}
	if len(modRep.UnembeddedAssets) != 1 || modRep.UnembeddedAssets[0].Path != "react" {
		t.Errorf("expected bare specifier react in unembeddedAssets, got %+v", modRep.UnembeddedAssets)
	}
	if !strings.Contains(strings.Join(modRep.Warnings, " "), "dynamic import()") {
		t.Errorf("expected dynamic import() warning, got %v", modRep.Warnings)
	}
	if _, _, err := modProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil {
		t.Error("strict mode must fail on unresolvable bare/dynamic module import")
	}

	// Async classic script preserves async via data: URI, and CSS diamond imports remain allowed.
	asyncProj := &Project{Name: "Async", Files: map[string][]byte{
		"index.html": []byte(`<link rel="stylesheet" href="main.css"><script async src="a.js"></script><img src=logo.svg/>`),
		"main.css":   []byte(`@import "left.css"; @import "right.css";`),
		"left.css":   []byte(`@import "shared.css"; .l{}`),
		"right.css":  []byte(`@import "shared.css"; .r{}`),
		"shared.css": []byte(`.s{color:green}`),
		"a.js":       []byte(`window.asyncRan = true;`),
		"logo.svg":   []byte(`<svg></svg>`),
	}}
	asyncOut, asyncRep, err := asyncProj.WriteSingleFile(SingleFileOptions{Strict: true})
	if err != nil {
		t.Fatalf("diamond CSS import and async script should pass strict mode: %v", err)
	}
	if asyncRep.Status != "ready" || strings.Count(string(asyncOut), ".s{color:green}") != 2 {
		t.Errorf("expected diamond CSS preserved without circular error: rep=%+v", asyncRep)
	}
	if !strings.Contains(string(asyncOut), `<script async src="data:text/javascript;base64,`) {
		t.Error("async classic script must preserve async via data: URI")
	}
	if !strings.Contains(string(asyncOut), `src="data:image/svg+xml;base64,`) {
		t.Error("unquoted self-closing <img src=logo.svg/> must be rewritten")
	}
}

func TestWriteSingleFileMoreAuditCasesAndChecklist(t *testing.T) {
	// Case 1: <a href="about.html">About</a> must degrade and fail strict export.
	linkProj := &Project{Name: "MultiPage", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><body><a href="about.html">About</a></body>`),
		"about.html": []byte(`<!doctype html><body><h1>About</h1></body>`),
	}}
	if _, rep, err := linkProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil || rep.Status != "degraded" || len(rep.LocalLinks) != 1 {
		t.Fatalf("local <a> link must degrade and fail strict: err=%v rep=%+v", err, rep)
	}
	if ar := linkProj.Analyze(); ar.Status != "degraded" || len(ar.LocalLinks) != 1 {
		t.Fatalf("Analyze must flag local <a> link: %+v", ar)
	}

	// Case 2: <iframe src="details.html"></iframe> embeds HTML recursively via srcdoc, while missing frame fails strict.
	frameProj := &Project{Name: "Framed", Files: map[string][]byte{
		"index.html":       []byte(`<!doctype html><body><iframe src="sub/details.html"></iframe></body>`),
		"sub/details.html": []byte(`<!doctype html><head><link rel="stylesheet" href="frame.css"></head><body><b>Details</b></body>`),
		"sub/frame.css":    []byte(`b { color: #274fea; }`),
	}}
	frameOut, frameRep, err := frameProj.WriteSingleFile(SingleFileOptions{Strict: true})
	if err != nil {
		t.Fatalf("present local iframe HTML should embed cleanly via srcdoc: %v (rep=%+v)", err, frameRep)
	}
	frameHTML := string(frameOut)
	if !strings.Contains(frameHTML, `srcdoc="`) || strings.Contains(frameHTML, ` src="sub/details.html"`) || !strings.Contains(frameHTML, `#274fea`) {
		t.Fatalf("iframe srcdoc did not recursively embed frame & its CSS: %s", frameHTML)
	}
	missingFrame := &Project{Name: "MissingFrame", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><body><iframe src="missing.html"></iframe></body>`),
	}}
	if _, rep, err := missingFrame.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil || rep.Status != "degraded" {
		t.Fatalf("missing iframe target must fail strict: err=%v rep=%+v", err, rep)
	}

	// Case 3: <script>fetch("./data.json")</script> must degrade and fail strict export.
	fetchProj := &Project{Name: "FetchLocal", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><body><script>fetch("./data.json").then(r => r.json())</script></body>`),
		"data.json":  []byte(`{"ok":true}`),
	}}
	if _, rep, err := fetchProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil || rep.Status != "degraded" {
		t.Fatalf("relative fetch() must degrade and fail strict export: err=%v rep=%+v", err, rep)
	}
	if ar := fetchProj.Analyze(); ar.Status != "degraded" || len(ar.DynamicWarnings) == 0 || len(ar.Warnings) == 0 {
		t.Fatalf("Analyze must flag relative fetch() consistently: %+v", ar)
	}

	// Offline checklist example must pass strict PortableData single-file export cleanly.
	checklist, err := FromPath("../../examples/offline-checklist")
	if err != nil {
		t.Fatalf("load offline-checklist: %v", err)
	}
	clBytes, clRep, err := checklist.WriteSingleFile(SingleFileOptions{Strict: true, PortableData: true})
	if err != nil || clRep.Status != "ready" {
		t.Fatalf("examples/offline-checklist must pass strict PortableData export: err=%v rep=%+v", err, clRep)
	}
	if !strings.Contains(string(clBytes), "window.PocketDeployData") {
		t.Fatal("portable export missing window.PocketDeployData")
	}
}

func TestPortableDataLocalStorageReconciliationInNode(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	proj := &Project{Name: "StorageCheck", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><html><body><p>App</p></body></html>`),
	}}
	out, _, err := proj.WriteSingleFile(SingleFileOptions{Strict: true, PortableData: true})
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(out)
	start := strings.Index(htmlStr, `<script data-pd-portable="v1">`)
	endRel := strings.Index(htmlStr[start:], `</script>`)
	if start < 0 || endRel < 0 {
		t.Fatal("could not locate portable script block")
	}
	script := htmlStr[start+len(`<script data-pd-portable="v1">`) : start+endRel]

	harness := `
const assert = require("node:assert/strict");
const vm = require("node:vm");

function makeStorage(backing) {
  return {
    get length() { return Object.keys(backing).length; },
    key(i) { return Object.keys(backing)[i] ?? null; },
    getItem(k) { return Object.prototype.hasOwnProperty.call(backing, k) ? backing[k] : null; },
    setItem(k, v) { backing[k] = String(v); },
    removeItem(k) { delete backing[k]; },
  };
}
function boot(backing, scriptSrc) {
  const events = [];
  const noopEl = () => ({ id: "", style: {}, className: "", hidden: false, textContent: "", value: "", files: [],
    append() {}, appendChild() {}, replaceChildren() {}, setAttribute() {}, addEventListener() {}, remove() {},
    attachShadow() { return { innerHTML: "", getElementById() { return noopEl(); } }; },
  });
  const ctx = {
    window: { localStorage: makeStorage(backing), dispatchEvent(e) { events.push(e.type); } },
    document: { readyState: "complete", body: noopEl(), getElementById() { return null; }, createElement: noopEl, addEventListener() {} },
    CustomEvent: function(name) { this.type = name; },
    Blob: function() {}, URL: { createObjectURL() { return "blob:1"; }, revokeObjectURL() {} },
    Map, Set, Array, Object, Number, Boolean, String, JSON, Date, Math, Error, RegExp, setTimeout, clearTimeout,
  };
  ctx.window.window = ctx.window;
  vm.runInNewContext(scriptSrc, ctx);
  return { api: ctx.window.PocketDeployData, ls: ctx.window.localStorage, events };
}

const scriptSrc = process.argv[1];
const backing = {};

// 1. App starts with theme=blue, exports backup.
let sess = boot(backing, scriptSrc);
sess.ls.setItem("theme", "blue");
const blueBackup = sess.api.exportBackup();
assert.equal(blueBackup.records["ls:theme"].value, "blue");

// 2. Import blueBackup, then app changes theme to red and reloads.
let res = sess.api.importBackup(JSON.stringify(blueBackup));
assert.equal(res.ok, true);
sess.ls.setItem("theme", "red");
sess = boot(backing, scriptSrc);

// 3. Export after reload MUST reflect red, and reimporting blueBackup MUST NOT revert red -> blue.
const afterEditBackup = sess.api.exportBackup();
assert.equal(afterEditBackup.records["ls:theme"].value, "red");
assert.equal(afterEditBackup.records["ls:theme"].rev, 2);

const reimportOld = sess.api.importBackup(JSON.stringify(blueBackup));
assert.equal(reimportOld.ok, true);
assert.equal(reimportOld.updated, 0);
assert.equal(reimportOld.conflicts.length, 0);
assert.equal(sess.ls.getItem("theme"), "red");
assert(sess.events.includes("pd-portable-data-applied"));

// 4. Deleting theme in app reconciles deletion cleanly and ignores older backup revert.
sess.ls.removeItem("theme");
sess = boot(backing, scriptSrc);
const afterDelete = sess.api.exportBackup();
assert.equal(afterDelete.records["ls:theme"].deleted, true);
const reimportAfterDelete = sess.api.importBackup(JSON.stringify(blueBackup));
assert.equal(reimportAfterDelete.conflicts.length, 0);
assert.equal(sess.ls.getItem("theme"), null);
`
	cmd := exec.Command("node", "-e", harness, script)
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node portable reconciliation failed: %v\n%s", err, combined)
	}
}

func TestOfflineExportFormActionSVGSpriteAndSubtitleTracks(t *testing.T) {
	// 1. <form action="thanks.html"> and <button formaction="thanks.html"> fail strict mode with file named.
	for _, tc := range []struct {
		name string
		html string
	}{
		{name: "form-action", html: `<!doctype html><html><body><form action="thanks.html"><button>Go</button></form></body></html>`},
		{name: "button-formaction", html: `<!doctype html><html><body><form><button formaction="thanks.html">Go</button></form></body></html>`},
		{name: "input-formaction", html: `<!doctype html><html><body><form><input type="submit" formaction="thanks.html" value="Go"></form></body></html>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proj := &Project{Name: tc.name, Files: map[string][]byte{
				"index.html":  []byte(tc.html),
				"thanks.html": []byte(`<!doctype html><h1>Thanks</h1>`),
			}}
			if rep := proj.Analyze(); rep.Status != "degraded" || !slices.Contains(rep.LocalLinks, "thanks.html") {
				t.Fatalf("Analyze() = %+v; want degraded with thanks.html in LocalLinks", rep)
			}
			_, rep, err := proj.WriteSingleFile(SingleFileOptions{Strict: true})
			if err == nil {
				t.Fatalf("expected strict WriteSingleFile error for %s, got nil (report=%+v)", tc.name, rep)
			}
			if !strings.Contains(err.Error(), "thanks.html") {
				t.Fatalf("expected error to name thanks.html, got: %v", err)
			}
		})
	}

	// 2. External SVG sprites (<use href="icons.svg#logo"> and xlink:href) embed cleanly offline.
	spriteProj := &Project{Name: "svg-sprite", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><svg width="80" height="80"><use href="icons.svg#logo"/></svg><svg width="40" height="40"><use xlink:href="icons.svg#mark"/></svg>`),
		"icons.svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg"><defs><linearGradient id="g"><stop offset="0"/></linearGradient></defs><g id="logo" fill="url(#g)"><rect width="40" height="40"/></g><symbol id="mark" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></symbol></svg>`),
	}}
	if rep := spriteProj.Analyze(); rep.Status != "ready" {
		t.Fatalf("Analyze() sprite status = %q, warnings=%v", rep.Status, rep.Warnings)
	}
	spriteOut, spriteRep, err := spriteProj.WriteSingleFile(SingleFileOptions{Strict: true})
	if err != nil {
		t.Fatalf("strict SVG sprite export failed: %v", err)
	}
	spriteHTML := string(spriteOut)
	if spriteRep.Status != "ready" || strings.Contains(spriteHTML, "icons.svg#") {
		t.Fatalf("expected external SVG sprite href rewritten inline, got report=%+v html=%s", spriteRep, spriteHTML)
	}
	if !strings.Contains(spriteHTML, `id="pdsp-1-logo"`) || !strings.Contains(spriteHTML, `href="#pdsp-1-logo"`) || !strings.Contains(spriteHTML, `url(#pdsp-1-g)`) {
		t.Fatalf("expected prefixed sprite symbol & gradient refs in output:\n%s", spriteHTML)
	}

	// Missing symbol ID inside icons.svg must fail strict mode cleanly.
	missingSymProj := &Project{Name: "svg-missing-sym", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><svg><use href="icons.svg#doesnotexist"/></svg>`),
		"icons.svg":  spriteProj.Files["icons.svg"],
	}}
	if _, _, err := missingSymProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil {
		t.Fatalf("expected strict error for missing SVG symbol ID")
	}

	// 3. <video><track src="captions.vtt"> embeds WebVTT offline and catches missing files.
	vttProj := &Project{Name: "vtt-track", Files: map[string][]byte{
		"index.html":   []byte(`<!doctype html><video controls><track src="captions.vtt" kind="subtitles" default></video>`),
		"captions.vtt": []byte("WEBVTT\n\n00:00.000 --> 00:10.000\nHello\n"),
	}}
	vttOut, vttRep, err := vttProj.WriteSingleFile(SingleFileOptions{Strict: true})
	if err != nil {
		t.Fatalf("strict WebVTT track export failed: %v", err)
	}
	if !strings.Contains(string(vttOut), "data:text/vtt;base64,") || len(vttRep.EmbeddedAssets) != 1 {
		t.Fatalf("expected captions.vtt embedded as data:text/vtt, got report=%+v html=%s", vttRep, vttOut)
	}
	missingVttProj := &Project{Name: "vtt-missing", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><video controls><track src="captions.vtt" kind="subtitles" default></video>`),
	}}
	if _, _, err := missingVttProj.WriteSingleFile(SingleFileOptions{Strict: true}); err == nil || !strings.Contains(err.Error(), "captions.vtt") {
		t.Fatalf("expected strict error mentioning captions.vtt, got: %v", err)
	}
}

func TestOfflineDependenciesRespectContainingFile(t *testing.T) {
	p := &Project{Name: "Nested assets", Files: map[string][]byte{
		"index.html":       []byte(`<!-- preview --><!DOCTYPE html><link rel="stylesheet" href="css/app.css"><svg><use href="icons/sprite.svg#logo"/></svg><script type="module" src="js/main.js"></script>`),
		"css/app.css":      []byte(`p{background:-webkit-image-set('small.svg' type("image/svg+xml") 1x, url(large.svg) 2x)}`),
		"icons/sprite.svg": []byte(`<svg><g id="logo"><image href="mark.svg"/></g></svg>`),
		"js/main.js": []byte(`// new URL("ignore.svg", import.meta.url)
const icon = new URL(/* relative */ "logo.svg", import.meta.url);`),
	}}
	for _, key := range []string{"css/small.svg", "css/large.svg", "icons/mark.svg", "js/logo.svg"} {
		p.Files[key] = []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	}
	out, rep, err := p.WriteSingleFile(SingleFileOptions{Strict: true})
	if err != nil || len(rep.EmbeddedAssets) != 7 || !bytes.HasPrefix(out, []byte("<!-- preview --><!DOCTYPE html>")) {
		t.Fatalf("expected all dependencies in their own directories and original doctype: %v %+v", err, rep)
	}
	delete(p.Files, "css/large.svg")
	delete(p.Files, "icons/mark.svg")
	delete(p.Files, "js/logo.svg")
	data, rep, err := p.WriteSingleFile(SingleFileOptions{Strict: true})
	if err == nil || data != nil || len(rep.UnembeddedAssets) != 3 {
		t.Fatalf("strict mode must refuse incomplete high-DPI, sprite and module assets: %v %+v", err, rep)
	}
}

func TestPortableConflictRefreshOnEditAndDeleteInNode(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	proj := &Project{Name: "ConflictSafety", Files: map[string][]byte{
		"index.html": []byte(`<!doctype html><html><body><p>App</p></body></html>`),
	}}
	out, _, err := proj.WriteSingleFile(SingleFileOptions{Strict: true, PortableData: true})
	if err != nil {
		t.Fatal(err)
	}
	htmlStr := string(out)
	start := strings.Index(htmlStr, `<script data-pd-portable="v1">`)
	endRel := strings.Index(htmlStr[start:], `</script>`)
	script := htmlStr[start+len(`<script data-pd-portable="v1">`) : start+endRel]

	harness := `
const assert = require("node:assert/strict");
const vm = require("node:vm");
function makeStorage(backing) {
  return {
    get length() { return Object.keys(backing).length; },
    key(i) { return Object.keys(backing)[i] ?? null; },
    getItem(k) { return Object.prototype.hasOwnProperty.call(backing, k) ? backing[k] : null; },
    setItem(k, v) { backing[k] = String(v); },
    removeItem(k) { delete backing[k]; },
  };
}
function boot(backing, scriptSrc) {
  const noopEl = () => ({ id: "", style: {}, className: "", hidden: false, textContent: "", value: "", files: [],
    append() {}, appendChild() {}, replaceChildren() {}, setAttribute() {}, addEventListener() {}, remove() {},
    attachShadow() { return { innerHTML: "", getElementById() { return noopEl(); } }; },
  });
  const ctx = {
    window: { localStorage: makeStorage(backing), dispatchEvent() {} },
    document: { readyState: "complete", body: noopEl(), getElementById() { return null; }, createElement: noopEl, addEventListener() {} },
    CustomEvent: function(n) { this.type = n; },
    Blob: function() {}, URL: { createObjectURL() { return "blob:1"; }, revokeObjectURL() {} },
    Map, Set, Array, Object, Number, Boolean, String, JSON, Date, Math, Error, RegExp, setTimeout, clearTimeout,
  };
  ctx.window.window = ctx.window;
  vm.runInNewContext(scriptSrc, ctx);
  return { api: ctx.window.PocketDeployData, ls: ctx.window.localStorage };
}
const scriptSrc = process.argv[1];
const peerBacking = {};
const peer = boot(peerBacking, scriptSrc);
peer.ls.setItem("trip_checklist_v1", JSON.stringify(["Rain jacket"]));
const jacketBackup = peer.api.exportBackup();

// 1. Without reload: create conflict, mutate local item while panel could be open, resolveConflict must refresh and refuse stale overwrite!
const localBacking = {};
let loc = boot(localBacking, scriptSrc);
loc.ls.setItem("trip_checklist_v1", JSON.stringify(["Passport"]));
const imp = loc.api.importBackup(JSON.stringify(jacketBackup));
assert.equal(imp.conflicts.length, 1);
loc.ls.setItem("trip_checklist_v1", JSON.stringify(["Passport", "Phone charger"]));
assert.equal(loc.api.resolveConflict("ls:trip_checklist_v1", "incoming"), false, "Must refresh comparison instead of blindly overwriting new Phone charger");
assert.deepEqual(JSON.parse(loc.ls.getItem("trip_checklist_v1")), ["Passport", "Phone charger"]);
assert.equal(loc.api.getConflicts()[0].local.value, JSON.stringify(["Passport", "Phone charger"]));
// Second explicit decision ("local") preserves post-conflict edit cleanly.
assert.equal(loc.api.resolveConflict("ls:trip_checklist_v1", "local"), true);
assert.deepEqual(JSON.parse(loc.ls.getItem("trip_checklist_v1")), ["Passport", "Phone charger"]);

// 2. Deletion between import and resolution (with reload) must stay deleted when choosing Keep local.
const delBacking = {};
let delSess = boot(delBacking, scriptSrc);
delSess.ls.setItem("trip_checklist_v1", JSON.stringify(["Passport"]));
assert.equal(delSess.api.importBackup(JSON.stringify(jacketBackup)).conflicts.length, 1);
delSess.ls.removeItem("trip_checklist_v1");
delSess = boot(delBacking, scriptSrc);
assert.equal(delSess.api.refreshConflicts()[0].local.deleted, true);
assert.equal(delSess.api.resolveConflict("ls:trip_checklist_v1", "local"), true);
assert.equal(delSess.ls.getItem("trip_checklist_v1"), null, "Keep local must preserve deletion across reload");

// A second tab can change just the incoming side, or resolve the conflict.
const shared = {};
const a = boot(shared, scriptSrc), b = boot(shared, scriptSrc);
const key = "ls:trip_checklist_v1";
a.ls.setItem("trip_checklist_v1", "Passport");
const old = a.api.importBackup(jacketBackup).conflicts[0];
peer.ls.setItem("trip_checklist_v1", "Phone charger");
b.api.importBackup(peer.api.exportBackup());
assert.equal(a.api.resolveConflict(key, "local", old), false);
assert.equal(a.api.resolveConflict(key, "incoming", old), false);
const fresh = b.api.refreshConflicts()[0];
assert.equal(fresh.incoming.value, "Phone charger");
assert.equal(b.api.resolveConflict(key, "local", fresh), true);
assert.equal(a.api.resolveConflict(key, "incoming", fresh), false);
assert.equal(a.ls.getItem("trip_checklist_v1"), "Passport");
`
	cmd := exec.Command("node", "-e", harness, script)
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node conflict safety failed: %v\n%s", err, combined)
	}
}
