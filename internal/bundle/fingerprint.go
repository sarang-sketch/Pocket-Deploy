package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

// CategoryStats summarizes file count and byte total for one asset category.
type CategoryStats struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// AssetBreakdown groups project files by asset category.
type AssetBreakdown struct {
	HTML   CategoryStats `json:"html"`
	CSS    CategoryStats `json:"css"`
	JS     CategoryStats `json:"js"`
	Images CategoryStats `json:"images"`
	Fonts  CategoryStats `json:"fonts"`
	Media  CategoryStats `json:"media"`
	Data   CategoryStats `json:"data"`
	Other  CategoryStats `json:"other"`
}

// CompatibilityReport summarizes how well a snapshot works offline and standalone.
type CompatibilityReport struct {
	Name            string         `json:"name"`
	Fingerprint     string         `json:"fingerprint"`
	Status          string         `json:"status"`
	Files           int            `json:"files"`
	Bytes           int64          `json:"bytes"`
	Breakdown       AssetBreakdown `json:"breakdown"`
	MissingAssets   []string       `json:"missingAssets"`
	LocalLinks      []string       `json:"localLinks"`
	ExternalHosts   []string       `json:"externalHosts"`
	APIRefs         []string       `json:"apiRefs"`
	LocalhostRefs   []string       `json:"localhostRefs"`
	SourceRefs      []string       `json:"sourceRefs"`
	DynamicWarnings []string       `json:"dynamicWarnings"`
	Warnings        []string       `json:"warnings"`
}

// BuildDiff summarizes file and byte changes between two project snapshots.
type BuildDiff struct {
	PrevBytes int64    `json:"prevBytes"`
	NextBytes int64    `json:"nextBytes"`
	ByteDelta int64    `json:"byteDelta"`
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
	Changed   []string `json:"changed"`
	Unchanged int      `json:"unchanged"`
}

// Fingerprint returns a deterministic SHA-256 digest over sorted relative paths
// and length-prefixed path and file bytes. It ignores timestamps, wrapper
// directories, and Project.Name.
func (p *Project) Fingerprint() string {
	h := sha256.New()
	var lenBuf [8]byte
	if p == nil || len(p.Files) == 0 {
		return "sha256:" + hex.EncodeToString(h.Sum(nil))
	}
	names := sortedFileNames(p.Files)
	for _, name := range names {
		data := p.Files[name]
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(name)))
		h.Write(lenBuf[:])
		h.Write([]byte(name))
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(data)))
		h.Write(lenBuf[:])
		h.Write(data)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Analyze inspects a project snapshot and classifies its offline compatibility.
func (p *Project) Analyze() CompatibilityReport {
	report := CompatibilityReport{
		Fingerprint:     p.Fingerprint(),
		MissingAssets:   []string{},
		LocalLinks:      []string{},
		ExternalHosts:   []string{},
		APIRefs:         []string{},
		LocalhostRefs:   []string{},
		SourceRefs:      []string{},
		DynamicWarnings: []string{},
		Warnings:        []string{},
	}
	if p == nil {
		report.Status = "unsupported"
		report.Warnings = []string{"missing or empty index.html; choose the built folder containing your home page"}
		return report
	}
	report.Name = p.Name
	report.Files = len(p.Files)
	for name, data := range p.Files {
		size := int64(len(data))
		report.Bytes += size
		addBreakdown(&report.Breakdown, name, size)
	}

	missingIndex := len(bytes.TrimSpace(p.Files["index.html"])) == 0
	refs := scanProjectRefs(p.Files)
	report.MissingAssets = refs.missingAssets
	report.LocalLinks = refs.localLinks
	report.ExternalHosts = refs.externalHosts
	report.APIRefs = refs.apiRefs
	report.LocalhostRefs = refs.localhostRefs
	report.SourceRefs = refs.sourceRefs
	report.DynamicWarnings = refs.dynamicWarnings

	warnings := append([]string{}, review(p.Files)...)
	if missingIndex {
		warnings = appendUnique(warnings, "missing or empty index.html; choose the built folder containing your home page")
	}
	for _, w := range refs.extraWarnings {
		warnings = appendUnique(warnings, w)
	}
	for _, w := range report.DynamicWarnings {
		warnings = appendUnique(warnings, w)
	}
	report.Warnings = warnings

	switch {
	case missingIndex || len(report.SourceRefs) > 0:
		report.Status = "unsupported"
	case len(report.MissingAssets) > 0 || len(report.LocalLinks) > 0 ||
		len(report.ExternalHosts) > 0 || len(report.APIRefs) > 0 ||
		len(report.LocalhostRefs) > 0 || len(report.DynamicWarnings) > 0:
		report.Status = "degraded"
	default:
		report.Status = "ready"
	}
	return report
}

// Diff compares two project snapshots by file path and exact file bytes.
func Diff(prev, next *Project) BuildDiff {
	diff := BuildDiff{
		Added:   []string{},
		Removed: []string{},
		Changed: []string{},
	}
	var prevFiles, nextFiles map[string][]byte
	if prev != nil {
		prevFiles = prev.Files
	}
	if next != nil {
		nextFiles = next.Files
	}
	for name, data := range prevFiles {
		diff.PrevBytes += int64(len(data))
		if _, ok := nextFiles[name]; !ok {
			diff.Removed = append(diff.Removed, name)
		}
	}
	for name, data := range nextFiles {
		diff.NextBytes += int64(len(data))
		oldData, ok := prevFiles[name]
		if !ok {
			diff.Added = append(diff.Added, name)
			continue
		}
		if bytes.Equal(oldData, data) {
			diff.Unchanged++
		} else {
			diff.Changed = append(diff.Changed, name)
		}
	}
	diff.ByteDelta = diff.NextBytes - diff.PrevBytes
	sort.Strings(diff.Added)
	sort.Strings(diff.Removed)
	sort.Strings(diff.Changed)
	return diff
}

func addBreakdown(b *AssetBreakdown, name string, size int64) {
	ext := strings.ToLower(path.Ext(name))
	mime := mediaTypes[ext]
	var target *CategoryStats
	switch {
	case ext == ".html" || ext == ".htm":
		target = &b.HTML
	case ext == ".css":
		target = &b.CSS
	case ext == ".js" || ext == ".mjs":
		target = &b.JS
	case strings.HasPrefix(mime, "image/"):
		target = &b.Images
	case strings.HasPrefix(mime, "font/") || ext == ".eot":
		target = &b.Fonts
	case strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/"):
		target = &b.Media
	case ext == ".json" || ext == ".webmanifest" || ext == ".xml" || ext == ".csv" ||
		ext == ".txt" || ext == ".vtt" || ext == ".glb" || ext == ".gltf":
		target = &b.Data
	default:
		target = &b.Other
	}
	target.Files++
	target.Bytes += size
}

type refKind int

const (
	refSkip refKind = iota
	refLocal
	refExternal
	refLocalhost
	refAPI
)

type classifiedRef struct {
	kind     refKind
	resolved string
	host     string
	raw      string
	fragment string
}

func classifyRef(fromFile, raw string) classifiedRef {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return classifiedRef{kind: refSkip}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return classifiedRef{kind: refSkip}
	}
	if u.Host != "" {
		host := strings.ToLower(u.Hostname())
		switch host {
		case "localhost", "127.0.0.1", "::1", "0.0.0.0":
			return classifiedRef{kind: refLocalhost, host: host, raw: trimmed}
		default:
			return classifiedRef{kind: refExternal, host: host, raw: trimmed}
		}
	}
	if u.Scheme != "" || u.Path == "" {
		return classifiedRef{kind: refSkip}
	}
	if u.Path == "/api" || strings.HasPrefix(u.Path, "/api/") {
		return classifiedRef{kind: refAPI, raw: trimmed}
	}
	var resolved string
	if strings.HasPrefix(u.Path, "/") {
		resolved = strings.TrimPrefix(path.Clean(u.Path), "/")
	} else {
		resolved = strings.TrimPrefix(path.Join("/", path.Dir(fromFile), u.Path), "/")
	}
	if resolved == "" || resolved == "." {
		return classifiedRef{kind: refSkip}
	}
	return classifiedRef{
		kind:     refLocal,
		resolved: resolved,
		raw:      trimmed,
		fragment: u.Fragment,
	}
}

type scannedRefs struct {
	missingAssets   []string
	localLinks      []string
	externalHosts   []string
	externalRefs    []string
	apiRefs         []string
	localhostRefs   []string
	sourceRefs      []string
	dynamicWarnings []string
	extraWarnings   []string
}

type jsRuntimeCall struct {
	kind string
	url  string
}

var (
	reServiceWorker  = regexp.MustCompile(`\bnavigator\s*\.\s*serviceWorker\b`)
	reWebSocket      = regexp.MustCompile(`\bnew\s+WebSocket\s*\(`)
	reEventSource    = regexp.MustCompile(`\bnew\s+EventSource\s*\(`)
	reFetchCall      = regexp.MustCompile(`\bfetch\s*\(`)
	reLiteralFetch   = regexp.MustCompile(`\b(?:fetch|Request)\s*\(\s*(?:"([^"\\]*(?:\\.[^"\\]*)*)"|'([^'\\]*(?:\\.[^'\\]*)*)')`)
	reLiteralWorker  = regexp.MustCompile(`\bnew\s+(?:Worker|SharedWorker)\s*\(\s*(?:"([^"\\]*(?:\\.[^"\\]*)*)"|'([^'\\]*(?:\\.[^'\\]*)*)')`)
	reLiteralXHROpen = regexp.MustCompile(`\.open\s*\(\s*(?:"[^"]*"|'[^']*')\s*,\s*(?:"([^"\\]*(?:\\.[^"\\]*)*)"|'([^'\\]*(?:\\.[^'\\]*)*)')`)
)

func isRootOrCurrentDirRef(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return false
	}
	return u.Path == "/" || u.Path == "." || u.Path == "./"
}

func localLinkWarning(fromFile, target string) string {
	return fmt.Sprintf("Link to local page %q in %q will not work when opened as a standalone offline file; use an in-page view or export a site ZIP.", target, fromFile)
}

func runtimeLocalWarning(kind, resolved, fromFile string) string {
	return fmt.Sprintf("Script %q calls %s(%q), which cannot load sibling files when opened as a standalone offline HTML file; inline the data or export a site ZIP.", fromFile, kind, resolved)
}

func inspectJSRuntime(fromFile, src string, warn func(string), onCall func(jsRuntimeCall)) {
	clean := stripJSCommentsAndStrings(src)
	if reServiceWorker.MatchString(clean) {
		warn("Uses navigator.serviceWorker; service workers do not run in offline single-file previews.")
	}
	if reWebSocket.MatchString(clean) {
		warn("Uses WebSocket; live socket connections will not work offline.")
	}
	if reEventSource.MatchString(clean) {
		warn("Uses EventSource; server-sent events will not work offline.")
	}
	if hasDynamicImport(src) {
		warn("Uses dynamic import() with a non-literal specifier; it cannot be bundled automatically.")
	}
	for _, m := range reLiteralFetch.FindAllStringSubmatch(src, 256) {
		raw := firstNonEmpty(m[1], m[2])
		if raw != "" {
			onCall(jsRuntimeCall{kind: "fetch", url: raw})
		}
	}
	for _, m := range reLiteralXHROpen.FindAllStringSubmatch(src, 256) {
		raw := firstNonEmpty(m[1], m[2])
		if raw != "" {
			onCall(jsRuntimeCall{kind: "XMLHttpRequest", url: raw})
		}
	}
	for _, m := range reLiteralWorker.FindAllStringSubmatch(src, 256) {
		raw := firstNonEmpty(m[1], m[2])
		if raw != "" {
			onCall(jsRuntimeCall{kind: "Worker", url: raw})
		}
	}
	if reFetchCall.MatchString(clean) {
		warn("Uses fetch(); network requests will not work in standalone offline files.")
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func scanProjectRefs(files map[string][]byte) scannedRefs {
	missing := make(map[string]bool)
	localLinks := make(map[string]bool)
	externalHosts := make(map[string]bool)
	externalRefs := make(map[string]bool)
	apiRefs := make(map[string]bool)
	localhostRefs := make(map[string]bool)
	sourceRefs := make(map[string]bool)
	dynamicWarnings := make(map[string]bool)
	extraWarnings := make(map[string]bool)

	inspect := func(fromFile, raw string, asset bool) {
		c := classifyRef(fromFile, raw)
		switch c.kind {
		case refExternal:
			externalHosts[c.host] = true
			externalRefs[c.raw] = true
		case refLocalhost:
			localhostRefs[c.raw] = true
		case refAPI:
			apiRefs[c.raw] = true
		case refLocal:
			if _, ok := files[c.resolved]; ok {
				return
			}
			if !asset {
				return
			}
			ext := strings.ToLower(path.Ext(c.resolved))
			switch ext {
			case ".ts", ".tsx", ".jsx", ".vue", ".svelte":
				sourceRefs[c.resolved] = true
			default:
				if mediaTypes[ext] != "" {
					missing[c.resolved] = true
				}
			}
		}
	}

	inspectPageTarget := func(fromFile, role, raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			return
		}
		c := classifyRef(fromFile, raw)
		switch c.kind {
		case refLocal:
			localLinks[c.resolved] = true
			if role == "link href" {
				extraWarnings[localLinkWarning(fromFile, c.resolved)] = true
			} else {
				extraWarnings[fmt.Sprintf("File %q has %s targeting %q, which cannot navigate in a standalone offline file; export a site ZIP instead.", fromFile, role, c.resolved)] = true
			}
		case refAPI:
			apiRefs[c.raw] = true
			extraWarnings["Links to /api; static HTML files cannot serve backend routes."] = true
		case refLocalhost:
			localhostRefs[c.raw] = true
		case refExternal:
			if role != "link href" {
				externalHosts[c.host] = true
				externalRefs[c.raw] = true
			}
		case refSkip:
			if isRootOrCurrentDirRef(trimmed) {
				localLinks[trimmed] = true
				extraWarnings[localLinkWarning(fromFile, trimmed)] = true
			}
		}
	}

	inspectSVGUse := func(fromFile, raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			return
		}
		c := classifyRef(fromFile, raw)
		switch c.kind {
		case refExternal:
			externalHosts[c.host] = true
			externalRefs[c.raw] = true
		case refLocalhost:
			localhostRefs[c.raw] = true
		case refAPI:
			apiRefs[c.raw] = true
		case refLocal:
			if _, ok := files[c.resolved]; !ok {
				if mediaTypes[strings.ToLower(path.Ext(c.resolved))] != "" {
					missing[c.resolved] = true
				}
				return
			}
			if _, frag, ok := strings.Cut(trimmed, "#"); !ok || strings.TrimSpace(frag) == "" {
				extraWarnings[fmt.Sprintf("SVG <use> in %q references %q without a #fragment ID.", fromFile, c.resolved)] = true
			}
		}
	}

	inspectJS := func(fromFile, src string) {
		inspectJSRuntime(fromFile, src, func(warn string) {
			dynamicWarnings[warn] = true
		}, func(call jsRuntimeCall) {
			c := classifyRef(fromFile, call.url)
			switch c.kind {
			case refExternal:
				externalHosts[c.host] = true
				externalRefs[c.raw] = true
			case refLocalhost:
				localhostRefs[c.raw] = true
			case refAPI:
				apiRefs[c.raw] = true
			case refLocal:
				dynamicWarnings[runtimeLocalWarning(call.kind, c.resolved, fromFile)] = true
			}
		})
		rewriteModuleSpecifiers(src, func(spec string) (string, bool) {
			local := strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") || strings.HasPrefix(spec, "/")
			inspect(fromFile, spec, local)
			return "", false
		}, func(asset string) (string, bool) {
			inspect(fromFile, asset, true)
			return "", false
		}, func() {
			dynamicWarnings[moduleURLWarning(fromFile)] = true
		})
	}

	names := orderedScanNames(files)
	remaining := 4 << 20
	for _, name := range names {
		if remaining == 0 {
			break
		}
		ext := strings.ToLower(path.Ext(name))
		switch ext {
		case ".html", ".htm", ".js", ".mjs", ".css":
		default:
			continue
		}
		raw := files[name]
		if len(raw) > remaining {
			raw = raw[:remaining]
		}
		remaining -= len(raw)
		text := string(raw)
		switch ext {
		case ".html", ".htm":
			scanHTMLRefs(name, text, inspect, inspectPageTarget, inspectSVGUse, inspectJS, 0)
		case ".css":
			scanCSSRefs(name, text, inspect)
		case ".js", ".mjs":
			inspectJS(name, text)
		}
		for _, match := range request.FindAllSubmatch(raw, 1024) {
			inspect(name, string(match[1]), false)
		}
	}

	return scannedRefs{
		missingAssets:   sortedKeys(missing),
		localLinks:      sortedKeys(localLinks),
		externalHosts:   sortedKeys(externalHosts),
		externalRefs:    sortedKeys(externalRefs),
		apiRefs:         sortedKeys(apiRefs),
		localhostRefs:   sortedKeys(localhostRefs),
		sourceRefs:      sortedKeys(sourceRefs),
		dynamicWarnings: sortedKeys(dynamicWarnings),
		extraWarnings:   sortedKeys(extraWarnings),
	}
}

func scanHTMLRefs(fromFile, src string, inspect func(string, string, bool), inspectPageTarget func(string, string, string), inspectSVGUse func(string, string), inspectJS func(string, string), depth int) {
	scanHTML(src, htmlCallbacks{
		onStartTag: func(tag htmlTag) {
			switch tag.lowerName {
			case "a":
				if tag.hasAttr("download") {
					if href, ok := tag.lookupAttr("href"); ok {
						inspect(fromFile, href, true)
					}
				} else if href, ok := tag.lookupAttr("href"); ok {
					inspectPageTarget(fromFile, "link href", href)
				}
			case "meta":
				inspectPageTarget(fromFile, "meta refresh", refreshTarget(tag))
			case "form":
				if action, ok := tag.lookupAttr("action"); ok {
					inspectPageTarget(fromFile, "form action", action)
				}
			case "button":
				if formaction, ok := tag.lookupAttr("formaction"); ok {
					inspectPageTarget(fromFile, "button formaction", formaction)
				}
			case "input":
				if formaction, ok := tag.lookupAttr("formaction"); ok {
					inspectPageTarget(fromFile, "input formaction", formaction)
				}
				if srcAttr, ok := tag.lookupAttr("src"); ok {
					inspect(fromFile, srcAttr, true)
				}
			case "link":
				if isMetadataRel(tag.getAttr("rel")) {
					return
				}
				if href, ok := tag.lookupAttr("href"); ok {
					inspect(fromFile, href, true)
				}
			case "script":
				if srcAttr, ok := tag.lookupAttr("src"); ok {
					inspect(fromFile, srcAttr, true)
				}
			case "img", "source", "track":
				if srcAttr, ok := tag.lookupAttr("src"); ok {
					inspect(fromFile, srcAttr, true)
				}
				if srcset, ok := tag.lookupAttr("srcset"); ok {
					for _, cand := range parseSrcset(srcset) {
						inspect(fromFile, cand.url, true)
					}
				}
			case "video":
				if srcAttr, ok := tag.lookupAttr("src"); ok {
					inspect(fromFile, srcAttr, true)
				}
				if poster, ok := tag.lookupAttr("poster"); ok {
					inspect(fromFile, poster, true)
				}
			case "audio", "iframe", "embed":
				if body, ok := tag.lookupAttr("srcdoc"); ok && tag.lowerName == "iframe" {
					if depth < maxEmbedDepth {
						scanHTMLRefs(fromFile, body, inspect, inspectPageTarget, inspectSVGUse, inspectJS, depth+1)
					}
				} else if srcAttr, ok := tag.lookupAttr("src"); ok {
					inspect(fromFile, srcAttr, true)
				}
			case "object":
				if dataAttr, ok := tag.lookupAttr("data"); ok {
					inspect(fromFile, dataAttr, true)
				}
			case "use":
				if href, ok := tag.lookupAttr("href"); ok {
					inspectSVGUse(fromFile, href)
				} else if xlinkHref, ok := tag.lookupAttr("xlink:href"); ok {
					inspectSVGUse(fromFile, xlinkHref)
				}
			case "image", "feimage":
				if href, ok := tag.lookupAttr("href"); ok {
					inspect(fromFile, href, true)
				}
				if xlinkHref, ok := tag.lookupAttr("xlink:href"); ok {
					inspect(fromFile, xlinkHref, true)
				}
			}
			if styleAttr, ok := tag.lookupAttr("style"); ok {
				scanCSSRefs(fromFile, styleAttr, inspect)
			}
		},
		onStyle: func(body string) {
			scanCSSRefs(fromFile, body, inspect)
		},
		onScript: func(tag htmlTag, body string) {
			if !tag.hasAttr("src") {
				t := strings.ToLower(strings.TrimSpace(tag.getAttr("type")))
				if isClassicJSType(t) || t == "module" {
					inspectJS(fromFile, body)
				}
			}
		},
	})
}

func scanCSSRefs(fromFile, src string, inspect func(string, string, bool)) {
	rewriteCSSWith(src, func(raw string, isImport bool) (string, bool) {
		inspect(fromFile, raw, true)
		return "", false
	}, nil)
}

func sortedFileNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func orderedScanNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	if _, ok := files["index.html"]; ok {
		names = append(names, "index.html")
	}
	var rest []string
	for name := range files {
		if name != "index.html" {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	return append(names, rest...)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func appendUnique(slice []string, item string) []string {
	for _, existing := range slice {
		if existing == item {
			return slice
		}
	}
	return append(slice, item)
}

func isMetadataRel(rel string) bool {
	for _, tok := range strings.Fields(strings.ToLower(rel)) {
		switch tok {
		case "canonical", "alternate", "author", "license":
			return true
		}
	}
	return false
}

func isClassicJSType(t string) bool {
	switch t {
	case "", "text/javascript", "application/javascript", "text/ecmascript",
		"application/ecmascript", "text/jscript", "text/livescript":
		return true
	default:
		return false
	}
}
