package bundle

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Look for literal resource requests, not all URLs: an ordinary link or an
// SVG namespace does not need a connection to render. This is a best-effort
// preflight, not a parser or a guarantee that a project works offline.
var (
	htmlAsset = regexp.MustCompile(`(?i)<(?:script|img|source|video|audio|iframe|embed|link)\b[^>]*?\s(?:src|poster|href)\s*=\s*(?:"([^"]+)"|'([^']+)'|([^"'\s<>]+))`)
	metadata  = regexp.MustCompile(`(?i)^<link\s[^>]*?\brel\s*=\s*["']?(?:canonical|alternate|author|license)\b`)
	request   = regexp.MustCompile(`(?i)(?:\b(?:fetch|WebSocket|EventSource|import|url)\s*\(\s*|@import\s+|\b(?:from|import)\s+)["']?((?:(?:https?|wss?):)?//[^"')\s<>]+|/api(?:/[^"')\s<>]*)?\b)`)
)

func review(files map[string][]byte) []string {
	var local, external, api, source bool
	var missing string
	inspect := func(file, raw string, html bool) {
		u, err := url.Parse(raw)
		if err != nil {
			return
		}
		if u.Host != "" {
			switch strings.ToLower(u.Hostname()) {
			case "localhost", "127.0.0.1", "::1", "0.0.0.0":
				local = true
			default:
				external = true
			}
			return
		}
		if u.Scheme != "" || u.Path == "" {
			return
		}
		name := strings.TrimPrefix(u.Path, "/")
		if !strings.HasPrefix(u.Path, "/") {
			name = path.Join(path.Dir(file), name)
		}
		if _, found := files[name]; found {
			return
		}
		if u.Path == "/api" || strings.HasPrefix(u.Path, "/api/") {
			api = true
			return
		}
		if !html {
			return
		}
		ext := strings.ToLower(path.Ext(name))
		switch ext {
		case ".tsx", ".jsx", ".ts", ".vue", ".svelte":
			source = true
		default:
			if missing == "" && mediaTypes[ext] != "" {
				missing = name
			}
		}
	}

	// Inspect the entry point first and bound work on large, generated bundles.
	names := []string{"index.html"}
	for name := range files {
		if name != "index.html" {
			names = append(names, name)
		}
	}
	sort.Strings(names[1:])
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
		data := files[name][:min(len(files[name]), remaining)]
		remaining -= len(data)
		if ext == ".html" || ext == ".htm" {
			for _, m := range htmlAsset.FindAllSubmatchIndex(data, 1024) {
				start := m[0]
				if end := strings.IndexByte(string(data[m[1]:min(m[1]+512, len(data))]), '>'); end >= 0 &&
					metadata.Match(data[start:m[1]+end]) {
					continue
				}
				for i := 2; i < len(m); i += 2 {
					if m[i] >= 0 && m[i+1]-m[i] <= 2048 {
						inspect(name, string(data[m[i]:m[i+1]]), true)
					}
				}
			}
		}
		for _, match := range request.FindAllSubmatch(data, 1024) {
			inspect(name, string(match[1]), false)
		}
	}

	warnings := []string{}
	if source {
		warnings = append(warnings, "This page references unbuilt source files. Build the site first, then open the output folder or ZIP.")
	}
	if missing != "" {
		warnings = append(warnings, fmt.Sprintf("Could not find %q. Open a folder or ZIP containing both the page and its assets.", missing))
	}
	if local {
		warnings = append(warnings, "A request points to localhost. On a phone that means the phone itself. Use an address the phone can reach.")
	}
	if api {
		warnings = append(warnings, "This site appears to call /api. PocketDeploy serves static files only. Connect the site to a running backend.")
	}
	if external {
		warnings = append(warnings, "This project requests resources from another host. Some features may need internet access.")
	}
	return warnings
}
