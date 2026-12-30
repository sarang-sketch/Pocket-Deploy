package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/packet"
	"pocketdeploy/internal/runtime"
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
	mux.HandleFunc("GET /api/compatibility", s.compatibility)
	mux.HandleFunc("GET /api/packet", s.exportPacket)
	mux.HandleFunc("GET /api/report", s.exportReport)
	mux.HandleFunc("GET /api/export", s.export)
	mux.HandleFunc("GET /api/export-html", s.exportHTML)
	mux.HandleFunc("GET /api/export-html-report", s.exportHTMLReport)
	mux.HandleFunc("POST /api/offline-test", s.offlineTest)
	mux.HandleFunc("GET /api/recheck", s.recheckRoute)
	mux.HandleFunc("GET /api/qr.png", s.qr)
	mux.HandleFunc("GET /api/runtime/logs", s.runtimeLogs)
	mux.HandleFunc("POST /api/packet/inspect", s.inspectPacket)
	mux.HandleFunc("POST /api/packet/import", s.importPacket)
	mux.HandleFunc("POST /api/diagnostics/clear", s.clearDiagnostics)
	mux.HandleFunc("POST /api/workspace/select", s.selectWorkspace)
	mux.HandleFunc("POST /api/workspace/add", s.addWorkspace(upload))
	mux.HandleFunc("POST /api/workspace/add-folder", s.addWorkspace(uploadFolder))
	mux.HandleFunc("POST /api/workspace/remove", s.removeWorkspace)
	mux.HandleFunc("POST /api/runtime/start", s.startRuntime)
	mux.HandleFunc("POST /api/runtime/restart", s.restartRuntime)
	mux.HandleFunc("POST /api/runtime/stop", s.stopRuntime)
	mux.HandleFunc("POST /api/runtime/logs/clear", s.clearRuntimeLogs)
	mux.HandleFunc("POST /api/data/merge", s.mergeData)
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
	lanIP := ""
	if active := s.active; active != nil {
		sharing = map[string]any{
			"url": active.link, "visitors": active.visitors(time.Now()),
			"localOnly": active.localOnly,
		}
		if !active.localOnly {
			lanIP = active.lanIP
		}
	}
	cur := s.current()
	p := cur.project
	fp := cur.fingerprint
	analysis := cur.analysis
	var prevBuild any
	if cur.prev != nil {
		prevBuild = map[string]any{
			"build":   cur.prev.build,
			"preview": cur.prev.local.url + "/",
			"diff":    cur.prev.diff,
		}
	}
	var pi *packetInfo
	if cur.importedPacket != nil {
		copied := *cur.importedPacket
		pi = &copied
	}
	tracker := cur.hostFailed
	notes := cur.notes
	var rtSnap *runtimeSnapshot
	if cur.manifest != nil {
		rtSnap = &runtimeSnapshot{
			m:          cur.manifest,
			projectDir: cur.projectDir,
			sup:        cur.runtimeSup,
			envKeysSet: slices.Clone(cur.envKeysSet),
			lanIP:      lanIP,
		}
	}
	wsSnaps := make([]workspaceEntrySnapshot, 0, len(s.projects))
	for i, entry := range s.projects {
		wsSnaps = append(wsSnaps, workspaceEntrySnapshot{
			id:          entry.id,
			name:        entry.project.Name,
			build:       entry.build,
			sample:      entry.isSample,
			files:       len(entry.project.Files),
			compat:      entry.analysis.Status,
			openNotes:   countOpenNotes(entry.notes),
			totalNotes:  len(entry.notes),
			hasManifest: entry.manifest != nil,
			hasBackend:  entry.manifest != nil && entry.manifest.Backend != nil,
			sup:         entry.runtimeSup,
			active:      i == s.activeIdx,
		})
	}
	data := map[string]any{
		"version":         s.version,
		"revision":        s.revision,
		"inboxGen":        cur.inboxGen,
		"networks":        nets,
		"activeProjectId": cur.id,
		"project": map[string]any{
			"name": p.Name, "sample": cur.isSample, "bytes": p.Size, "files": len(p.Files),
			"spa": p.SPA, "warnings": p.Warnings, "build": cur.build,
			"fingerprint": fp,
			"compatibility": map[string]any{
				"status":         analysis.Status,
				"missingCount":   len(analysis.MissingAssets),
				"localLinkCount": len(analysis.LocalLinks),
				"externalCount":  len(analysis.ExternalHosts),
				"apiCount":       len(analysis.APIRefs),
				"localhostCount": len(analysis.LocalhostRefs),
				"dynamicCount":   len(analysis.DynamicWarnings),
			},
		},
		"preview":       cur.local.url + "/",
		"sharing":       sharing,
		"notes":         notes,
		"packetInfo":    pi,
		"previousBuild": prevBuild,
	}
	s.mu.Unlock()

	ws := make([]workspaceSummary, 0, len(wsSnaps))
	for _, snap := range wsSnaps {
		rtState := ""
		if snap.sup != nil {
			rtState = snap.sup.Status().State
		} else if snap.hasBackend {
			rtState = runtime.StateStopped
		}
		ws = append(ws, workspaceSummary{
			ID:                  snap.id,
			Name:                snap.name,
			Build:               snap.build,
			Sample:              snap.sample,
			Files:               snap.files,
			CompatibilityStatus: snap.compat,
			OpenNotes:           snap.openNotes,
			TotalNotes:          snap.totalNotes,
			HasManifest:         snap.hasManifest,
			RuntimeState:        rtState,
			Active:              snap.active,
		})
	}
	data["workspace"] = ws
	data["runtime"] = s.buildRuntimeView(rtSnap)
	data["failedRequests"] = tracker.snapshot()
	jsonReply(w, http.StatusOK, data)
}

// Only send the manifest when requested, not on every dashboard poll.
func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cur := s.current()
	p, preview := cur.project, cur.local.url+"/"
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
	p := s.current().project
	s.mu.Unlock()
	name := bundle.SafeFilename(p.Name) + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if err := p.WriteZip(w); err != nil {
		// Don't make a partial archive look like a successful download.
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) compatibility(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	report := s.current().analysis
	s.mu.Unlock()
	jsonReply(w, http.StatusOK, report)
}

func attachPacketProvenance(pkt *packet.Packet, pi *packetInfo, curFP string) {
	if pkt == nil || pi == nil {
		return
	}
	origins := mergeOriginLists(nil, pi.Sources...)
	origins = mergeOriginLists(origins, packet.OriginMeta{
		Name:        pi.Name,
		Fingerprint: pi.Fingerprint,
		Build:       pi.Build,
		SavedAt:     pi.SavedAt,
	})
	for _, n := range pkt.Notes {
		if n.OriginFingerprint != "" {
			ob := n.OriginBuild
			if ob < 1 {
				ob = n.Build
			}
			origins = mergeOriginLists(origins, packet.OriginMeta{
				Name:        n.OriginName,
				Fingerprint: n.OriginFingerprint,
				Build:       ob,
			})
		}
	}
	var foreign []packet.OriginMeta
	for _, o := range origins {
		if o.Fingerprint != "" && o.Fingerprint != curFP {
			foreign = append(foreign, o)
		}
	}
	if len(foreign) == 0 && !pi.OriginDiffers && pi.Fingerprint == curFP {
		return
	}
	if pi.Fingerprint != "" && (pi.OriginDiffers || pi.Fingerprint != curFP) {
		src := packet.OriginMeta{
			Name:        pi.Name,
			Fingerprint: pi.Fingerprint,
			Build:       max(1, pi.Build),
			SavedAt:     pi.SavedAt,
		}
		pkt.Source = &src
	} else if len(foreign) > 0 {
		src := foreign[0]
		pkt.Source = &src
	}
	if len(origins) > 0 {
		pkt.Sources = origins
	}
}

func (s *Server) exportPacket(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cur := s.current()
	p, build, version, fp := cur.project, cur.build, s.version, cur.fingerprint
	notes := cloneNotes(cur.notes)
	var pi *packetInfo
	if cur.importedPacket != nil {
		copied := *cur.importedPacket
		copied.Sources = slices.Clone(cur.importedPacket.Sources)
		pi = &copied
	}
	s.mu.Unlock()
	pkt := packet.New(version, p, build, notes)
	attachPacketProvenance(pkt, pi, fp)
	data, err := packet.Marshal(pkt)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "exceed") || strings.Contains(lower, "too large") || strings.Contains(lower, "size") || strings.Contains(lower, "mib") {
			problem(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		problem(w, http.StatusInternalServerError, "Could not build the review packet.")
		return
	}
	if len(data) > packet.MaxPacketBytes {
		problem(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("review packet exceeds %d bytes (%d MiB)", packet.MaxPacketBytes, packet.MaxPacketBytes>>20))
		return
	}
	name := bundle.SafeFilename(p.Name) + packet.Extension
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = w.Write(data)
}

func (s *Server) exportReport(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cur := s.current()
	p, build, version, fp := cur.project, cur.build, s.version, cur.fingerprint
	notes := cloneNotes(cur.notes)
	var pi *packetInfo
	if cur.importedPacket != nil {
		copied := *cur.importedPacket
		copied.Sources = slices.Clone(cur.importedPacket.Sources)
		pi = &copied
	}
	s.mu.Unlock()
	pkt := packet.New(version, p, build, notes)
	attachPacketProvenance(pkt, pi, fp)
	opts := packet.ReportOptions{
		CurrentBuild: build,
		CurrentName:  p.Name,
	}
	if pi != nil || pkt.Source != nil {
		v := packet.VerifyResult{
			CurrentFingerprint: fp,
			CurrentName:        p.Name,
			TotalNotes:         len(notes),
			OpenNotes:          countOpenNotes(notes),
		}
		if pi != nil {
			v.Status = pi.Status
			v.Matched = pi.Matched
			v.OriginDiffers = pi.OriginDiffers
			v.PacketFingerprint = pi.Target.Fingerprint
			v.PacketName = pi.Target.Name
			v.PacketBuild = pi.Target.Build
			v.Sources = pi.Sources
		}
		if pkt.Source != nil {
			v.SourceName = pkt.Source.Name
			v.SourceFingerprint = pkt.Source.Fingerprint
			v.SourceBuild = pkt.Source.Build
			v.OriginDiffers = true
		}
		opts.Verification = &v
	}
	md := packet.RenderMarkdown(pkt, opts)
	name := bundle.SafeFilename(p.Name) + "-feedback.md"
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Write([]byte(md))
}

func singleFileOpts(r *http.Request) bundle.SingleFileOptions {
	q := r.URL.Query()
	return bundle.SingleFileOptions{
		Strict:       q.Get("strict") == "1",
		PortableData: q.Get("portable") == "1",
	}
}

func (s *Server) exportHTML(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.current().project
	s.mu.Unlock()
	data, report, err := p.WriteSingleFile(singleFileOpts(r))
	if err != nil {
		jsonReply(w, http.StatusBadRequest, map[string]any{
			"error":  err.Error(),
			"report": report,
		})
		return
	}
	name := bundle.SafeFilename(p.Name) + "-offline.html"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Write(data)
}

func (s *Server) exportHTMLReport(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.current().project
	s.mu.Unlock()
	_, report, err := p.WriteSingleFile(singleFileOpts(r))
	resp := map[string]any{"report": report}
	if err != nil {
		resp["error"] = err.Error()
	}
	jsonReply(w, http.StatusOK, resp)
}

func readPacketUpload(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, int64(packet.MaxPacketBytes)+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, errors.New("select a .pocketreview packet file")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		return nil, errors.New("choose a single review packet file")
	}
	data, err := io.ReadAll(io.LimitReader(part, int64(packet.MaxPacketBytes)+1))
	if err != nil || len(data) > packet.MaxPacketBytes {
		return nil, fmt.Errorf("review packet is too large (max %d MiB)", packet.MaxPacketBytes>>20)
	}
	if _, err := reader.NextPart(); err != io.EOF {
		return nil, errors.New("upload a single review packet file")
	}
	return data, nil
}

func (s *Server) inspectPacket(w http.ResponseWriter, r *http.Request) {
	data, err := readPacketUpload(w, r)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	pkt, err := packet.Parse(data)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	p := s.current().project
	s.mu.Unlock()
	res := packet.Verify(pkt, p)
	jsonReply(w, http.StatusOK, map[string]any{
		"packet":       pkt,
		"verification": res,
	})
}

func (s *Server) importPacket(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	q := r.URL.Query()
	var allowMismatch bool
	switch q.Get("mode") {
	case "", "exact":
		allowMismatch = false
	case "attach":
		allowMismatch = true
	default:
		problem(w, http.StatusBadRequest, "invalid packet import mode")
		return
	}
	var merge bool
	switch q.Get("action") {
	case "", "replace":
		merge = false
	case "merge":
		merge = true
	default:
		problem(w, http.StatusBadRequest, "invalid packet import action")
		return
	}

	revision := r.Header.Get("X-PocketDeploy-Revision")
	data, err := readPacketUpload(w, r)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	pkt, err := packet.Parse(data)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.LoadPacketWithOptions(pkt, PacketLoadOptions{
		AllowMismatch: allowMismatch,
		Merge:         merge,
		Revision:      revision,
	})
	if err != nil {
		if errors.Is(err, errMismatch) && res != nil {
			jsonReply(w, http.StatusConflict, map[string]any{
				"error":        res.Message,
				"verification": *res,
			})
			return
		}
		if errors.Is(err, errChanged) || errors.Is(err, errInboxLimit) || errors.Is(err, http.ErrServerClosed) {
			problem(w, http.StatusConflict, err.Error())
			return
		}
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	s.state(w, r)
}

const offlinePreviewCSP = "default-src 'none'; script-src 'unsafe-inline' data: blob:; style-src 'unsafe-inline' data:; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src data: blob:; child-src data: blob:"

func (s *Server) offlineTest(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	portable := r.URL.Query().Get("portable") == "1" || r.URL.Query().Get("portableData") == "1"
	if r.Body != nil {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, (16<<10)+1))
		if err != nil || len(rawBody) > 16<<10 {
			problem(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if len(bytes.TrimSpace(rawBody)) > 0 {
			typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if typ != "application/json" {
				problem(w, http.StatusBadRequest, "expected JSON")
				return
			}
			var req struct {
				Portable     bool `json:"portable"`
				PortableData bool `json:"portableData"`
			}
			dec := json.NewDecoder(bytes.NewReader(rawBody))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
				problem(w, http.StatusBadRequest, "invalid request body")
				return
			}
			portable = portable || req.Portable || req.PortableData
		}
	}

	revision := r.Header.Get("X-PocketDeploy-Revision")
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		return
	}
	if s.changed(revision) {
		s.mu.Unlock()
		problem(w, http.StatusConflict, errChanged.Error())
		return
	}
	cur := s.current()
	if cur == nil || cur.project == nil {
		s.mu.Unlock()
		problem(w, http.StatusBadRequest, "No project is loaded.")
		return
	}
	p := cur.project
	s.mu.Unlock()

	htmlBytes, report, buildErr := p.WriteSingleFile(bundle.SingleFileOptions{PortableData: portable})
	if buildErr != nil {
		jsonReply(w, http.StatusBadRequest, map[string]any{
			"error":  buildErr.Error(),
			"report": report,
		})
		return
	}

	ep, err := bind("127.0.0.1", 0)
	if err != nil {
		problem(w, http.StatusInternalServerError, "Could not open an offline sandbox preview port.")
		return
	}

	s.mu.Lock()
	if s.closed || s.changed(revision) || s.current() != cur || cur.project != p {
		closed := s.closed
		s.mu.Unlock()
		ep.close()
		if closed {
			problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		} else {
			problem(w, http.StatusConflict, errChanged.Error())
		}
		return
	}
	oldOffline := cur.offlinePreview
	cur.offlinePreview = ep
	s.mu.Unlock()

	payload := bytes.Clone(htmlBytes)
	go func() {
		_ = ep.serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Service-Worker") != "" {
				http.Error(w, "Service workers are disabled in previews.", http.StatusForbidden)
				return
			}
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Security-Policy", offlinePreviewCSP)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(payload)
			}
		}))
	}()

	if oldOffline != nil {
		oldOffline.close()
	}

	jsonReply(w, http.StatusOK, map[string]any{
		"url":    ep.url + "/",
		"report": report,
	})
}

func probeLocalRouteStatus(ctx context.Context, baseURL, cleanRoute string) (int, error) {
	baseParsed, err := url.Parse(baseURL)
	if err != nil {
		return 0, err
	}
	relParsed, err := url.Parse(cleanRoute)
	if err != nil || relParsed.IsAbs() || relParsed.Host != "" {
		return 0, errors.New("invalid route path")
	}
	target := baseParsed.ResolveReference(relParsed)
	if target.Host != baseParsed.Host || target.Scheme != baseParsed.Scheme {
		return 0, errors.New("route resolves outside local preview")
	}
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	probe := func(method string) (*http.Response, error) {
		req, reqErr := http.NewRequestWithContext(ctx, method, target.String(), nil)
		if reqErr != nil {
			return nil, reqErr
		}
		return client.Do(req)
	}
	resp, err := probe(http.MethodHead)
	if err == nil && resp.StatusCode == http.StatusMethodNotAllowed {
		_ = resp.Body.Close()
		resp, err = probe(http.MethodGet)
	}
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func (s *Server) recheckRoute(w http.ResponseWriter, r *http.Request) {
	rawRoute := strings.TrimSpace(r.URL.Query().Get("route"))
	cleanRoute := packet.SanitizeRoute(rawRoute)
	if cleanRoute == "" || !strings.HasPrefix(cleanRoute, "/") || strings.HasPrefix(cleanRoute, "//") {
		problem(w, http.StatusBadRequest, "Provide a valid local route starting with /.")
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		return
	}
	cur := s.current()
	var localBase, prevBase string
	var currentBuild, previousBuild int
	if cur != nil && cur.local != nil {
		localBase = cur.local.url
		currentBuild = cur.build
	}
	if cur != nil && cur.prev != nil && cur.prev.local != nil {
		prevBase = cur.prev.local.url
		previousBuild = cur.prev.build
	}
	s.mu.Unlock()

	if localBase == "" {
		problem(w, http.StatusConflict, "No local preview server is active.")
		return
	}

	curStatus, err := probeLocalRouteStatus(r.Context(), localBase, cleanRoute)
	if err != nil {
		problem(w, http.StatusBadGateway, "Could not inspect route on local preview.")
		return
	}
	out := map[string]any{
		"route":         cleanRoute,
		"status":        curStatus,
		"currentBuild":  currentBuild,
		"currentStatus": curStatus,
		"hasPrevious":   prevBase != "",
	}
	if prevBase != "" {
		out["previousBuild"] = previousBuild
		if prevStatus, prevErr := probeLocalRouteStatus(r.Context(), prevBase, cleanRoute); prevErr == nil {
			out["previousStatus"] = prevStatus
		}
	}
	jsonReply(w, http.StatusOK, out)
}

func (s *Server) clearDiagnostics(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()
	revision := r.Header.Get("X-PocketDeploy-Revision")
	s.mu.Lock()
	if s.changed(revision) {
		s.mu.Unlock()
		problem(w, http.StatusConflict, errChanged.Error())
		return
	}
	s.current().hostFailed = newRequestTracker()
	s.revision++
	s.mu.Unlock()
	s.state(w, r)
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
		cur := s.current()
		cur.notes = []note{}
		cur.inboxGen++
		s.revision++
		s.syncMirrorLocked()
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
		cur := s.current()
		i := slices.IndexFunc(cur.notes, func(n note) bool { return n.ID == req.ID })
		if i < 0 {
			return errors.New("this note is no longer in the inbox")
		}
		if cur.notes[i].Resolved != *req.Resolved {
			// A concurrent state response may still be encoding the previous slice.
			cur.notes = slices.Clone(cur.notes)
			cur.notes[i].Resolved = *req.Resolved
			s.revision++
			s.syncMirrorLocked()
		}
	case "settings":
		var req struct {
			SPA *bool `json:"spa"`
		}
		if err := readJSON(w, r, &req); err != nil || req.SPA == nil {
			return errors.New("choose a routing mode")
		}
		s.mu.Lock()
		cur := s.current()
		p := *cur.project
		p.SPA = *req.SPA
		cur.project = &p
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
