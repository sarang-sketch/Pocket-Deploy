package bundle

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"path"
	"regexp"
	"sort"
	"strings"
)

// MaxSingleFileBytes bounds the generated offline HTML document, leaving room
// for base64 expansion of a 64 MiB static site.
const MaxSingleFileBytes = 96 << 20

const (
	singleFileSchema  = "pocketdeploy-offline/v1"
	maxEmbedDepth     = 32
	portableDataJSKey = "pocketdeploy-data/v1"
)

// SingleFileOptions configures WriteSingleFile output.
type SingleFileOptions struct {
	Strict       bool
	PortableData bool
}

// EmbeddedAsset describes a project file inlined into the single-file export.
type EmbeddedAsset struct {
	Path  string `json:"path"`
	MIME  string `json:"mime"`
	Bytes int    `json:"bytes"`
	Kind  string `json:"kind"`
}

// AssetIssue describes a local asset that could not be embedded.
type AssetIssue struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// SingleFileReport summarizes a single-file offline export.
type SingleFileReport struct {
	Schema               string          `json:"schema"`
	Name                 string          `json:"name"`
	Fingerprint          string          `json:"fingerprint"`
	Status               string          `json:"status"`
	OutputBytes          int64           `json:"outputBytes"`
	PortableDataIncluded bool            `json:"portableDataIncluded"`
	EmbeddedAssets       []EmbeddedAsset `json:"embeddedAssets"`
	UnembeddedAssets     []AssetIssue    `json:"unembeddedAssets"`
	LocalLinks           []string        `json:"localLinks"`
	ExternalRefs         []string        `json:"externalRefs"`
	APIRefs              []string        `json:"apiRefs"`
	LocalhostRefs        []string        `json:"localhostRefs"`
	Warnings             []string        `json:"warnings"`
}

type singleFileBuilder struct {
	project        *Project
	opts           SingleFileOptions
	embedded       map[string]EmbeddedAsset
	unembedded     map[AssetIssue]bool
	localLinks     map[string]bool
	externalRefs   map[string]bool
	apiRefs        map[string]bool
	localhostRefs  map[string]bool
	warnings       map[string]bool
	moduleCache    map[string]string
	largestPath    string
	largestBytes   int64
	expandedBytes  int64
	overflowErr    error
	hasGenerator   bool
	hasPortableTag bool
}

// WriteSingleFile exports the project as a deterministic, self-contained HTML
// file with local styles, scripts, modules, images, fonts, and media embedded.
func (p *Project) WriteSingleFile(opts SingleFileOptions) ([]byte, SingleFileReport, error) {
	report := SingleFileReport{
		Schema:               singleFileSchema,
		Fingerprint:          p.Fingerprint(),
		PortableDataIncluded: opts.PortableData,
		EmbeddedAssets:       []EmbeddedAsset{},
		UnembeddedAssets:     []AssetIssue{},
		LocalLinks:           []string{},
		ExternalRefs:         []string{},
		APIRefs:              []string{},
		LocalhostRefs:        []string{},
		Warnings:             []string{},
	}
	if p == nil || len(bytes.TrimSpace(p.Files["index.html"])) == 0 {
		report.Status = "unsupported"
		return nil, report, errors.New("missing or empty index.html; choose the built folder containing your home page")
	}
	report.Name = p.Name

	analysis := p.Analyze()
	preRefs := scanProjectRefs(p.Files)

	b := &singleFileBuilder{
		project:       p,
		opts:          opts,
		embedded:      make(map[string]EmbeddedAsset),
		unembedded:    make(map[AssetIssue]bool),
		localLinks:    make(map[string]bool),
		externalRefs:  make(map[string]bool),
		apiRefs:       make(map[string]bool),
		localhostRefs: make(map[string]bool),
		warnings:      make(map[string]bool),
		moduleCache:   make(map[string]string),
	}
	for name, data := range p.Files {
		if size := int64(len(data)); size > b.largestBytes || (size == b.largestBytes && name < b.largestPath) {
			b.largestBytes = size
			b.largestPath = name
		}
	}
	for _, r := range preRefs.externalRefs {
		b.externalRefs[r] = true
	}
	for _, r := range preRefs.apiRefs {
		b.apiRefs[r] = true
	}
	for _, r := range preRefs.localhostRefs {
		b.localhostRefs[r] = true
	}
	for _, w := range analysis.DynamicWarnings {
		b.warnings[w] = true
	}
	for _, s := range analysis.SourceRefs {
		b.warnings[fmt.Sprintf("Unbuilt source file referenced: %q.", s)] = true
	}

	out := b.rewriteIndexHTML(string(p.Files["index.html"]))
	if b.overflowErr != nil {
		report.Status = "unsupported"
		return nil, report, b.overflowErr
	}

	if opts.PortableData && !b.hasPortableTag {
		snippet := buildPortableDataSnippet(p.Name, report.Fingerprint)
		out = injectBeforeClosingTag(out, "body", snippet)
	}
	if !b.hasGenerator {
		metaTag := `<meta name="generator" content="` + singleFileSchema + `">` + "\n"
		out = injectGeneratorMeta(out, metaTag)
	}

	report.EmbeddedAssets = b.sortedEmbedded()
	report.UnembeddedAssets = b.sortedUnembedded()
	report.LocalLinks = sortedKeys(b.localLinks)
	report.ExternalRefs = sortedKeys(b.externalRefs)
	report.APIRefs = sortedKeys(b.apiRefs)
	report.LocalhostRefs = sortedKeys(b.localhostRefs)
	report.Warnings = sortedKeys(b.warnings)
	report.OutputBytes = int64(len(out))

	switch {
	case len(analysis.SourceRefs) > 0:
		report.Status = "unsupported"
	case len(report.UnembeddedAssets) > 0 || len(report.LocalLinks) > 0 ||
		len(report.ExternalRefs) > 0 || len(report.APIRefs) > 0 ||
		len(report.LocalhostRefs) > 0 || len(analysis.DynamicWarnings) > 0 ||
		len(report.Warnings) > 0:
		report.Status = "degraded"
	default:
		report.Status = "ready"
	}

	if int64(len(out)) > MaxSingleFileBytes {
		return nil, report, b.sizeCapError()
	}
	if opts.Strict {
		if err := strictError(analysis, report); err != nil {
			return nil, report, err
		}
	}
	return []byte(out), report, nil
}

func (b *singleFileBuilder) sizeCapError() error {
	return fmt.Errorf("single-file export exceeds %d MiB limit (largest asset: %q, %s)",
		MaxSingleFileBytes>>20, b.largestPath, formatBytes(b.largestBytes))
}

func (b *singleFileBuilder) accountOutput(n int) bool {
	b.expandedBytes += int64(n)
	if b.expandedBytes > MaxSingleFileBytes {
		b.overflowErr = b.sizeCapError()
		return false
	}
	return true
}

func (b *singleFileBuilder) recordEmbedded(assetPath, mime, kind string, size int) {
	if _, exists := b.embedded[assetPath]; !exists {
		b.embedded[assetPath] = EmbeddedAsset{
			Path:  assetPath,
			MIME:  mime,
			Bytes: size,
			Kind:  kind,
		}
	}
}

func (b *singleFileBuilder) recordIssue(assetPath, reason string) {
	b.unembedded[AssetIssue{Path: assetPath, Reason: reason}] = true
}

func (b *singleFileBuilder) sortedEmbedded() []EmbeddedAsset {
	out := make([]EmbeddedAsset, 0, len(b.embedded))
	for _, a := range b.embedded {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out
}

func (b *singleFileBuilder) sortedUnembedded() []AssetIssue {
	out := make([]AssetIssue, 0, len(b.unembedded))
	for issue := range b.unembedded {
		out = append(out, issue)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Reason < out[j].Reason
	})
	return out
}

func (b *singleFileBuilder) rewriteIndexHTML(src string) string {
	return rewriteDocumentHTML(src, b, "index.html", map[string]bool{"index.html": true}, 0)
}

// Meta refresh may use either a semicolon or comma, with an optional URL=.
// A delay alone reloads the current document and needs no external page.
func refreshTarget(tag htmlTag) string {
	if !strings.EqualFold(strings.TrimSpace(tag.getAttr("http-equiv")), "refresh") {
		return ""
	}
	content := strings.TrimSpace(tag.getAttr("content"))
	i := strings.IndexAny(content, ";, \r\n\t")
	if i < 0 {
		return ""
	}
	target := strings.TrimLeft(content[i:], ";, \r\n\t")
	if key, value, ok := strings.Cut(target, "="); ok && strings.EqualFold(strings.TrimSpace(key), "url") {
		target = strings.TrimSpace(value)
	}
	return strings.Trim(target, "\"'")
}

func (b *singleFileBuilder) inspectPageTarget(fromFile, role, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return
	}
	c := classifyRef(fromFile, raw)
	switch c.kind {
	case refLocal:
		b.localLinks[c.resolved] = true
		b.warnings[fmt.Sprintf("File %q has %s targeting %q, which cannot navigate in a standalone offline file; export a site ZIP instead.", fromFile, role, c.resolved)] = true
	case refAPI:
		b.apiRefs[c.raw] = true
	case refLocalhost:
		b.localhostRefs[c.raw] = true
	case refExternal:
		b.externalRefs[c.raw] = true
	case refSkip:
		if isRootOrCurrentDirRef(trimmed) {
			b.localLinks[trimmed] = true
			b.warnings[localLinkWarning(fromFile, trimmed)] = true
		}
	}
}

func (b *singleFileBuilder) inspectLocalLink(fromFile, raw string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return
	}
	c := classifyRef(fromFile, raw)
	switch c.kind {
	case refLocal:
		b.localLinks[c.resolved] = true
		b.warnings[localLinkWarning(fromFile, c.resolved)] = true
	case refAPI:
		b.apiRefs[c.raw] = true
	case refLocalhost:
		b.localhostRefs[c.raw] = true
	case refSkip:
		if isRootOrCurrentDirRef(trimmed) {
			b.localLinks[trimmed] = true
			b.warnings[localLinkWarning(fromFile, trimmed)] = true
		}
	}
}

func (b *singleFileBuilder) inspectEmbeddedJS(fromFile, jsText string) {
	inspectJSRuntime(fromFile, jsText, func(warn string) {
		b.warnings[warn] = true
	}, func(call jsRuntimeCall) {
		c := classifyRef(fromFile, call.url)
		switch c.kind {
		case refExternal:
			b.externalRefs[c.raw] = true
		case refLocalhost:
			b.localhostRefs[c.raw] = true
		case refAPI:
			b.apiRefs[c.raw] = true
		case refLocal:
			warn := runtimeLocalWarning(call.kind, c.resolved, fromFile)
			b.warnings[warn] = true
			b.recordIssue(c.resolved, warn)
		}
	})
}

func (b *singleFileBuilder) embedAssetDataURI(fromFile, raw, expectedKind string) (string, bool) {
	c := classifyRef(fromFile, raw)
	switch c.kind {
	case refSkip:
		return "", false
	case refExternal:
		b.externalRefs[c.raw] = true
		return "", false
	case refLocalhost:
		b.localhostRefs[c.raw] = true
		return "", false
	case refAPI:
		b.apiRefs[c.raw] = true
		return "", false
	}
	data, ok := b.project.Files[c.resolved]
	if !ok {
		b.recordIssue(c.resolved, fmt.Sprintf("Referenced by %q but not found in project.", fromFile))
		return "", false
	}
	mime := mediaTypes[strings.ToLower(path.Ext(c.resolved))]
	if mime == "" {
		mime = "application/octet-stream"
	}
	kind := expectedKind
	if kind == "" {
		kind = assetKindForMIME(mime)
	}
	b.recordEmbedded(c.resolved, mime, kind, len(data))
	encodedLen := base64.StdEncoding.EncodedLen(len(data))
	if !b.accountOutput(encodedLen) {
		return "", false
	}
	uri := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	if c.fragment != "" {
		uri += "#" + c.fragment
	}
	return uri, true
}

func (b *singleFileBuilder) rewriteCSS(cssText, fromFile string, visited map[string]bool, depth int) string {
	if depth > maxEmbedDepth {
		b.warnings[fmt.Sprintf("CSS @import nesting exceeded maximum depth (%d) at %q.", maxEmbedDepth, fromFile)] = true
		return cssText
	}
	out, _ := rewriteCSSWith(cssText, func(raw string, isImport bool) (string, bool) {
		if b.overflowErr != nil {
			return "", false
		}
		if !isImport {
			uri, ok := b.embedAssetDataURI(fromFile, raw, "")
			if !ok {
				return "", false
			}
			return `url("` + uri + `")`, true
		}
		c := classifyRef(fromFile, raw)
		switch c.kind {
		case refSkip:
			return "", false
		case refExternal:
			b.externalRefs[c.raw] = true
			return "", false
		case refLocalhost:
			b.localhostRefs[c.raw] = true
			return "", false
		case refAPI:
			b.apiRefs[c.raw] = true
			return "", false
		}
		data, ok := b.project.Files[c.resolved]
		if !ok {
			b.recordIssue(c.resolved, fmt.Sprintf("CSS @import from %q not found in project.", fromFile))
			return "", false
		}
		if visited[c.resolved] {
			b.warnings[fmt.Sprintf("Circular CSS @import detected: %q.", c.resolved)] = true
			return fmt.Sprintf("/* circular @import skipped: %s */", c.resolved), true
		}
		b.recordEmbedded(c.resolved, mediaTypes[".css"], "stylesheet", len(data))
		visited[c.resolved] = true
		inlined := b.rewriteCSS(string(data), c.resolved, visited, depth+1)
		delete(visited, c.resolved)
		if !b.accountOutput(len(inlined)) {
			return "", false
		}
		return inlined, true
	}, func(raw string, inlined string, mediaQuery string) string {
		if mediaQuery == "" {
			return inlined
		}
		mq := strings.TrimSpace(mediaQuery)
		// Wrap plain media queries; preserve complex layer()/supports() comments cleanly.
		lower := strings.ToLower(mq)
		if strings.HasPrefix(lower, "layer") || strings.HasPrefix(lower, "supports") {
			b.warnings[fmt.Sprintf("CSS @import rule with %q in %q was inlined without condition wrapper.", mq, fromFile)] = true
			return inlined
		}
		return "@media " + mq + " {\n" + inlined + "\n}"
	})
	return out
}

func (b *singleFileBuilder) rewriteJSModule(jsText, fromFile string, stack map[string]bool, depth int) string {
	if depth > maxEmbedDepth {
		b.warnings[fmt.Sprintf("ES module import nesting exceeded maximum depth (%d) at %q.", maxEmbedDepth, fromFile)] = true
		return jsText
	}
	b.inspectEmbeddedJS(fromFile, jsText)
	if hasDynamicImport(jsText) {
		b.warnings[fmt.Sprintf("Unresolvable dynamic import() in %q; offline single-file export cannot inline it.", fromFile)] = true
	}
	return rewriteModuleSpecifiers(jsText, func(spec string) (string, bool) {
		if b.overflowErr != nil {
			return "", false
		}
		if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") && !strings.HasPrefix(spec, "/") {
			c := classifyRef(fromFile, spec)
			switch c.kind {
			case refExternal:
				b.externalRefs[c.raw] = true
			case refLocalhost:
				b.localhostRefs[c.raw] = true
			case refAPI:
				b.apiRefs[c.raw] = true
			case refSkip:
			default:
				b.recordIssue(spec, fmt.Sprintf("Bare module specifier imported by %q cannot be embedded without a bundler.", fromFile))
			}
			return "", false
		}
		c := classifyRef(fromFile, spec)
		switch c.kind {
		case refExternal:
			b.externalRefs[c.raw] = true
			return "", false
		case refLocalhost:
			b.localhostRefs[c.raw] = true
			return "", false
		case refAPI:
			b.apiRefs[c.raw] = true
			return "", false
		case refSkip:
			return "", false
		}
		if cached, ok := b.moduleCache[c.resolved]; ok {
			return cached, true
		}
		data, ok := b.project.Files[c.resolved]
		if !ok {
			b.recordIssue(c.resolved, fmt.Sprintf("ES module imported by %q not found in project.", fromFile))
			return "", false
		}
		if stack[c.resolved] {
			b.warnings[fmt.Sprintf("Circular ES module import detected: %q.", c.resolved)] = true
			return "", false
		}
		mime := mediaTypes[strings.ToLower(path.Ext(c.resolved))]
		if mime == "" {
			mime = "text/javascript; charset=utf-8"
		}
		b.recordEmbedded(c.resolved, mime, "module", len(data))
		stack[c.resolved] = true
		rewritten := b.rewriteJSModule(string(data), c.resolved, stack, depth+1)
		delete(stack, c.resolved)
		encodedLen := base64.StdEncoding.EncodedLen(len(rewritten))
		if !b.accountOutput(encodedLen) {
			return "", false
		}
		uri := "data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(rewritten))
		b.moduleCache[c.resolved] = uri
		return uri, true
	}, func(asset string) (string, bool) {
		if classifyRef(fromFile, asset).kind == refSkip && !strings.HasPrefix(asset, "data:") {
			b.recordIssue(asset, fmt.Sprintf("Cannot resolve URL relative to import.meta.url in %q.", fromFile))
		}
		return b.embedAssetDataURI(fromFile, asset, "")
	}, func() {
		b.warnings[moduleURLWarning(fromFile)] = true
	})
}

func (b *singleFileBuilder) rewriteSrcset(value, fromFile string) (string, bool) {
	candidates := parseSrcset(value)
	if len(candidates) == 0 {
		return value, false
	}
	parts := make([]string, 0, len(candidates))
	changed := false
	for _, cand := range candidates {
		u := cand.url
		if uri, ok := b.embedAssetDataURI(fromFile, cand.url, ""); ok {
			u = uri
			changed = true
		}
		if cand.descriptor != "" {
			parts = append(parts, u+" "+cand.descriptor)
		} else {
			parts = append(parts, u)
		}
	}
	if !changed {
		return value, false
	}
	return strings.Join(parts, ", "), true
}

type inlinedSprite struct {
	prefix string
	ids    map[string]bool
	ok     bool
}

type spriteCollector struct {
	byPath map[string]*inlinedSprite
	blocks []string
}

func newSpriteCollector() *spriteCollector {
	return &spriteCollector{byPath: make(map[string]*inlinedSprite)}
}

var (
	reAttrID     = regexp.MustCompile(`(?is)\bid\s*=\s*(?:"([^"]+)"|'([^']+)')`)
	reLocalURLFn = regexp.MustCompile(`(?i)url\(\s*(?:"#([^"'\s)]+)"|'#([^"'\s)]+)'|#([^)"'\s]+))\s*\)`)
	reLocalHref  = regexp.MustCompile(`(?is)(\b(?:href|xlink:href)\s*=\s*(["']))#([^"'\s>]+)`)
)

func extractSVGInner(src string) (string, bool) {
	i := 0
	openEnd := -1
	for i < len(src) {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			break
		}
		pos := i + lt
		if strings.HasPrefix(src[pos:], "<!--") {
			end := strings.Index(src[pos+4:], "-->")
			if end < 0 {
				break
			}
			i = pos + 4 + end + 3
			continue
		}
		if pos+1 >= len(src) {
			return "", false
		}
		if src[pos+1] == '?' || src[pos+1] == '!' {
			end := strings.IndexByte(src[pos+1:], '>')
			if end < 0 {
				break
			}
			i = pos + 1 + end + 1
			continue
		}
		tag, nextIdx, ok := parseStartTag(src, pos)
		if !ok {
			break
		}
		if tag.lowerName == "svg" {
			openEnd = nextIdx
			break
		}
		i = nextIdx
	}
	if openEnd < 0 {
		return "", false
	}
	closeIdx := strings.LastIndex(strings.ToLower(src[openEnd:]), "</svg")
	if closeIdx < 0 {
		return "", false
	}
	return src[openEnd : openEnd+closeIdx], true
}

func (sc *spriteCollector) rewriteUseTag(tag *htmlTag, b *singleFileBuilder, fromFile string, frameStack map[string]bool, depth int) {
	attrName := ""
	rawVal := ""
	if v, ok := tag.lookupAttr("href"); ok {
		attrName = "href"
		rawVal = v
	} else if v, ok := tag.lookupAttr("xlink:href"); ok {
		attrName = "xlink:href"
		rawVal = v
	}
	trimmed := strings.TrimSpace(rawVal)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return
	}
	c := classifyRef(fromFile, trimmed)
	switch c.kind {
	case refSkip:
		return
	case refExternal:
		b.externalRefs[c.raw] = true
		return
	case refLocalhost:
		b.localhostRefs[c.raw] = true
		return
	case refAPI:
		b.apiRefs[c.raw] = true
		return
	}
	_, frag, hasFrag := strings.Cut(trimmed, "#")
	frag = strings.TrimSpace(frag)
	if !hasFrag || frag == "" {
		b.recordIssue(c.resolved, fmt.Sprintf("SVG <use> in %q references %q without a #fragment ID.", fromFile, c.resolved))
		return
	}
	sprite, seen := sc.byPath[c.resolved]
	if seen && !sprite.ok {
		b.recordIssue(c.resolved, fmt.Sprintf("Unresolved or circular SVG reference from %q.", fromFile))
		return
	}
	if !seen {
		if depth >= maxEmbedDepth {
			b.recordIssue(c.resolved, "SVG sprite nesting exceeds the offline export limit.")
			return
		}
		sprite = &inlinedSprite{prefix: fmt.Sprintf("pdsp-%d-", len(sc.byPath)+1), ids: make(map[string]bool)}
		sc.byPath[c.resolved] = sprite
		data, ok := b.project.Files[c.resolved]
		if !ok {
			b.recordIssue(c.resolved, fmt.Sprintf("SVG sprite %q referenced by %q not found in project.", c.resolved, fromFile))
			return
		}
		if strings.ToLower(path.Ext(c.resolved)) != ".svg" {
			b.recordIssue(c.resolved, fmt.Sprintf("SVG <use> in %q points to non-SVG file %q.", fromFile, c.resolved))
			return
		}
		inner, validSVG := extractSVGInner(string(data))
		if !validSVG {
			b.recordIssue(c.resolved, fmt.Sprintf("Could not parse SVG sprite wrapper in %q.", c.resolved))
			return
		}
		for _, m := range reAttrID.FindAllStringSubmatch(inner, -1) {
			id := firstNonEmpty(m[1], m[2])
			if id != "" {
				sprite.ids[id] = true
			}
		}
		prefixed := reAttrID.ReplaceAllStringFunc(inner, func(match string) string {
			sub := reAttrID.FindStringSubmatch(match)
			id := firstNonEmpty(sub[1], sub[2])
			if id == "" || !sprite.ids[id] {
				return match
			}
			return `id="` + sprite.prefix + id + `"`
		})
		prefixed = reLocalURLFn.ReplaceAllStringFunc(prefixed, func(match string) string {
			sub := reLocalURLFn.FindStringSubmatch(match)
			id := firstNonEmpty(sub[1], firstNonEmpty(sub[2], sub[3]))
			if id == "" || !sprite.ids[id] {
				return match
			}
			return `url(#` + sprite.prefix + id + `)`
		})
		prefixed = reLocalHref.ReplaceAllStringFunc(prefixed, func(match string) string {
			sub := reLocalHref.FindStringSubmatch(match)
			id := sub[3]
			if id == "" || !sprite.ids[id] {
				return match
			}
			return sub[1] + "#" + sprite.prefix + id
		})
		// Resolve nested images, styles and other sprites relative to the SVG,
		// before moving its symbols into the containing document.
		var content strings.Builder
		rewriteHTML(prefixed, &content, b, c.resolved, frameStack, depth+1, sc)
		if b.overflowErr != nil {
			return
		}
		block := `<svg xmlns="http://www.w3.org/2000/svg" data-pd-src="` + html.EscapeString(c.resolved) +
			`" aria-hidden="true" style="position:absolute;width:0;height:0;overflow:hidden">` + content.String() + "</svg>\n"
		if !b.accountOutput(len(block)) {
			return
		}
		b.recordEmbedded(c.resolved, "image/svg+xml", "image", len(data))
		sc.blocks = append(sc.blocks, block)
		sprite.ok = true
	}
	if !sprite.ok {
		return
	}
	if !sprite.ids[frag] {
		b.recordIssue(c.resolved, fmt.Sprintf("SVG symbol %q referenced in %q not found in %q.", "#"+frag, fromFile, c.resolved))
		return
	}
	target := "#" + sprite.prefix + frag
	if attrName == "xlink:href" {
		tag.deleteAttr("xlink:href")
	}
	tag.setAttr("href", target)
}

func rewriteDocumentHTML(src string, b *singleFileBuilder, fromFile string, frameStack map[string]bool, depth int) string {
	var out strings.Builder
	out.Grow(len(src))
	sprites := newSpriteCollector()
	rewriteHTML(src, &out, b, fromFile, frameStack, depth, sprites)
	if b.overflowErr != nil {
		return ""
	}
	result := out.String()
	if len(sprites.blocks) > 0 {
		result = injectBeforeClosingTag(result, "body", strings.Join(sprites.blocks, ""))
	}
	return result
}

func rewriteHTML(src string, out *strings.Builder, b *singleFileBuilder, fromFile string, frameStack map[string]bool, depth int, sprites *spriteCollector) {
	i := 0
	for i < len(src) {
		if b.overflowErr != nil {
			return
		}
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			out.WriteString(src[i:])
			return
		}
		out.WriteString(src[i : i+lt])
		i += lt

		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				out.WriteString(src[i:])
				return
			}
			out.WriteString(src[i : i+4+end+3])
			i += 4 + end + 3
			continue
		}
		if i+1 >= len(src) {
			out.WriteString(src[i:])
			return
		}
		if src[i+1] == '!' || src[i+1] == '?' {
			end := strings.IndexByte(src[i+1:], '>')
			if end < 0 {
				out.WriteString(src[i:])
				return
			}
			out.WriteString(src[i : i+1+end+1])
			i += 1 + end + 1
			continue
		}
		if src[i+1] == '/' {
			end := strings.IndexByte(src[i+2:], '>')
			if end < 0 {
				out.WriteString(src[i:])
				return
			}
			out.WriteString(src[i : i+2+end+1])
			i += 2 + end + 1
			continue
		}
		if !isASCIIAlpha(src[i+1]) {
			out.WriteByte('<')
			i++
			continue
		}

		tag, nextIdx, ok := parseStartTag(src, i)
		if !ok {
			out.WriteString(src[i:])
			return
		}
		i = nextIdx

		if depth == 0 {
			if tag.lowerName == "meta" && strings.EqualFold(strings.TrimSpace(tag.getAttr("name")), "generator") {
				b.hasGenerator = true
			}
			if tag.hasAttr("data-pd-portable") {
				b.hasPortableTag = true
			}
		}

		switch tag.lowerName {
		case "style":
			body, after, found := readRawTextElement(src, i, "style")
			if !found {
				out.WriteString(tag.render())
				out.WriteString(src[i:])
				return
			}
			i = after
			rewritten := b.rewriteCSS(body, fromFile, map[string]bool{}, 0)
			out.WriteString(tag.render())
			out.WriteString(escapeStyleEnd(rewritten))
			out.WriteString("</style>")
			continue
		case "script":
			body, after, found := readRawTextElement(src, i, "script")
			if !found {
				out.WriteString(tag.render())
				out.WriteString(src[i:])
				return
			}
			i = after
			b.emitScriptTag(tag, body, out, fromFile)
			continue
		case "a":
			if tag.hasAttr("download") {
				rewriteURLAttr(&tag, "href", b, fromFile)
			} else if href, ok := tag.lookupAttr("href"); ok {
				b.inspectLocalLink(fromFile, href)
			}
		case "meta":
			b.inspectPageTarget(fromFile, "meta refresh", refreshTarget(tag))
		case "form":
			if action, ok := tag.lookupAttr("action"); ok {
				b.inspectPageTarget(fromFile, "form action", action)
			}
		case "button":
			if formaction, ok := tag.lookupAttr("formaction"); ok {
				b.inspectPageTarget(fromFile, "button formaction", formaction)
			}
		case "input":
			if formaction, ok := tag.lookupAttr("formaction"); ok {
				b.inspectPageTarget(fromFile, "input formaction", formaction)
			}
			rewriteURLAttr(&tag, "src", b, fromFile)
		case "link":
			if b.emitLinkTag(tag, out, fromFile) {
				continue
			}
		case "iframe":
			if b.emitIframeTag(tag, out, fromFile, frameStack, depth) {
				continue
			}
		case "img", "source", "track":
			rewriteURLAttr(&tag, "src", b, fromFile)
			if srcset, ok := tag.lookupAttr("srcset"); ok {
				if updated, changed := b.rewriteSrcset(srcset, fromFile); changed {
					tag.setAttr("srcset", updated)
				}
			}
		case "video":
			rewriteURLAttr(&tag, "src", b, fromFile)
			rewriteURLAttr(&tag, "poster", b, fromFile)
		case "audio", "embed":
			rewriteURLAttr(&tag, "src", b, fromFile)
		case "object":
			rewriteURLAttr(&tag, "data", b, fromFile)
		case "use":
			sprites.rewriteUseTag(&tag, b, fromFile, frameStack, depth)
		case "image", "feimage":
			rewriteURLAttr(&tag, "href", b, fromFile)
			rewriteURLAttr(&tag, "xlink:href", b, fromFile)
		}

		if styleAttr, ok := tag.lookupAttr("style"); ok {
			rewritten := b.rewriteCSS(styleAttr, fromFile, map[string]bool{}, 0)
			if rewritten != styleAttr {
				tag.setAttr("style", rewritten)
			}
		}
		out.WriteString(tag.render())
	}
}

func rewriteURLAttr(tag *htmlTag, attrName string, b *singleFileBuilder, fromFile string) {
	val, ok := tag.lookupAttr(attrName)
	if !ok {
		return
	}
	if uri, changed := b.embedAssetDataURI(fromFile, val, ""); changed {
		tag.setAttr(attrName, uri)
	}
}

func (b *singleFileBuilder) emitIframeTag(tag htmlTag, out *strings.Builder, fromFile string, frameStack map[string]bool, depth int) bool {
	// srcdoc takes precedence over src and inherits the parent's base URL.
	if inline, ok := tag.lookupAttr("srcdoc"); ok {
		if depth >= maxEmbedDepth {
			b.recordIssue(fromFile, "Iframe srcdoc nesting exceeds the offline export limit.")
			return false
		}
		body := rewriteDocumentHTML(inline, b, fromFile, frameStack, depth+1)
		if b.overflowErr != nil {
			return true
		}
		tag.deleteAttr("src")
		tag.setAttr("srcdoc", body)
		if style, ok := tag.lookupAttr("style"); ok {
			tag.setAttr("style", b.rewriteCSS(style, fromFile, map[string]bool{}, 0))
		}
		out.WriteString(tag.render())
		return true
	}
	srcAttr, hasSrc := tag.lookupAttr("src")
	if !hasSrc {
		return false
	}
	c := classifyRef(fromFile, srcAttr)
	switch c.kind {
	case refSkip:
		return false
	case refExternal:
		b.externalRefs[c.raw] = true
		return false
	case refLocalhost:
		b.localhostRefs[c.raw] = true
		return false
	case refAPI:
		b.apiRefs[c.raw] = true
		return false
	}
	data, ok := b.project.Files[c.resolved]
	if !ok {
		b.recordIssue(c.resolved, fmt.Sprintf("Frame referenced by %q not found in project.", fromFile))
		return false
	}
	ext := strings.ToLower(path.Ext(c.resolved))
	if ext != ".html" && ext != ".htm" {
		b.recordIssue(c.resolved, fmt.Sprintf("Non-HTML frame %q referenced by %q cannot be inlined into srcdoc.", c.resolved, fromFile))
		b.warnings[fmt.Sprintf("Frame %q referenced by %q is not an HTML file and cannot be inlined offline.", c.resolved, fromFile)] = true
		return false
	}
	if frameStack[c.resolved] {
		b.warnings[fmt.Sprintf("Circular iframe reference detected: %q.", c.resolved)] = true
		b.recordIssue(c.resolved, fmt.Sprintf("Circular iframe reference from %q.", fromFile))
		return false
	}
	if depth >= maxEmbedDepth {
		b.warnings[fmt.Sprintf("Iframe nesting exceeded maximum depth (%d) at %q.", maxEmbedDepth, fromFile)] = true
		b.recordIssue(c.resolved, fmt.Sprintf("Iframe nesting exceeded maximum depth (%d) at %q.", maxEmbedDepth, fromFile))
		return false
	}
	mime := mediaTypes[ext]
	if mime == "" {
		mime = "text/html; charset=utf-8"
	}
	b.recordEmbedded(c.resolved, mime, "frame", len(data))
	if !b.accountOutput(len(data)) {
		return true
	}
	frameStack[c.resolved] = true
	frameHTML := rewriteDocumentHTML(string(data), b, c.resolved, frameStack, depth+1)
	delete(frameStack, c.resolved)
	if b.overflowErr != nil {
		return true
	}
	if styleAttr, ok := tag.lookupAttr("style"); ok {
		rewritten := b.rewriteCSS(styleAttr, fromFile, map[string]bool{}, 0)
		if rewritten != styleAttr {
			tag.setAttr("style", rewritten)
		}
	}
	tag.deleteAttr("src")
	tag.setAttr("srcdoc", frameHTML)
	tag.setAttr("data-pd-src", c.resolved)
	out.WriteString(tag.render())
	return true
}

func (b *singleFileBuilder) emitLinkTag(tag htmlTag, out *strings.Builder, fromFile string) bool {
	rel := strings.ToLower(tag.getAttr("rel"))
	if isMetadataRel(rel) {
		return false
	}
	href, hasHref := tag.lookupAttr("href")
	if !hasHref {
		return false
	}
	relTokens := strings.Fields(rel)
	isStylesheet := containsToken(relTokens, "stylesheet")
	isIcon := containsToken(relTokens, "icon") || containsToken(relTokens, "apple-touch-icon") ||
		containsToken(relTokens, "apple-touch-icon-precomposed") || containsToken(relTokens, "mask-icon")
	isManifest := containsToken(relTokens, "manifest")

	if isStylesheet {
		c := classifyRef(fromFile, href)
		switch c.kind {
		case refExternal:
			b.externalRefs[c.raw] = true
			return false
		case refLocalhost:
			b.localhostRefs[c.raw] = true
			return false
		case refAPI:
			b.apiRefs[c.raw] = true
			return false
		case refSkip:
			return false
		}
		data, ok := b.project.Files[c.resolved]
		if !ok {
			b.recordIssue(c.resolved, fmt.Sprintf("Stylesheet referenced by %q not found in project.", fromFile))
			return false
		}
		b.recordEmbedded(c.resolved, mediaTypes[".css"], "stylesheet", len(data))
		visited := map[string]bool{c.resolved: true}
		rewritten := b.rewriteCSS(string(data), c.resolved, visited, 1)
		if !b.accountOutput(len(rewritten)) {
			return true
		}
		styleTag := htmlTag{name: "style", lowerName: "style"}
		styleTag.setAttr("data-pd-src", c.resolved)
		for _, attr := range tag.attrs {
			switch attr.lowerName {
			case "href", "rel", "integrity", "crossorigin", "as", "referrerpolicy", "fetchpriority":
				continue
			default:
				styleTag.attrs = append(styleTag.attrs, attr)
			}
		}
		out.WriteString(styleTag.render())
		out.WriteString(escapeStyleEnd(rewritten))
		out.WriteString("</style>")
		return true
	}

	if isIcon || isManifest {
		kind := "icon"
		if isManifest {
			kind = "manifest"
		}
		if uri, changed := b.embedAssetDataURI(fromFile, href, kind); changed {
			tag.setAttr("href", uri)
			tag.deleteAttr("integrity")
			tag.deleteAttr("crossorigin")
			out.WriteString(tag.render())
			return true
		}
		return false
	}

	// Track other external links (e.g. preload, preconnect, dns-prefetch).
	if c := classifyRef(fromFile, href); c.kind == refExternal {
		b.externalRefs[c.raw] = true
	} else if c.kind == refLocalhost {
		b.localhostRefs[c.raw] = true
	} else if c.kind == refAPI {
		b.apiRefs[c.raw] = true
	}
	return false
}

func (b *singleFileBuilder) emitScriptTag(tag htmlTag, body string, out *strings.Builder, fromFile string) {
	scriptType := strings.ToLower(strings.TrimSpace(tag.getAttr("type")))
	isModule := scriptType == "module"
	isClassic := isClassicJSType(scriptType)

	srcAttr, hasSrc := tag.lookupAttr("src")
	if !hasSrc {
		if isModule {
			b.inspectEmbeddedJS(fromFile, body)
			rewritten := b.rewriteJSModule(body, fromFile, map[string]bool{}, 0)
			out.WriteString(tag.render())
			out.WriteString(escapeScriptEnd(rewritten))
			out.WriteString("</script>")
			return
		}
		if isClassic {
			b.inspectEmbeddedJS(fromFile, body)
		}
		out.WriteString(tag.render())
		out.WriteString(body)
		out.WriteString("</script>")
		return
	}

	c := classifyRef(fromFile, srcAttr)
	switch c.kind {
	case refExternal:
		b.externalRefs[c.raw] = true
		out.WriteString(tag.render())
		out.WriteString(body)
		out.WriteString("</script>")
		return
	case refLocalhost:
		b.localhostRefs[c.raw] = true
		out.WriteString(tag.render())
		out.WriteString(body)
		out.WriteString("</script>")
		return
	case refAPI:
		b.apiRefs[c.raw] = true
		out.WriteString(tag.render())
		out.WriteString(body)
		out.WriteString("</script>")
		return
	case refSkip:
		out.WriteString(tag.render())
		out.WriteString(body)
		out.WriteString("</script>")
		return
	}

	data, ok := b.project.Files[c.resolved]
	if !ok {
		b.recordIssue(c.resolved, fmt.Sprintf("Script referenced by %q not found in project.", fromFile))
		out.WriteString(tag.render())
		out.WriteString(body)
		out.WriteString("</script>")
		return
	}

	if isModule {
		b.inspectEmbeddedJS(c.resolved, string(data))
		var uri string
		if cached, ok := b.moduleCache[c.resolved]; ok {
			uri = cached
		} else {
			mime := mediaTypes[strings.ToLower(path.Ext(c.resolved))]
			if mime == "" {
				mime = "text/javascript; charset=utf-8"
			}
			b.recordEmbedded(c.resolved, mime, "module", len(data))
			stack := map[string]bool{c.resolved: true}
			rewritten := b.rewriteJSModule(string(data), c.resolved, stack, 1)
			encodedLen := base64.StdEncoding.EncodedLen(len(rewritten))
			if !b.accountOutput(encodedLen) {
				return
			}
			uri = "data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(rewritten))
			b.moduleCache[c.resolved] = uri
		}
		tag.setAttr("src", uri)
		tag.setAttr("data-pd-src", c.resolved)
		tag.deleteAttr("integrity")
		tag.deleteAttr("crossorigin")
		out.WriteString(tag.render())
		out.WriteString("</script>")
		return
	}

	if isClassic {
		b.inspectEmbeddedJS(c.resolved, string(data))
		mime := mediaTypes[strings.ToLower(path.Ext(c.resolved))]
		if mime == "" {
			mime = "text/javascript; charset=utf-8"
		}
		b.recordEmbedded(c.resolved, mime, "script", len(data))
		// Preserve defer and async execution timing via data: URI.
		if tag.hasAttr("defer") || tag.hasAttr("async") {
			encodedLen := base64.StdEncoding.EncodedLen(len(data))
			if !b.accountOutput(encodedLen) {
				return
			}
			uri := "data:text/javascript;base64," + base64.StdEncoding.EncodeToString(data)
			tag.setAttr("src", uri)
			tag.setAttr("data-pd-src", c.resolved)
			tag.deleteAttr("integrity")
			tag.deleteAttr("crossorigin")
			out.WriteString(tag.render())
			out.WriteString("</script>")
			return
		}
		if !b.accountOutput(len(data)) {
			return
		}
		tag.deleteAttr("src")
		tag.deleteAttr("integrity")
		tag.deleteAttr("crossorigin")
		tag.setAttr("data-pd-src", c.resolved)
		out.WriteString(tag.render())
		out.WriteString(escapeScriptEnd(string(data)))
		out.WriteString("</script>")
		return
	}

	if uri, changed := b.embedAssetDataURI(fromFile, srcAttr, "script"); changed {
		tag.setAttr("src", uri)
		tag.deleteAttr("integrity")
		tag.deleteAttr("crossorigin")
		out.WriteString(tag.render())
		out.WriteString("</script>")
		return
	}
	out.WriteString(tag.render())
	out.WriteString(body)
	out.WriteString("</script>")
}

func strictError(analysis CompatibilityReport, report SingleFileReport) error {
	if len(analysis.SourceRefs) > 0 {
		return fmt.Errorf("strict export failed: project references unbuilt source files (%s)", strings.Join(analysis.SourceRefs, ", "))
	}
	if len(report.UnembeddedAssets) > 0 {
		return fmt.Errorf("strict export failed: could not embed %q (%s)", report.UnembeddedAssets[0].Path, report.UnembeddedAssets[0].Reason)
	}
	if len(report.LocalLinks) > 0 {
		return fmt.Errorf("strict export failed: local page link %q cannot work in a standalone offline file", report.LocalLinks[0])
	}
	if len(report.ExternalRefs) > 0 {
		return fmt.Errorf("strict export failed: external reference %q cannot be embedded offline", report.ExternalRefs[0])
	}
	if len(report.LocalhostRefs) > 0 {
		return fmt.Errorf("strict export failed: localhost reference %q is unavailable offline", report.LocalhostRefs[0])
	}
	if len(report.APIRefs) > 0 {
		return fmt.Errorf("strict export failed: API reference %q requires a backend", report.APIRefs[0])
	}
	if len(report.Warnings) > 0 {
		return fmt.Errorf("strict export failed: %s", report.Warnings[0])
	}
	if len(analysis.DynamicWarnings) > 0 {
		return fmt.Errorf("strict export failed: %s", analysis.DynamicWarnings[0])
	}
	if report.Status != "ready" {
		return fmt.Errorf("strict export failed: compatibility status is %s", report.Status)
	}
	return nil
}

// --- HTML tokenizer helpers ---

type htmlAttr struct {
	name      string
	lowerName string
	rawValue  string
	value     string
	hasValue  bool
	quote     byte
	modified  bool
}

type htmlTag struct {
	name        string
	lowerName   string
	attrs       []htmlAttr
	selfClosing bool
}

func (t *htmlTag) lookupAttr(lower string) (string, bool) {
	for _, a := range t.attrs {
		if a.lowerName == lower {
			return a.value, true
		}
	}
	return "", false
}

func (t *htmlTag) getAttr(lower string) string {
	v, _ := t.lookupAttr(lower)
	return v
}

func (t *htmlTag) hasAttr(lower string) bool {
	for _, a := range t.attrs {
		if a.lowerName == lower {
			return true
		}
	}
	return false
}

func (t *htmlTag) setAttr(name, value string) {
	lower := strings.ToLower(name)
	for i := range t.attrs {
		if t.attrs[i].lowerName == lower {
			t.attrs[i].value = value
			t.attrs[i].hasValue = true
			t.attrs[i].quote = '"'
			t.attrs[i].modified = true
			return
		}
	}
	t.attrs = append(t.attrs, htmlAttr{
		name:      name,
		lowerName: lower,
		value:     value,
		hasValue:  true,
		quote:     '"',
		modified:  true,
	})
}

func (t *htmlTag) deleteAttr(lower string) {
	out := t.attrs[:0]
	for _, a := range t.attrs {
		if a.lowerName != lower {
			out = append(out, a)
		}
	}
	t.attrs = out
}

func (t *htmlTag) render() string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(t.name)
	for _, a := range t.attrs {
		b.WriteByte(' ')
		b.WriteString(a.name)
		if !a.hasValue {
			continue
		}
		b.WriteByte('=')
		if a.modified {
			b.WriteByte('"')
			b.WriteString(html.EscapeString(a.value))
			b.WriteByte('"')
			continue
		}
		if a.quote != 0 {
			b.WriteByte(a.quote)
			b.WriteString(a.rawValue)
			b.WriteByte(a.quote)
		} else {
			b.WriteString(a.rawValue)
		}
	}
	if t.selfClosing {
		b.WriteString("/>")
	} else {
		b.WriteByte('>')
	}
	return b.String()
}

type htmlCallbacks struct {
	onStartTag func(htmlTag)
	onStyle    func(string)
	onScript   func(htmlTag, string)
}

func scanHTML(src string, cb htmlCallbacks) {
	i := 0
	for i < len(src) {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			return
		}
		i += lt
		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				return
			}
			i += 4 + end + 3
			continue
		}
		if i+1 >= len(src) {
			return
		}
		if src[i+1] == '!' || src[i+1] == '?' || src[i+1] == '/' {
			end := strings.IndexByte(src[i+1:], '>')
			if end < 0 {
				return
			}
			i += 1 + end + 1
			continue
		}
		if !isASCIIAlpha(src[i+1]) {
			i++
			continue
		}
		tag, nextIdx, ok := parseStartTag(src, i)
		if !ok {
			return
		}
		i = nextIdx
		if cb.onStartTag != nil {
			cb.onStartTag(tag)
		}
		if tag.lowerName == "style" {
			body, after, found := readRawTextElement(src, i, "style")
			if !found {
				return
			}
			i = after
			if cb.onStyle != nil {
				cb.onStyle(body)
			}
		} else if tag.lowerName == "script" {
			body, after, found := readRawTextElement(src, i, "script")
			if !found {
				return
			}
			i = after
			if cb.onScript != nil {
				cb.onScript(tag, body)
			}
		}
	}
}

func parseStartTag(src string, start int) (htmlTag, int, bool) {
	i := start + 1
	nameStart := i
	for i < len(src) && !isHTMLSpace(src[i]) && src[i] != '>' && src[i] != '/' {
		i++
	}
	name := src[nameStart:i]
	tag := htmlTag{name: name, lowerName: strings.ToLower(name)}

	for {
		for i < len(src) && isHTMLSpace(src[i]) {
			i++
		}
		if i >= len(src) {
			return tag, i, false
		}
		if src[i] == '>' {
			return tag, i + 1, true
		}
		if src[i] == '/' {
			if i+1 < len(src) && src[i+1] == '>' {
				tag.selfClosing = true
				return tag, i + 2, true
			}
			i++
			continue
		}
		attrStart := i
		for i < len(src) && !isHTMLSpace(src[i]) && src[i] != '=' && src[i] != '>' && src[i] != '/' {
			i++
		}
		attrName := src[attrStart:i]
		for i < len(src) && isHTMLSpace(src[i]) {
			i++
		}
		attr := htmlAttr{name: attrName, lowerName: strings.ToLower(attrName)}
		if i < len(src) && src[i] == '=' {
			i++
			for i < len(src) && isHTMLSpace(src[i]) {
				i++
			}
			if i >= len(src) {
				return tag, i, false
			}
			attr.hasValue = true
			if src[i] == '"' || src[i] == '\'' {
				q := src[i]
				attr.quote = q
				i++
				valStart := i
				for i < len(src) && src[i] != q {
					i++
				}
				if i >= len(src) {
					return tag, i, false
				}
				attr.rawValue = src[valStart:i]
				attr.value = html.UnescapeString(attr.rawValue)
				i++
			} else {
				valStart := i
				for i < len(src) && !isHTMLSpace(src[i]) && src[i] != '>' {
					i++
				}
				raw := src[valStart:i]
				if strings.HasSuffix(raw, "/") && i < len(src) && src[i] == '>' {
					raw = strings.TrimSuffix(raw, "/")
					i--
				}
				attr.rawValue = raw
				attr.value = html.UnescapeString(raw)
			}
		}
		if attr.name != "" {
			tag.attrs = append(tag.attrs, attr)
		}
	}
}

func readRawTextElement(src string, start int, tagName string) (body string, after int, ok bool) {
	needle := "</" + tagName
	i := start
	for i < len(src) {
		rel := strings.IndexByte(src[i:], '<')
		if rel < 0 {
			return "", len(src), false
		}
		pos := i + rel
		if len(src)-pos >= len(needle)+1 && strings.EqualFold(src[pos:pos+len(needle)], needle) {
			next := src[pos+len(needle)]
			if next == '>' || next == '/' || isHTMLSpace(next) {
				gt := strings.IndexByte(src[pos+len(needle):], '>')
				if gt < 0 {
					return "", len(src), false
				}
				return src[start:pos], pos + len(needle) + gt + 1, true
			}
		}
		i = pos + 1
	}
	return "", len(src), false
}

// --- CSS scanner/rewriter ---

func rewriteCSSWith(src string, replace func(raw string, isImport bool) (string, bool), wrapImport func(raw, inlined, mediaQuery string) string) (string, bool) {
	var out strings.Builder
	out.Grow(len(src))
	changed := false
	depth, imageSetDepth := 0, -1
	i := 0
	for i < len(src) {
		ch := src[i]
		// Copy CSS comments verbatim.
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				out.WriteString(src[i:])
				return out.String(), changed
			}
			out.WriteString(src[i : i+2+end+2])
			i += 2 + end + 2
			continue
		}
		// Only top-level strings in image-set() are URLs. Leave type("…"),
		// gradients, comments and unrelated CSS strings alone.
		if ch == '"' || ch == '\'' {
			end := skipQuotedString(src, i)
			if depth == imageSetDepth {
				if rep, ok := replace(unquoteCSSString(src[i:end]), false); ok {
					out.WriteString(rep)
					changed = true
					i = end
					continue
				}
			}
			out.WriteString(src[i:end])
			i = end
			continue
		}
		if ch == '(' {
			depth++
			for _, name := range []string{"image-set", "-webkit-image-set"} {
				start := i - len(name)
				if start >= 0 && (start == 0 || !isCSSIdentChar(src[start-1])) && strings.EqualFold(src[start:i], name) {
					imageSetDepth = depth
					break
				}
			}
		} else if ch == ')' && depth > 0 {
			if depth == imageSetDepth {
				imageSetDepth = -1
			}
			depth--
		}
		// Match @import rules.
		if ch == '@' && hasPrefixFold(src[i:], "@import") && (i+7 >= len(src) || !isCSSIdentChar(src[i+7])) {
			rule, nextIdx, ok := parseCSSImport(src, i)
			if ok {
				if rep, didReplace := replace(rule.raw, true); didReplace {
					if wrapImport != nil {
						rep = wrapImport(rule.raw, rep, rule.media)
					}
					out.WriteString(rep)
					changed = true
				} else {
					out.WriteString(src[i:nextIdx])
				}
				i = nextIdx
				continue
			}
		}
		// Match url(...) tokens.
		if (ch == 'u' || ch == 'U') && hasPrefixFold(src[i:], "url(") && (i == 0 || !isCSSIdentChar(src[i-1])) {
			raw, nextIdx, ok := parseCSSURL(src, i+4)
			if ok {
				if rep, didReplace := replace(raw, false); didReplace {
					out.WriteString(rep)
					changed = true
				} else {
					out.WriteString(src[i:nextIdx])
				}
				i = nextIdx
				continue
			}
		}
		out.WriteByte(ch)
		i++
	}
	return out.String(), changed
}

type cssImportRule struct {
	raw   string
	media string
}

func parseCSSImport(src string, start int) (cssImportRule, int, bool) {
	i := start + len("@import")
	for i < len(src) && isHTMLSpace(src[i]) {
		i++
	}
	if i >= len(src) {
		return cssImportRule{}, start, false
	}
	var raw string
	switch {
	case src[i] == '"' || src[i] == '\'':
		end := skipQuotedString(src, i)
		if end > len(src) || end <= i+1 {
			return cssImportRule{}, start, false
		}
		raw = unquoteCSSString(src[i:end])
		i = end
	case hasPrefixFold(src[i:], "url("):
		var ok bool
		raw, i, ok = parseCSSURL(src, i+4)
		if !ok {
			return cssImportRule{}, start, false
		}
	default:
		return cssImportRule{}, start, false
	}
	mediaStart := i
	depth := 0
	for i < len(src) {
		ch := src[i]
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return cssImportRule{}, start, false
			}
			i += 2 + end + 2
			continue
		}
		if ch == '"' || ch == '\'' {
			i = skipQuotedString(src, i)
			continue
		}
		if ch == '(' {
			depth++
		} else if ch == ')' && depth > 0 {
			depth--
		} else if ch == ';' && depth == 0 {
			return cssImportRule{raw: raw, media: strings.TrimSpace(src[mediaStart:i])}, i + 1, true
		}
		i++
	}
	return cssImportRule{raw: raw, media: strings.TrimSpace(src[mediaStart:])}, len(src), true
}

func parseCSSURL(src string, start int) (raw string, nextIdx int, ok bool) {
	i := start
	for i < len(src) && isHTMLSpace(src[i]) {
		i++
	}
	if i >= len(src) {
		return "", start, false
	}
	if src[i] == '"' || src[i] == '\'' {
		end := skipQuotedString(src, i)
		raw = unquoteCSSString(src[i:end])
		i = end
		for i < len(src) && isHTMLSpace(src[i]) {
			i++
		}
		if i >= len(src) || src[i] != ')' {
			return "", start, false
		}
		return raw, i + 1, true
	}
	valStart := i
	for i < len(src) && src[i] != ')' {
		if src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		i++
	}
	if i >= len(src) {
		return "", start, false
	}
	return strings.TrimSpace(src[valStart:i]), i + 1, true
}

func unquoteCSSString(quoted string) string {
	if len(quoted) >= 2 && (quoted[0] == '"' || quoted[0] == '\'') && quoted[len(quoted)-1] == quoted[0] {
		return quoted[1 : len(quoted)-1]
	}
	return quoted
}

// --- srcset parser (HTML Living Standard microsyntax) ---

type srcsetCandidate struct {
	url        string
	descriptor string
}

func parseSrcset(value string) []srcsetCandidate {
	var out []srcsetCandidate
	i := 0
	for i < len(value) {
		for i < len(value) && (isHTMLSpace(value[i]) || value[i] == ',') {
			i++
		}
		if i >= len(value) {
			break
		}
		urlStart := i
		for i < len(value) && !isHTMLSpace(value[i]) {
			i++
		}
		rawURL := value[urlStart:i]
		if strings.HasSuffix(rawURL, ",") {
			rawURL = strings.TrimRight(rawURL, ",")
			if rawURL != "" {
				out = append(out, srcsetCandidate{url: rawURL})
			}
			continue
		}
		for i < len(value) && isHTMLSpace(value[i]) {
			i++
		}
		descStart := i
		parens := 0
		for i < len(value) {
			ch := value[i]
			if ch == '(' {
				parens++
			} else if ch == ')' && parens > 0 {
				parens--
			} else if ch == ',' && parens == 0 {
				break
			}
			i++
		}
		desc := strings.TrimSpace(value[descStart:i])
		if i < len(value) && value[i] == ',' {
			i++
		}
		if rawURL != "" {
			out = append(out, srcsetCandidate{url: rawURL, descriptor: desc})
		}
	}
	return out
}

// --- JS scanner / ES module specifier rewriter ---

func stripJSCommentsAndStrings(src string) string {
	var out strings.Builder
	out.Grow(len(src))
	i := 0
	for i < len(src) {
		ch := src[i]
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				break
			}
			out.WriteByte(' ')
			i += 2 + end + 2
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			end := skipJSString(src, i)
			out.WriteString(`""`)
			i = end
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.String()
}

func hasDynamicImport(src string) bool {
	i := 0
	for i < len(src) {
		ch := src[i]
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += 2 + end + 2
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			i = skipJSString(src, i)
			continue
		}
		if hasPrefixIdentBoundary(src, i, "import") {
			j := skipJSWSAndComments(src, i+6)
			if j < len(src) && src[j] == '(' {
				k := skipJSWSAndComments(src, j+1)
				if k >= len(src) {
					return false
				}
				if src[k] == '"' || src[k] == '\'' {
					end := skipQuotedString(src, k)
					after := skipJSWSAndComments(src, end)
					if after < len(src) && src[after] == ')' {
						i = after + 1
						continue
					}
					return true
				}
				if src[k] == '`' {
					end := skipJSString(src, k)
					if strings.Contains(src[k:end], "${") {
						return true
					}
					after := skipJSWSAndComments(src, end)
					if after < len(src) && src[after] == ')' {
						i = after + 1
						continue
					}
					return true
				}
				return true
			}
		}
		i++
	}
	return false
}

func moduleURLWarning(fromFile string) string {
	return fmt.Sprintf("Cannot resolve import.meta.url in %q offline; use a literal new URL path or export a site ZIP.", fromFile)
}

// A module embedded as a data URL no longer has a directory. Recognize static
// new URL("path", import.meta.url) without touching comments or string contents.
func moduleAssetURL(src string, start int) (string, int, bool) {
	i := skipJSWSAndComments(src, start+3)
	if !hasPrefixIdentBoundary(src, i, "URL") {
		return "", 0, false
	}
	i = skipJSWSAndComments(src, i+3)
	if nextByte(src, i) != '(' {
		return "", 0, false
	}
	i = skipJSWSAndComments(src, i+1)
	if nextByte(src, i) != '"' && nextByte(src, i) != '\'' {
		return "", 0, false
	}
	end := skipQuotedString(src, i)
	if end <= i+2 || end >= len(src) || strings.Contains(src[i:end], "\\") {
		return "", 0, false
	}
	raw := src[i+1 : end-1]
	i = skipJSWSAndComments(src, end)
	if nextByte(src, i) != ',' {
		return "", 0, false
	}
	i = skipJSWSAndComments(src, i+1)
	if !strings.HasPrefix(src[i:], "import.meta.url") {
		return "", 0, false
	}
	i = skipJSWSAndComments(src, i+len("import.meta.url"))
	if nextByte(src, i) != ')' {
		return "", 0, false
	}
	return raw, i + 1, true
}

func rewriteModuleSpecifiers(src string, replace, asset func(string) (string, bool), unsupportedURL func()) string {
	var out strings.Builder
	out.Grow(len(src))
	i := 0
	for i < len(src) {
		ch := src[i]
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			start := i
			for i < len(src) && src[i] != '\n' {
				i++
			}
			out.WriteString(src[start:i])
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				out.WriteString(src[i:])
				return out.String()
			}
			out.WriteString(src[i : i+2+end+2])
			i += 2 + end + 2
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			end := skipJSString(src, i)
			out.WriteString(src[i:end])
			i = end
			continue
		}
		if hasPrefixIdentBoundary(src, i, "new") {
			if raw, end, ok := moduleAssetURL(src, i); ok {
				if uri, embedded := asset(raw); embedded {
					quoted, _ := json.Marshal(uri)
					out.WriteString("new URL(")
					out.Write(quoted)
					out.WriteByte(')')
				} else {
					out.WriteString(src[i:end])
				}
				i = end
				continue
			}
		}
		if hasPrefixIdentBoundary(src, i, "import") {
			if strings.HasPrefix(src[i:], "import.meta.url") {
				unsupportedURL()
			}
			if specStart, specEnd, ok := matchImportSpecifier(src, i); ok {
				out.WriteString(src[i:specStart])
				quote := src[specStart]
				spec := src[specStart+1 : specEnd-1]
				if rep, changed := replace(spec); changed {
					out.WriteByte(quote)
					out.WriteString(rep)
					out.WriteByte(quote)
				} else {
					out.WriteString(src[specStart:specEnd])
				}
				i = specEnd
				continue
			}
		}
		if hasPrefixIdentBoundary(src, i, "export") {
			if specStart, specEnd, ok := matchExportFromSpecifier(src, i); ok {
				out.WriteString(src[i:specStart])
				quote := src[specStart]
				spec := src[specStart+1 : specEnd-1]
				if rep, changed := replace(spec); changed {
					out.WriteByte(quote)
					out.WriteString(rep)
					out.WriteByte(quote)
				} else {
					out.WriteString(src[specStart:specEnd])
				}
				i = specEnd
				continue
			}
		}
		out.WriteByte(ch)
		i++
	}
	return out.String()
}

func matchImportSpecifier(src string, start int) (specStart, specEnd int, ok bool) {
	j := skipJSWSAndComments(src, start+6)
	if j >= len(src) {
		return 0, 0, false
	}
	// Side-effect import: import "./mod.js"
	if src[j] == '"' || src[j] == '\'' {
		end := skipQuotedString(src, j)
		return j, end, end > j+1
	}
	// Static literal dynamic import: import("./mod.js")
	if src[j] == '(' {
		k := skipJSWSAndComments(src, j+1)
		if k < len(src) && (src[k] == '"' || src[k] == '\'') {
			end := skipQuotedString(src, k)
			after := skipJSWSAndComments(src, end)
			if after < len(src) && src[after] == ')' {
				return k, end, end > k+1
			}
		}
		return 0, 0, false
	}
	// import.meta is not a module specifier.
	if src[j] == '.' {
		return 0, 0, false
	}
	return findFromSpecifier(src, j)
}

func matchExportFromSpecifier(src string, start int) (specStart, specEnd int, ok bool) {
	j := skipJSWSAndComments(src, start+6)
	if j >= len(src) {
		return 0, 0, false
	}
	if src[j] != '{' && src[j] != '*' {
		return 0, 0, false
	}
	return findFromSpecifier(src, j)
}

func findFromSpecifier(src string, start int) (specStart, specEnd int, ok bool) {
	i := start
	braceDepth := 0
	for i < len(src) {
		ch := src[i]
		if ch == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return 0, 0, false
			}
			i += 2 + end + 2
			continue
		}
		if ch == '{' {
			braceDepth++
			i++
			continue
		}
		if ch == '}' {
			if braceDepth == 0 {
				return 0, 0, false
			}
			braceDepth--
			i++
			continue
		}
		if ch == ';' || ch == '(' || ch == ')' || ch == '=' {
			return 0, 0, false
		}
		if braceDepth == 0 && hasPrefixIdentBoundary(src, i, "from") {
			k := skipJSWSAndComments(src, i+4)
			if k < len(src) && (src[k] == '"' || src[k] == '\'') {
				end := skipQuotedString(src, k)
				return k, end, end > k+1
			}
			return 0, 0, false
		}
		i++
	}
	return 0, 0, false
}

func hasPrefixIdentBoundary(src string, i int, word string) bool {
	if !strings.HasPrefix(src[i:], word) {
		return false
	}
	if i > 0 && (isJSIdentChar(src[i-1]) || src[i-1] == '.') {
		return false
	}
	end := i + len(word)
	if end < len(src) && isJSIdentChar(src[end]) {
		return false
	}
	return true
}

func skipJSWSAndComments(src string, i int) int {
	for i < len(src) {
		if isHTMLSpace(src[i]) {
			i++
			continue
		}
		if src[i] == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if src[i] == '/' && i+1 < len(src) && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				return len(src)
			}
			i += 2 + end + 2
			continue
		}
		break
	}
	return i
}

func skipQuotedString(src string, start int) int {
	quote := src[start]
	i := start + 1
	for i < len(src) {
		if src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return len(src)
}

func skipJSString(src string, start int) int {
	quote := src[start]
	if quote != '`' {
		return skipQuotedString(src, start)
	}
	i := start + 1
	for i < len(src) {
		if src[i] == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if src[i] == '`' {
			return i + 1
		}
		if src[i] == '$' && i+1 < len(src) && src[i+1] == '{' {
			i += 2
			depth := 1
			for i < len(src) && depth > 0 {
				ch := src[i]
				if ch == '"' || ch == '\'' || ch == '`' {
					i = skipJSString(src, i)
					continue
				}
				if ch == '{' {
					depth++
				} else if ch == '}' {
					depth--
				}
				i++
			}
			continue
		}
		i++
	}
	return len(src)
}

// --- Escaping and injection helpers ---

var (
	reScriptClose = regexp.MustCompile(`(?i)</script`)
	reStyleClose  = regexp.MustCompile(`(?i)</style`)
)

func escapeScriptEnd(js string) string {
	return reScriptClose.ReplaceAllStringFunc(js, func(match string) string {
		return `<\/` + match[2:]
	})
}

func escapeStyleEnd(css string) string {
	var out strings.Builder
	out.Grow(len(css))
	i := 0
	for i < len(css) {
		ch := css[i]
		if ch == '/' && i+1 < len(css) && css[i+1] == '*' {
			end := strings.Index(css[i+2:], "*/")
			if end < 0 {
				out.WriteString(reStyleClose.ReplaceAllStringFunc(css[i:], func(m string) string {
					return `<\/` + m[2:]
				}))
				return out.String()
			}
			seg := css[i : i+2+end+2]
			out.WriteString(reStyleClose.ReplaceAllStringFunc(seg, func(m string) string {
				return `<\/` + m[2:]
			}))
			i += 2 + end + 2
			continue
		}
		if ch == '"' || ch == '\'' {
			end := skipQuotedString(css, i)
			seg := css[i:end]
			out.WriteString(reStyleClose.ReplaceAllStringFunc(seg, func(m string) string {
				return `\3c/` + m[2:]
			}))
			i = end
			continue
		}
		if ch == '<' && hasPrefixFold(css[i:], "</style") {
			out.WriteString(`<\/` + css[i+2:i+7])
			i += 7
			continue
		}
		out.WriteByte(ch)
		i++
	}
	return out.String()
}

func injectGeneratorMeta(doc, metaTag string) string {
	if pos := findClosingTagStart(doc, "head"); pos >= 0 {
		return doc[:pos] + metaTag + doc[pos:]
	}
	if pos := findOpeningTagEnd(doc, "head"); pos >= 0 {
		return doc[:pos] + metaTag + doc[pos:]
	}
	if pos := findOpeningTagEnd(doc, "html"); pos >= 0 {
		return doc[:pos] + metaTag + doc[pos:]
	}
	// With implicit html/head elements the doctype must still precede the
	// first element. Keep a possible BOM, whitespace and leading comments.
	pos := 0
	if strings.HasPrefix(doc, "\uFEFF") {
		pos = len("\uFEFF")
	}
	for pos < len(doc) {
		if isHTMLSpace(doc[pos]) {
			pos++
		} else if strings.HasPrefix(doc[pos:], "<!--") {
			end := strings.Index(doc[pos+4:], "-->")
			if end < 0 {
				break
			}
			pos += 4 + end + 3
		} else {
			break
		}
	}
	if hasPrefixFold(doc[pos:], "<!doctype") {
		if end := strings.IndexByte(doc[pos:], '>'); end >= 0 {
			pos += end + 1
		}
	}
	return doc[:pos] + metaTag + doc[pos:]
}

func injectBeforeClosingTag(doc, tagName, snippet string) string {
	if pos := findClosingTagStart(doc, tagName); pos >= 0 {
		return doc[:pos] + snippet + doc[pos:]
	}
	return doc + snippet
}

func findClosingTagStart(doc, tagName string) int {
	needle := "</" + tagName
	i := 0
	last := -1
	for i < len(doc) {
		rel := strings.IndexByte(doc[i:], '<')
		if rel < 0 {
			break
		}
		pos := i + rel
		if strings.HasPrefix(doc[pos:], "<!--") {
			end := strings.Index(doc[pos+4:], "-->")
			if end < 0 {
				break
			}
			i = pos + 4 + end + 3
			continue
		}
		if isASCIIAlpha(nextByte(doc, pos+1)) {
			tag, nextIdx, ok := parseStartTag(doc, pos)
			if !ok {
				break
			}
			if tag.lowerName == "script" || tag.lowerName == "style" {
				_, after, found := readRawTextElement(doc, nextIdx, tag.lowerName)
				if !found {
					break
				}
				i = after
				continue
			}
			i = nextIdx
			continue
		}
		if len(doc)-pos >= len(needle)+1 && strings.EqualFold(doc[pos:pos+len(needle)], needle) {
			next := doc[pos+len(needle)]
			if next == '>' || next == '/' || isHTMLSpace(next) {
				last = pos
			}
		}
		i = pos + 1
	}
	return last
}

func findOpeningTagEnd(doc, tagName string) int {
	i := 0
	for i < len(doc) {
		rel := strings.IndexByte(doc[i:], '<')
		if rel < 0 {
			return -1
		}
		pos := i + rel
		if strings.HasPrefix(doc[pos:], "<!--") {
			end := strings.Index(doc[pos+4:], "-->")
			if end < 0 {
				return -1
			}
			i = pos + 4 + end + 3
			continue
		}
		if isASCIIAlpha(nextByte(doc, pos+1)) {
			tag, nextIdx, ok := parseStartTag(doc, pos)
			if !ok {
				return -1
			}
			if tag.lowerName == tagName {
				return nextIdx
			}
			if tag.lowerName == "script" || tag.lowerName == "style" {
				_, after, found := readRawTextElement(doc, nextIdx, tag.lowerName)
				if !found {
					return -1
				}
				i = after
				continue
			}
			i = nextIdx
			continue
		}
		i = pos + 1
	}
	return -1
}

func buildPortableDataSnippet(projectName, fingerprint string) string {
	shortFP := strings.TrimPrefix(fingerprint, "sha256:")
	if len(shortFP) > 12 {
		shortFP = shortFP[:12]
	}
	safeName := SafeFilename(projectName)
	cfgBytes, _ := json.Marshal(struct {
		Schema      string `json:"schema"`
		Fingerprint string `json:"fingerprint"`
		Namespace   string `json:"namespace"`
		FileStem    string `json:"fileStem"`
	}{
		Schema:      portableDataJSKey,
		Fingerprint: fingerprint,
		Namespace:   "pd_portable_" + shortFP,
		FileStem:    safeName,
	})
	cfgJSON := strings.ReplaceAll(string(cfgBytes), "</", `<\/`)

	return "\n<script data-pd-portable=\"v1\">\n(() => {\n" +
		"const CFG = " + cfgJSON + ";\n" +
		"const RECORDS_KEY = CFG.namespace + ':records';\n" +
		"const CONFLICTS_KEY = CFG.namespace + ':conflicts';\n" +
		"const mem = new Map();\n" +
		"function readRaw(k) { try { return window.localStorage.getItem(k); } catch { return mem.has(k) ? mem.get(k) : null; } }\n" +
		"function writeRaw(k, v) { try { window.localStorage.setItem(k, v); } catch { mem.set(k, v); } }\n" +
		"function removeRaw(k) { try { window.localStorage.removeItem(k); } catch { mem.delete(k); } }\n" +
		"function stableJSON(v) {\n" +
		"  if (v === null || typeof v !== 'object') return JSON.stringify(v);\n" +
		"  if (Array.isArray(v)) return '[' + v.map(stableJSON).join(',') + ']';\n" +
		"  const keys = Object.keys(v).sort();\n" +
		"  return '{' + keys.map(k => JSON.stringify(k) + ':' + stableJSON(v[k])).join(',') + '}';\n" +
		"}\n" +
		"function hashEntry(value, deleted) {\n" +
		"  const s = (deleted ? 'D:' : 'V:') + stableJSON(value);\n" +
		"  let h1 = 0x811c9dc5, h2 = 0x9e3779b1;\n" +
		"  for (let i = 0; i < s.length; i++) {\n" +
		"    const c = s.charCodeAt(i);\n" +
		"    h1 = Math.imul(h1 ^ c, 0x01000193) >>> 0;\n" +
		"    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b) >>> 0;\n" +
		"  }\n" +
		"  return h1.toString(16).padStart(8, '0') + h2.toString(16).padStart(8, '0');\n" +
		"}\n" +
		"function loadMap(key) {\n" +
		"  try { const parsed = JSON.parse(readRaw(key) || '{}'); return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {}; }\n" +
		"  catch { return {}; }\n" +
		"}\n" +
		"function loadConflicts() {\n" +
		"  try { const parsed = JSON.parse(readRaw(CONFLICTS_KEY) || '[]'); return Array.isArray(parsed) ? parsed : []; }\n" +
		"  catch { return []; }\n" +
		"}\n" +
		"function saveRecords(records) { writeRaw(RECORDS_KEY, JSON.stringify(records)); }\n" +
		"function saveConflicts(conflicts) { writeRaw(CONFLICTS_KEY, JSON.stringify(conflicts)); }\n" +
		"function cleanHistory(list) {\n" +
		"  if (!Array.isArray(list) || !list.length) return [];\n" +
		"  const seen = new Set();\n" +
		"  const out = [];\n" +
		"  for (const h of list) {\n" +
		"    if (typeof h === 'string' && h && !seen.has(h)) { seen.add(h); out.push(h); }\n" +
		"  }\n" +
		"  return out.length > 16 ? out.slice(out.length - 16) : out;\n" +
		"}\n" +
		"function nextHistory(prev) {\n" +
		"  if (!prev) return [];\n" +
		"  const list = cleanHistory(prev.history);\n" +
		"  if (prev.hash && !list.includes(prev.hash)) list.push(prev.hash);\n" +
		"  return list.length > 16 ? list.slice(list.length - 16) : list;\n" +
		"}\n" +
		"function isDescendant(child, ancestor) {\n" +
		"  if (!ancestor || !ancestor.hash) return false;\n" +
		"  if (child.baseHash && child.baseHash === ancestor.hash) return true;\n" +
		"  return Array.isArray(child.history) && child.history.includes(ancestor.hash);\n" +
		"}\n" +
		"function normalizeRecord(rec) {\n" +
		"  const deleted = Boolean(rec && rec.deleted);\n" +
		"  const value = deleted ? null : (rec ? rec.value : null);\n" +
		"  const rev = Number.isFinite(rec && rec.rev) ? rec.rev : 1;\n" +
		"  const updatedAt = typeof (rec && rec.updatedAt) === 'string' ? rec.updatedAt : new Date(0).toISOString();\n" +
		"  const baseHash = typeof (rec && rec.baseHash) === 'string' ? rec.baseHash : '';\n" +
		"  const history = cleanHistory(rec && rec.history);\n" +
		"  const out = { value, rev, updatedAt, deleted, baseHash, hash: hashEntry(value, deleted) };\n" +
		"  if (history.length) out.history = history;\n" +
		"  return out;\n" +
		"}\n" +
		"function syncLocalStorage() {\n" +
		"  const records = loadMap(RECORDS_KEY);\n" +
		"  try {\n" +
		"    const ls = window.localStorage;\n" +
		"    if (!ls || typeof ls.getItem !== 'function' || typeof ls.key !== 'function') return records;\n" +
		"    const len = ls.length;\n" +
		"    const keys = new Set();\n" +
		"    for (let i = 0; i < len; i++) {\n" +
		"      const k = ls.key(i);\n" +
		"      if (k && !k.startsWith('pd_portable_')) keys.add(k);\n" +
		"    }\n" +
		"    for (const fullKey of Object.keys(records)) {\n" +
		"      if (fullKey.startsWith('ls:')) keys.add(fullKey.slice(3));\n" +
		"    }\n" +
		"    const now = new Date().toISOString();\n" +
		"    let changed = false;\n" +
		"    for (const k of Array.from(keys).sort()) {\n" +
		"      const key = 'ls:' + k;\n" +
		"      const liveVal = ls.getItem(k);\n" +
		"      const hasStored = Object.prototype.hasOwnProperty.call(records, key);\n" +
		"      if (liveVal !== null) {\n" +
		"        if (!hasStored) {\n" +
		"          records[key] = normalizeRecord({ value: liveVal, rev: 1, updatedAt: now, deleted: false, baseHash: '' });\n" +
		"          changed = true;\n" +
		"        } else {\n" +
		"          const s = normalizeRecord(records[key]);\n" +
		"          const liveHash = hashEntry(liveVal, false);\n" +
		"          if (s.deleted || liveHash !== s.hash) {\n" +
		"            records[key] = normalizeRecord({ value: liveVal, rev: s.rev + 1, updatedAt: now, deleted: false, baseHash: s.hash, history: nextHistory(s) });\n" +
		"            changed = true;\n" +
		"          }\n" +
		"        }\n" +
		"      } else if (hasStored) {\n" +
		"        const s = normalizeRecord(records[key]);\n" +
		"        if (!s.deleted) {\n" +
		"          records[key] = normalizeRecord({ value: null, rev: s.rev + 1, updatedAt: now, deleted: true, baseHash: s.hash, history: nextHistory(s) });\n" +
		"          changed = true;\n" +
		"        }\n" +
		"      }\n" +
		"    }\n" +
		"    if (changed) saveRecords(records);\n" +
		"  } catch {}\n" +
		"  return records;\n" +
		"}\n" +
		"function mergeBackups(localRecords, incomingRecords) {\n" +
		"  const local = localRecords && typeof localRecords === 'object' ? localRecords : {};\n" +
		"  const incoming = incomingRecords && typeof incomingRecords === 'object' ? incomingRecords : {};\n" +
		"  const keys = Array.from(new Set([...Object.keys(local), ...Object.keys(incoming)])).sort();\n" +
		"  const records = {};\n" +
		"  const conflicts = [];\n" +
		"  let added = 0, updated = 0, unchanged = 0;\n" +
		"  for (const key of keys) {\n" +
		"    const hasL = Object.prototype.hasOwnProperty.call(local, key);\n" +
		"    const hasI = Object.prototype.hasOwnProperty.call(incoming, key);\n" +
		"    if (hasL && !hasI) { records[key] = normalizeRecord(local[key]); unchanged++; continue; }\n" +
		"    if (!hasL && hasI) { records[key] = normalizeRecord(incoming[key]); added++; continue; }\n" +
		"    const l = normalizeRecord(local[key]);\n" +
		"    const inc = normalizeRecord(incoming[key]);\n" +
		"    if (l.hash === inc.hash) {\n" +
		"      records[key] = (inc.rev > l.rev || (inc.rev === l.rev && inc.updatedAt > l.updatedAt)) ? inc : l;\n" +
		"      unchanged++;\n" +
		"      continue;\n" +
		"    }\n" +
		"    const incDescends = isDescendant(inc, l);\n" +
		"    const localDescends = isDescendant(l, inc);\n" +
		"    if (incDescends && !localDescends && inc.updatedAt >= l.updatedAt) {\n" +
		"      records[key] = inc;\n" +
		"      updated++;\n" +
		"      continue;\n" +
		"    }\n" +
		"    if (localDescends && !incDescends && l.updatedAt >= inc.updatedAt) {\n" +
		"      records[key] = l;\n" +
		"      unchanged++;\n" +
		"      continue;\n" +
		"    }\n" +
		"    if (incDescends && localDescends) {\n" +
		"      if (inc.updatedAt > l.updatedAt) { records[key] = inc; updated++; continue; }\n" +
		"      if (l.updatedAt > inc.updatedAt) { records[key] = l; unchanged++; continue; }\n" +
		"    }\n" +
		"    records[key] = l;\n" +
		"    conflicts.push({ key, local: l, incoming: inc });\n" +
		"  }\n" +
		"  return { records, conflicts, added, updated, unchanged };\n" +
		"}\n" +
		"function currentRecords() {\n" +
		"  return syncLocalStorage();\n" +
		"}\n" +
		"function applyRecordToLocalStorage(key, rec) {\n" +
		"  if (!key.startsWith('ls:')) return;\n" +
		"  const realKey = key.slice(3);\n" +
		"  if (rec.deleted) removeRaw(realKey);\n" +
		"  else writeRaw(realKey, typeof rec.value === 'string' ? rec.value : JSON.stringify(rec.value));\n" +
		"}\n" +
		"function notifyDataApplied() {\n" +
		"  try {\n" +
		"    if (typeof window.dispatchEvent === 'function' && typeof CustomEvent === 'function') {\n" +
		"      window.dispatchEvent(new CustomEvent('pd-portable-data-applied'));\n" +
		"    }\n" +
		"  } catch {}\n" +
		"}\n" +
		"const api = {\n" +
		"  schema: CFG.schema,\n" +
		"  fingerprint: CFG.fingerprint,\n" +
		"  namespace: CFG.namespace,\n" +
		"  getRecord(key) {\n" +
		"    const records = syncLocalStorage();\n" +
		"    return Object.prototype.hasOwnProperty.call(records, key) ? records[key] : null;\n" +
		"  },\n" +
		"  setRecord(key, value) {\n" +
		"    const records = syncLocalStorage();\n" +
		"    const prev = records[key] ? normalizeRecord(records[key]) : null;\n" +
		"    const next = normalizeRecord({ value, rev: prev ? prev.rev + 1 : 1, updatedAt: new Date().toISOString(), deleted: false, baseHash: prev ? prev.hash : '', history: nextHistory(prev) });\n" +
		"    records[key] = next;\n" +
		"    saveRecords(records);\n" +
		"    return next;\n" +
		"  },\n" +
		"  deleteRecord(key) {\n" +
		"    const records = syncLocalStorage();\n" +
		"    const prev = records[key] ? normalizeRecord(records[key]) : null;\n" +
		"    const next = normalizeRecord({ value: null, rev: prev ? prev.rev + 1 : 1, updatedAt: new Date().toISOString(), deleted: true, baseHash: prev ? prev.hash : '', history: nextHistory(prev) });\n" +
		"    records[key] = next;\n" +
		"    saveRecords(records);\n" +
		"    return next;\n" +
		"  },\n" +
		"  exportBackup() {\n" +
		"    const records = syncLocalStorage();\n" +
		"    return { schema: CFG.schema, version: 1, fingerprint: CFG.fingerprint, exportedAt: new Date().toISOString(), records };\n" +
		"  },\n" +
		"  mergeBackups,\n" +
		"  importBackup(jsonText) {\n" +
		"    let data;\n" +
		"    try { data = typeof jsonText === 'string' ? JSON.parse(jsonText) : jsonText; }\n" +
		"    catch { return { ok: false, error: 'Backup file is not valid JSON.' }; }\n" +
		"    if (!data || data.schema !== CFG.schema || data.version !== 1 || !data.records || typeof data.records !== 'object' || Array.isArray(data.records)) {\n" +
		"      return { ok: false, error: 'Unsupported backup schema or version.' };\n" +
		"    }\n" +
		"    if (data.fingerprint !== CFG.fingerprint) {\n" +
		"      return { ok: false, error: 'Backup belongs to a different build fingerprint.' };\n" +
		"    }\n" +
		"    const local = syncLocalStorage();\n" +
		"    const result = mergeBackups(local, data.records);\n" +
		"    const stored = Object.assign({}, local);\n" +
		"    for (const [k, rec] of Object.entries(result.records)) {\n" +
		"      stored[k] = rec;\n" +
		"      applyRecordToLocalStorage(k, rec);\n" +
		"    }\n" +
		"    saveRecords(stored);\n" +
		"    saveConflicts(result.conflicts);\n" +
		"    notifyDataApplied();\n" +
		"    return { ok: true, added: result.added, updated: result.updated, unchanged: result.unchanged, merged: Object.keys(result.records).length, conflicts: result.conflicts };\n" +
		"  },\n" +
		"  refreshConflicts() {\n" +
		"    const current = syncLocalStorage();\n" +
		"    const conflicts = loadConflicts();\n" +
		"    let updated = false;\n" +
		"    for (const item of conflicts) {\n" +
		"      const live = Object.prototype.hasOwnProperty.call(current, item.key)\n" +
		"        ? normalizeRecord(current[item.key])\n" +
		"        : normalizeRecord({ value: null, rev: 1, updatedAt: new Date().toISOString(), deleted: true, baseHash: '', history: [] });\n" +
		"      const recorded = normalizeRecord(item.local);\n" +
		"      if (live.hash !== recorded.hash || Boolean(live.deleted) !== Boolean(recorded.deleted)) {\n" +
		"        item.local = live;\n" +
		"        item.staleNotice = 'Local data changed since import — preview updated.';\n" +
		"        updated = true;\n" +
		"      }\n" +
		"    }\n" +
		"    if (updated) saveConflicts(conflicts);\n" +
		"    return conflicts;\n" +
		"  },\n" +
		"  resolveConflict(key, choice, preview) {\n" +
		"    if (choice !== 'local' && choice !== 'incoming') return false;\n" +
		"    const current = syncLocalStorage();\n" +
		"    const conflicts = loadConflicts();\n" +
		"    const idx = conflicts.findIndex(c => c.key === key);\n" +
		"    if (idx < 0) return false;\n" +
		"    const item = conflicts[idx];\n" +
		"    // A second tab can replace the incoming backup without changing the local value.\n" +
		"    if (preview && (preview.key !== key || JSON.stringify(preview.local) !== JSON.stringify(item.local) ||\n" +
		"        JSON.stringify(preview.incoming) !== JSON.stringify(item.incoming))) return false;\n" +
		"    const recorded = normalizeRecord(item.local);\n" +
		"    const live = Object.prototype.hasOwnProperty.call(current, key)\n" +
		"      ? normalizeRecord(current[key])\n" +
		"      : normalizeRecord({ value: null, rev: 1, updatedAt: new Date().toISOString(), deleted: true, baseHash: '', history: [] });\n" +
		"    if (live.hash !== recorded.hash || Boolean(live.deleted) !== Boolean(recorded.deleted)) {\n" +
		"      item.local = live;\n" +
		"      item.staleNotice = 'Local data changed before resolution — review refreshed preview and choose again.';\n" +
		"      saveConflicts(conflicts);\n" +
		"      return false;\n" +
		"    }\n" +
		"    const records = Object.assign({}, current);\n" +
		"    if (choice === 'incoming') {\n" +
		"      const inc = normalizeRecord(item.incoming);\n" +
		"      const mergedHist = cleanHistory([...(inc.history || []), live.hash]);\n" +
		"      const winner = normalizeRecord({ value: inc.value, rev: Math.max(live.rev, inc.rev) + 1, updatedAt: new Date().toISOString(), deleted: inc.deleted, baseHash: live.hash, history: mergedHist });\n" +
		"      records[key] = winner;\n" +
		"      saveRecords(records);\n" +
		"      applyRecordToLocalStorage(key, winner);\n" +
		"    } else {\n" +
		"      const inc = normalizeRecord(item.incoming);\n" +
		"      const mergedHist = cleanHistory([...(live.history || []), inc.hash]);\n" +
		"      const preserved = Object.assign({}, live, { history: mergedHist });\n" +
		"      records[key] = preserved;\n" +
		"      saveRecords(records);\n" +
		"    }\n" +
		"    conflicts.splice(idx, 1);\n" +
		"    saveConflicts(conflicts);\n" +
		"    notifyDataApplied();\n" +
		"    return true;\n" +
		"  },\n" +
		"  resetData() {\n" +
		"    removeRaw(RECORDS_KEY);\n" +
		"    removeRaw(CONFLICTS_KEY);\n" +
		"  },\n" +
		"  getConflicts: loadConflicts\n" +
		"};\n" +
		"window.PocketDeployData = api;\n" +
		"function mountUI() {\n" +
		"  if (document.getElementById('pd-portable-root')) return;\n" +
		"  const host = document.createElement('div');\n" +
		"  host.id = 'pd-portable-root';\n" +
		"  const shadow = host.attachShadow({ mode: 'open' });\n" +
		"  shadow.innerHTML = `\n" +
		"    <style>\n" +
		"      :host { all: initial; font-family: system-ui, -apple-system, 'Segoe UI', sans-serif; }\n" +
		"      .wrap { position: fixed; right: 12px; bottom: 12px; z-index: 2147483000; display: flex; flex-direction: column; align-items: flex-end; gap: 8px; }\n" +
		"      .pill { display: inline-flex; align-items: center; gap: 6px; padding: 7px 12px; border-radius: 999px; border: 1px solid #cbd5e1; background: #ffffff; color: #0f172a; font-size: 12px; font-weight: 600; cursor: pointer; box-shadow: 0 2px 10px rgba(15,23,42,.12); }\n" +
		"      .pill:hover { background: #f8fafc; }\n" +
		"      .pill:focus-visible, button:focus-visible, input:focus-visible { outline: 2px solid #2563eb; outline-offset: 2px; }\n" +
		"      .panel { width: min(320px, calc(100vw - 24px)); background: #ffffff; color: #0f172a; border: 1px solid #cbd5e1; border-radius: 12px; padding: 12px; box-shadow: 0 8px 28px rgba(15,23,42,.18); font-size: 13px; line-height: 1.4; }\n" +
		"      .panel[hidden], .pill[hidden] { display: none; }\n" +
		"      .head { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; }\n" +
		"      .title { font-weight: 700; font-size: 13px; }\n" +
		"      .icon { border: 0; background: transparent; color: #475569; cursor: pointer; font-size: 16px; line-height: 1; padding: 2px 6px; border-radius: 6px; }\n" +
		"      .icon:hover { background: #f1f5f9; }\n" +
		"      .actions { display: flex; flex-wrap: wrap; gap: 6px; margin-bottom: 8px; }\n" +
		"      .btn { border: 1px solid #cbd5e1; background: #f8fafc; color: #0f172a; border-radius: 8px; padding: 6px 10px; font-size: 12px; font-weight: 600; cursor: pointer; }\n" +
		"      .btn.primary { background: #1d4ed8; border-color: #1d4ed8; color: #ffffff; }\n" +
		"      .btn.danger { color: #b91c1c; border-color: #fecaca; background: #fef2f2; }\n" +
		"      .status { font-size: 12px; color: #334155; min-height: 16px; }\n" +
		"      .conflicts { margin-top: 8px; border-top: 1px solid #e2e8f0; padding-top: 8px; display: grid; gap: 6px; max-height: 240px; overflow: auto; }\n" +
		"      .conflict { background: #fffbeb; border: 1px solid #fde68a; border-radius: 8px; padding: 6px 8px; font-size: 12px; display: grid; gap: 4px; }\n" +
		"      .conflict-preview { font-size: 11px; color: #334155; background: rgba(255,255,255,0.75); border: 1px solid #f1f5f9; border-radius: 6px; padding: 4px 6px; overflow-wrap: anywhere; }\n" +
		"      .conflict-note { font-size: 11px; color: #9a3412; font-weight: 600; }\n" +
		"      .conflict-actions { display: flex; gap: 6px; margin-top: 2px; }\n" +
		"    </style>\n" +
		"    <div class=\"wrap\">\n" +
		"      <section class=\"panel\" id=\"pd-panel\" role=\"dialog\" aria-modal=\"false\" aria-label=\"Data backup\" hidden>\n" +
		"        <div class=\"head\">\n" +
		"          <span class=\"title\">Data backup</span>\n" +
		"          <button type=\"button\" class=\"icon\" id=\"pd-close\" aria-label=\"Close data backup\">&times;</button>\n" +
		"        </div>\n" +
		"        <div class=\"actions\">\n" +
		"          <button type=\"button\" class=\"btn primary\" id=\"pd-export\">Export JSON</button>\n" +
		"          <label class=\"btn\" style=\"display:inline-flex;align-items:center;\">Import JSON<input type=\"file\" id=\"pd-import\" accept=\"application/json,.json\" hidden></label>\n" +
		"          <button type=\"button\" class=\"btn danger\" id=\"pd-reset\">Reset</button>\n" +
		"        </div>\n" +
		"        <div class=\"status\" id=\"pd-status\" aria-live=\"polite\"></div>\n" +
		"        <div class=\"conflicts\" id=\"pd-conflicts\" hidden></div>\n" +
		"      </section>\n" +
		"      <div style=\"display:flex;align-items:center;gap:4px;\">\n" +
		"        <button type=\"button\" class=\"pill\" id=\"pd-toggle\" aria-expanded=\"false\" aria-controls=\"pd-panel\">Data backup</button>\n" +
		"        <button type=\"button\" class=\"pill\" id=\"pd-dismiss\" aria-label=\"Hide data backup button\" style=\"padding:7px 9px;\">&times;</button>\n" +
		"      </div>\n" +
		"    </div>\n" +
		"  `;\n" +
		"  const panel = shadow.getElementById('pd-panel');\n" +
		"  const toggle = shadow.getElementById('pd-toggle');\n" +
		"  const dismiss = shadow.getElementById('pd-dismiss');\n" +
		"  const closeBtn = shadow.getElementById('pd-close');\n" +
		"  const exportBtn = shadow.getElementById('pd-export');\n" +
		"  const importInput = shadow.getElementById('pd-import');\n" +
		"  const resetBtn = shadow.getElementById('pd-reset');\n" +
		"  const status = shadow.getElementById('pd-status');\n" +
		"  const conflictsEl = shadow.getElementById('pd-conflicts');\n" +
		"  let resetArmed = false;\n" +
		"  function setOpen(open) {\n" +
		"    panel.hidden = !open;\n" +
		"    toggle.setAttribute('aria-expanded', String(open));\n" +
		"    if (open) renderConflicts();\n" +
		"    else { resetArmed = false; resetBtn.textContent = 'Reset'; }\n" +
		"  }\n" +
		"  function formatConflictValue(rec) {\n" +
		"    if (!rec || rec.deleted) return '(deleted / empty)';\n" +
		"    let val = rec.value;\n" +
		"    if (typeof val === 'string') {\n" +
		"      const trimmed = val.trim();\n" +
		"      if (trimmed.startsWith('[') || trimmed.startsWith('{')) {\n" +
		"        try { val = JSON.parse(trimmed); } catch {}\n" +
		"      }\n" +
		"    }\n" +
		"    if (Array.isArray(val)) {\n" +
		"      if (!val.length) return '(0 items)';\n" +
		"      const items = val.map(x => {\n" +
		"        if (typeof x === 'string') return x;\n" +
		"        if (x && typeof x === 'object') {\n" +
		"          const label = x.text || x.title || x.name || JSON.stringify(x);\n" +
		"          return x.done === true ? '[x] ' + label : String(label);\n" +
		"        }\n" +
		"        return String(x);\n" +
		"      });\n" +
		"      const joined = items.join(', ');\n" +
		"      return val.length + (val.length === 1 ? ' item: ' : ' items: ') + (joined.length > 180 ? joined.slice(0, 177) + '...' : joined);\n" +
		"    }\n" +
		"    const s = typeof val === 'string' ? val : JSON.stringify(val);\n" +
		"    return s.length > 180 ? s.slice(0, 177) + '...' : s;\n" +
		"  }\n" +
		"  function renderConflicts() {\n" +
		"    const list = api.refreshConflicts();\n" +
		"    conflictsEl.replaceChildren();\n" +
		"    if (!list.length) { conflictsEl.hidden = true; return; }\n" +
		"    conflictsEl.hidden = false;\n" +
		"    for (const c of list) {\n" +
		"      const row = document.createElement('div');\n" +
		"      row.className = 'conflict';\n" +
		"      const label = document.createElement('div');\n" +
		"      label.textContent = 'Conflict on ' + c.key;\n" +
		"      row.append(label);\n" +
		"      if (c.staleNotice) {\n" +
		"        const noteEl = document.createElement('div');\n" +
		"        noteEl.className = 'conflict-note';\n" +
		"        noteEl.textContent = c.staleNotice;\n" +
		"        row.append(noteEl);\n" +
		"      }\n" +
		"      const localPreview = document.createElement('div');\n" +
		"      localPreview.className = 'conflict-preview';\n" +
		"      localPreview.textContent = 'Local: ' + formatConflictValue(c.local);\n" +
		"      const incomingPreview = document.createElement('div');\n" +
		"      incomingPreview.className = 'conflict-preview';\n" +
		"      incomingPreview.textContent = 'Incoming: ' + formatConflictValue(c.incoming);\n" +
		"      const btns = document.createElement('div');\n" +
		"      btns.className = 'conflict-actions';\n" +
		"      const keepL = document.createElement('button');\n" +
		"      keepL.type = 'button'; keepL.className = 'btn'; keepL.textContent = 'Keep local';\n" +
		"      keepL.addEventListener('click', () => {\n" +
		"        const ok = api.resolveConflict(c.key, 'local', c);\n" +
		"        status.textContent = ok ? ('Kept local value for ' + c.key + '.') : 'This conflict changed. Nothing applied. Review the updated list.';\n" +
		"        renderConflicts();\n" +
		"      });\n" +
		"      const useI = document.createElement('button');\n" +
		"      useI.type = 'button'; useI.className = 'btn primary'; useI.textContent = 'Use incoming';\n" +
		"      useI.addEventListener('click', () => {\n" +
		"        const ok = api.resolveConflict(c.key, 'incoming', c);\n" +
		"        status.textContent = ok ? ('Applied incoming value for ' + c.key + '.') : 'This conflict changed. Nothing applied. Review the updated list.';\n" +
		"        renderConflicts();\n" +
		"      });\n" +
		"      btns.append(keepL, useI);\n" +
		"      row.append(localPreview, incomingPreview, btns);\n" +
		"      conflictsEl.append(row);\n" +
		"    }\n" +
		"  }\n" +
		"  toggle.addEventListener('click', () => setOpen(panel.hidden));\n" +
		"  closeBtn.addEventListener('click', () => { setOpen(false); toggle.focus(); });\n" +
		"  dismiss.addEventListener('click', () => host.remove());\n" +
		"  panel.addEventListener('keydown', e => { if (e.key === 'Escape') { setOpen(false); toggle.focus(); } });\n" +
		"  exportBtn.addEventListener('click', () => {\n" +
		"    const blob = new Blob([JSON.stringify(api.exportBackup(), null, 2)], { type: 'application/json' });\n" +
		"    const url = URL.createObjectURL(blob);\n" +
		"    const a = document.createElement('a');\n" +
		"    a.href = url;\n" +
		"    a.download = CFG.fileStem + '-backup.json';\n" +
		"    a.click();\n" +
		"    setTimeout(() => URL.revokeObjectURL(url), 1000);\n" +
		"    status.textContent = 'Backup exported.';\n" +
		"  });\n" +
		"  importInput.addEventListener('change', async () => {\n" +
		"    const file = importInput.files && importInput.files[0];\n" +
		"    if (!file) return;\n" +
		"    const res = api.importBackup(await file.text());\n" +
		"    importInput.value = '';\n" +
		"    if (!res.ok) { status.textContent = res.error; return; }\n" +
		"    status.textContent = 'Merged ' + res.merged + ' record(s) (' + res.added + ' added, ' + res.updated + ' updated, ' + res.unchanged + ' unchanged, ' + res.conflicts.length + ' conflict(s)).';\n" +
		"    renderConflicts();\n" +
		"  });\n" +
		"  resetBtn.addEventListener('click', () => {\n" +
		"    if (!resetArmed) { resetArmed = true; resetBtn.textContent = 'Confirm reset'; status.textContent = 'Click again to clear portable backup data.'; return; }\n" +
		"    api.resetData(); resetArmed = false; resetBtn.textContent = 'Reset'; renderConflicts(); status.textContent = 'Portable backup data cleared.';\n" +
		"  });\n" +
		"  document.body.appendChild(host);\n" +
		"}\n" +
		"if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', mountUI, { once: true });\n" +
		"else mountUI();\n" +
		"})();\n</script>\n"
}

// --- small character/string utilities ---

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isCSSIdentChar(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func isJSIdentChar(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func nextByte(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

func containsToken(tokens []string, want string) bool {
	for _, tok := range tokens {
		if tok == want {
			return true
		}
	}
	return false
}

func assetKindForMIME(mime string) string {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return "image"
	case strings.HasPrefix(mime, "font/") || mime == "application/vnd.ms-fontobject":
		return "font"
	case strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/"):
		return "media"
	case mime == "text/css; charset=utf-8":
		return "stylesheet"
	case mime == "text/javascript; charset=utf-8":
		return "script"
	case mime == "application/manifest+json":
		return "manifest"
	default:
		return "asset"
	}
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
