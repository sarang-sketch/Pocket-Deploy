package bundle

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// Every accepted name ends up in a downloadable ZIP. Enforce the same
// portable paths on Windows, Linux, and macOS, regardless of the host OS.
var deviceName = regexp.MustCompile("(?i)^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])$")

func checkPath(name string) error {
	if name == "." || !fs.ValidPath(name) || len(name) > 1024 || strings.Count(name, "/") >= 32 ||
		strings.ContainsAny(name, "\\:<>|?*\"") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("invalid file path; use ordinary relative names inside your project")
	}
	for _, part := range strings.Split(name, "/") {
		stem, _, _ := strings.Cut(part, ".")
		if strings.HasPrefix(part, ".") || len(part) > 255 || strings.HasSuffix(part, " ") ||
			strings.HasSuffix(part, ".") || deviceName.MatchString(strings.TrimSpace(stem)) {
			return fmt.Errorf("remove the hidden or non-portable path %q before sharing", name)
		}
		switch strings.ToLower(part) {
		case "node_modules", "bower_components", "venv", "__pycache__":
			return fmt.Errorf("remove %q and share only your built site, such as dist/", name)
		}
	}
	return nil
}

// Finder can insert hidden metadata alongside every file in an archive.
func ignoreMetadata(name string) bool {
	return path.Base(name) == ".DS_Store" || strings.HasPrefix(name, "__MACOSX/") ||
		strings.EqualFold(path.Base(name), "Thumbs.db")
}

var privateName = regexp.MustCompile("(?i)(^|[._-])(credentials?|secrets?|passwords?|private[-_]?key|service[-_]?account|firebase-adminsdk|tokens?)([._-]|$)")
var errTooManyFiles = fmt.Errorf("share at most %d files; export only the built site", MaxFiles)

func (p *Project) checkFile(name string) error {
	if err := checkPath(name); err != nil {
		return err
	}
	if _, duplicate := p.Files[name]; duplicate {
		return fmt.Errorf("duplicate file %q in project", name)
	}
	if len(p.Files) >= MaxFiles {
		return errTooManyFiles
	}
	base := strings.ToLower(path.Base(name))
	switch base {
	case "pocketdeploy.json":
		return fmt.Errorf("found %q; use `pocketdeploy run` from the CLI to launch manifest-backed projects, or open only the built frontend folder", name)
	case "package.json", "package-lock.json", "composer.json", "tsconfig.json", "server.js",
		"server.mjs", "server.cjs", "deno.json", "vercel.json", "firebase.json":
		return fmt.Errorf("found %q; build your site first, then share the output folder", name)
	}
	ext := path.Ext(base)
	switch ext {
	case ".ts", ".tsx", ".jsx", ".vue", ".svelte", ".scss", ".sass", ".less":
		return fmt.Errorf("found source file %q; run your build and open the output folder, such as dist/", name)
	case ".map":
		return fmt.Errorf("remove source map %q from the preview; it may include your original source code", name)
	}
	if (ext == ".json" || ext == ".txt" || ext == ".csv" || ext == ".js" || ext == ".mjs") && privateName.MatchString(base) {
		return fmt.Errorf("remove the potentially private file %q before sharing", name)
	}
	if _, ok := mediaTypes[ext]; !ok {
		return fmt.Errorf("%q is not a supported web asset; export only the static site", name)
	}
	return nil
}
