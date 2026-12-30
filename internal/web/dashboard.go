package web

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"pocketdeploy/internal/bundle"
)

func jsonReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, status int, message string) {
	jsonReply(w, status, map[string]string{"error": message})
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) error {
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ != "application/json" {
		return errors.New("expected JSON")
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid request body")
	}
	return nil
}

func controls(origin, frames string, mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-src "+frames+"; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Method == http.MethodPost && (r.Header.Get("Origin") != origin || r.Header.Get("X-PocketDeploy") != "1") {
			problem(w, http.StatusForbidden, "Open PocketDeploy again and retry.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) dashboard() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(embedded("static")))
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/files", s.files)
	mux.HandleFunc("GET /api/export", s.export)
	mux.HandleFunc("GET /api/qr.png", s.qr)
	mux.HandleFunc("POST /api/{action}", func(w http.ResponseWriter, r *http.Request) {
		if !s.changes.TryLock() {
			problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
			return
		}
		defer s.changes.Unlock()
		if err := s.change(w, r); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errChanged) {
				status = http.StatusConflict
			}
			problem(w, status, err.Error())
			return
		}
		s.state(w, r)
	})
	return controls(s.host.url, "http://127.0.0.1:*", mux)
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	nets := s.listNetworks()
	s.mu.Lock()
	var sharing any
	if active := s.active; active != nil {
		sharing = map[string]any{
			"url": active.link, "visitors": active.visitors(time.Now()),
			"localOnly": active.localOnly,
		}
	}
	p := s.project
	data := map[string]any{
		"version": s.version, "revision": s.revision, "networks": nets,
		"project": map[string]any{
			"name": p.Name, "sample": s.isSample, "bytes": p.Size, "files": len(p.Files),
			"spa": p.SPA, "warnings": p.Warnings, "build": s.build,
		},
		"preview": s.local.url + "/", "sharing": sharing, "notes": s.notes,
	}
	s.mu.Unlock()
	jsonReply(w, http.StatusOK, data)
}

// Only send the manifest when requested, not on every dashboard poll.
func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p, preview := s.project, s.local.url+"/"
	s.mu.Unlock()
	type entry struct {
		Name  string `json:"name"`
		Bytes int    `json:"bytes"`
	}
	files := make([]entry, 0, len(p.Files))
	for name, data := range p.Files {
		files = append(files, entry{name, len(data)})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	jsonReply(w, http.StatusOK, map[string]any{"preview": preview, "files": files})
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.project
	s.mu.Unlock()
	name := filepath.Base(strings.ReplaceAll(p.Name, "\\", "/")) + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if err := p.WriteZip(w); err != nil {
		// Don't make a partial archive look like a successful download.
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) qr(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	active := s.active
	s.mu.Unlock()
	if active == nil || active.localOnly {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(active.png)
}

func (s *Server) change(w http.ResponseWriter, r *http.Request) error {
	action := r.PathValue("action")
	revision := r.Header.Get("X-PocketDeploy-Revision")
	switch action {
	case "import", "folder":
		read := upload
		if action == "folder" {
			read = uploadFolder
		}
		p, err := read(w, r)
		if err != nil {
			return err
		}
		return s.replace(p, replacement{keep: r.URL.Query().Get("keep") == "1", revision: revision})
	case "sample":
		p, err := sample()
		if err != nil {
			return err
		}
		return s.replace(p, replacement{sample: true, revision: revision})
	case "solo":
		return s.start(nil)
	case "start":
		var req struct {
			IP string `json:"ip"`
		}
		if err := readJSON(w, r, &req); err != nil {
			return err
		}
		for _, n := range s.listNetworks() {
			if n.IP == req.IP {
				return s.start(&n)
			}
		}
		return errors.New("that network is unavailable; reconnect to Wi-Fi and select a network")
	case "stop":
		s.mu.Lock()
		active := s.active
		s.active = nil
		s.revision++
		s.mu.Unlock()
		active.close()
	case "clear":
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.changed(revision) {
			return errChanged
		}
		s.notes = []note{}
		s.revision++
	case "resolve":
		var req struct {
			ID       int   `json:"id"`
			Resolved *bool `json:"resolved"`
		}
		if err := readJSON(w, r, &req); err != nil || req.Resolved == nil {
			return errors.New("choose a note and its status")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.changed(revision) {
			return errChanged
		}
		i := slices.IndexFunc(s.notes, func(n note) bool { return n.ID == req.ID })
		if i < 0 {
			return errors.New("this note is no longer in the inbox")
		}
		if s.notes[i].Resolved != *req.Resolved {
			// A concurrent state response may still be encoding the previous slice.
			s.notes = slices.Clone(s.notes)
			s.notes[i].Resolved = *req.Resolved
			s.revision++
		}
	case "settings":
		var req struct {
			SPA *bool `json:"spa"`
		}
		if err := readJSON(w, r, &req); err != nil || req.SPA == nil {
			return errors.New("choose a routing mode")
		}
		s.mu.Lock()
		p := *s.project
		p.SPA = *req.SPA
		s.project = &p
		s.revision++
		s.mu.Unlock()
	default:
		return errors.New("unknown action")
	}
	return nil
}

// Stream a single file into memory; multipart uploads never spill onto disk.
func upload(w http.ResponseWriter, r *http.Request) (*bundle.Project, error) {
	r.Body = http.MaxBytesReader(w, r.Body, bundle.MaxUploadBytes+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, errors.New("select an HTML file or a ZIP")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		return nil, errors.New("choose a single file to open")
	}
	data, err := io.ReadAll(io.LimitReader(part, bundle.MaxUploadBytes+1))
	if err != nil || len(data) > bundle.MaxUploadBytes {
		return nil, errors.New("could not read upload; choose a file up to 64 MiB")
	}
	if _, err := reader.NextPart(); err != io.EOF {
		return nil, errors.New("upload a single HTML file or ZIP")
	}
	return bundle.Load(part.FileName(), data)
}

func uploadFolder(w http.ResponseWriter, r *http.Request) (*bundle.Project, error) {
	// Allow room for each encoded path and its multipart headers. The bundle
	// reader enforces the tighter limit on the actual site bytes.
	const overhead = bundle.MaxFiles * (5 << 10)
	r.Body = http.MaxBytesReader(w, r.Body, bundle.MaxUploadBytes+overhead)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, errors.New("select a folder containing index.html")
	}
	return bundle.FromFolder(func() (string, io.Reader, error) {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return "", nil, io.EOF
		}
		if err != nil || part.FileName() == "" {
			return "", nil, errors.New("could not read the folder; choose a built site up to 64 MiB")
		}
		// FormData uses the encoded relative path as the field name because
		// multipart file names lose their directory components.
		name, err := url.PathUnescape(part.FormName())
		if err != nil {
			return "", nil, errors.New("could not read a file path in the selected folder")
		}
		return name, part, nil
	})
}
