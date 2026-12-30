// Package bundle imports a static website as an in-memory snapshot. It never
// extracts an archive to disk or runs the project's build scripts.
package bundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	MaxUploadBytes  = 64 << 20
	MaxProjectBytes = 64 << 20
	MaxFiles        = 2000
)

// Project is ready to serve or export. Treat Files as read-only after import.
// Set SPA before serving to use index.html for client-side routes.
type Project struct {
	Name     string
	Files    map[string][]byte
	Size     int64
	Warnings []string
	SPA      bool
}

// Load accepts a self-contained HTML file or a ZIP of a built website.
func Load(name string, data []byte) (*Project, error) {
	if len(data) > MaxUploadBytes {
		return nil, errors.New("upload must be 64 MiB or smaller")
	}
	if err := checkPath(name); err != nil {
		return nil, err
	}
	p := &Project{Name: strings.TrimSuffix(path.Base(name), path.Ext(name)), Files: make(map[string][]byte)}
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		p.Files["index.html"] = bytes.Clone(data)
		p.Size = int64(len(data))
	case ".zip":
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, errors.New("cannot read that ZIP; export your built site as a regular, unencrypted ZIP")
		}
		if err := p.readZip(z); err != nil {
			return nil, err
		}
		p.stripWrapper()
	default:
		return nil, errors.New("choose an HTML file or a ZIP containing index.html")
	}
	return p.finish()
}

// FromPath snapshots a directory or file. A folder, unlike a ZIP, must point
// directly at the publishable root, e.g. dist/ rather than the source tree.
func FromPath(src string) (*Project, error) {
	abs, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() {
		f, err := os.Open(abs)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, MaxUploadBytes+1))
		if err != nil {
			return nil, err
		}
		return Load(info.Name(), data)
	}
	if !info.IsDir() {
		return nil, errors.New("choose a regular file or folder, not a link or device")
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return FromFS(info.Name(), root.FS())
}

// FromFS snapshots a site rooted at index.html, including embedded examples.
// For a directory on disk use FromPath so reads stay inside an os.Root.
func FromFS(name string, root fs.FS) (*Project, error) {
	p := &Project{Name: name, Files: make(map[string][]byte)}
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}
		if d.IsDir() {
			if name == "__MACOSX" {
				return fs.SkipDir
			}
			return checkPath(name)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("remove the link or special file %q before sharing", name)
		}
		if ignoreMetadata(name) {
			return nil
		}
		if err := p.checkFile(name); err != nil {
			return err
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return p.read(name, f)
	})
	if err != nil {
		return nil, err
	}
	return p.finish()
}

// FromFolder reads a browser-selected folder one file at a time. next returns
// a path including the selected folder's name (dist/assets/app.js), its
// contents, or io.EOF at the end. Only the selected folder is stripped.
func FromFolder(next func() (string, io.Reader, error)) (*Project, error) {
	p := &Project{Files: make(map[string][]byte)}
	for count := 0; ; count++ {
		full, r, err := next()
		if err == io.EOF {
			return p.finish()
		}
		if err != nil {
			return nil, err
		}
		if count >= MaxFiles {
			return nil, errTooManyFiles
		}
		root, name, ok := strings.Cut(full, "/")
		if !ok || name == "" || (p.Name != "" && root != p.Name) {
			return nil, errors.New("choose one folder containing index.html and its assets")
		}
		if p.Name == "" {
			if err := checkPath(root); err != nil {
				return nil, err
			}
			p.Name = root
		}
		if ignoreMetadata(name) {
			continue
		}
		if err := p.checkFile(name); err != nil {
			return nil, err
		}
		if err := p.read(name, r); err != nil {
			return nil, err
		}
	}
}

func (p *Project) readZip(z *zip.Reader) error {
	// Allow directory records in addition to actual files, but cap empty entries too.
	if len(z.File) > MaxFiles*2 {
		return errors.New("too many ZIP entries; export just the built site")
	}
	for _, f := range z.File {
		if f.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("remove the symbolic link %q before sharing", f.Name)
		}
		if f.Mode().IsDir() {
			if err := checkPath(strings.TrimSuffix(f.Name, "/")); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return fmt.Errorf("remove the special file %q before sharing", f.Name)
		}
		if ignoreMetadata(f.Name) {
			continue
		}
		if err := p.checkFile(f.Name); err != nil {
			return err
		}
		if f.UncompressedSize64 > uint64(MaxProjectBytes-p.Size) {
			return errTooLarge
		}
		r, err := f.Open()
		if err != nil {
			return fmt.Errorf("cannot open %q in the ZIP: %w", f.Name, err)
		}
		err = p.read(f.Name, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

var errTooLarge = errors.New("the expanded site exceeds 64 MiB; remove large assets and try again")

func (p *Project) read(name string, r io.Reader) error {
	// Do not trust a ZIP entry's advertised size or a file's size before opening.
	remaining := MaxProjectBytes - p.Size
	data, err := io.ReadAll(io.LimitReader(r, remaining+1))
	if err != nil {
		return fmt.Errorf("cannot read %q: %w", name, err)
	}
	if int64(len(data)) > remaining {
		return errTooLarge
	}
	p.Files[name] = data
	p.Size += int64(len(data))
	return nil
}

// ZIP exports often wrap dist/ in another directory. Strip only the common
// ancestor, never select a nested index while discarding sibling files.
func (p *Project) stripWrapper() {
	var prefix string
	first := true
	for name := range p.Files {
		if first {
			prefix = path.Dir(name)
			first = false
		}
		for prefix != "." && !strings.HasPrefix(name, prefix+"/") {
			prefix = path.Dir(prefix)
		}
	}
	if prefix == "" || prefix == "." {
		return
	}
	files := make(map[string][]byte, len(p.Files))
	for name, data := range p.Files {
		files[strings.TrimPrefix(name, prefix+"/")] = data
	}
	p.Files = files
}

func (p *Project) finish() (*Project, error) {
	if len(bytes.TrimSpace(p.Files["index.html"])) == 0 {
		return nil, errors.New("missing or empty index.html; choose the built folder containing your home page")
	}
	names := make(map[string]bool, len(p.Files))
	for name := range p.Files {
		key := strings.ToLower(name)
		if names[key] {
			return nil, fmt.Errorf("two paths differ only in case: %q; rename one of them", name)
		}
		names[key] = true
	}
	for name := range names {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if names[dir] {
				return nil, fmt.Errorf("%q is both a file and a folder", dir)
			}
		}
	}
	p.Warnings = review(p.Files)
	return p, nil
}

// WriteZip emits the exact bytes being served, in stable order, without host
// paths, timestamps, permissions, or any runtime configuration.
func (p *Project) WriteZip(w io.Writer) error {
	names := make([]string, 0, len(p.Files))
	for name := range p.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	z := zip.NewWriter(w)
	for _, name := range names {
		out, err := z.Create(name)
		if err != nil {
			return err
		}
		if _, err := out.Write(p.Files[name]); err != nil {
			return err
		}
	}
	return z.Close()
}
