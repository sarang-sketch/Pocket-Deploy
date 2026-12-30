// Package web runs the local dashboard, project previews and temporary reviews.
package web

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/packet"
	"pocketdeploy/internal/runtime"
)

//go:embed static guest sample
var assets embed.FS

func embedded(dir string) fs.FS {
	sub, err := fs.Sub(assets, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func sample() (*bundle.Project, error) {
	return bundle.FromFS("Weekend vote", embedded("sample"))
}

type network struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
}

// Only offer private addresses. Prefer physical LAN adapters over virtual
// networks, but let the person sharing make the final choice.
func networks() []network {
	out := []network{}
	list, _ := net.Interfaces()
	for _, nic := range list {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := nic.Addrs()
		for _, addr := range addresses {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip.To4() != nil && ip.IsPrivate() {
				out = append(out, network{nic.Name, ip.String()})
			}
		}
	}
	rank := func(n network) int {
		name := strings.ToLower(n.Name)
		for _, virtual := range []string{"virtual", "vmware", "vethernet", "docker", "bridge", "warp", "vpn", "tailscale", "wsl", "br-", "tun"} {
			if strings.Contains(name, virtual) {
				return 2
			}
		}
		if strings.Contains(name, "wi-fi") || strings.HasPrefix(name, "wl") {
			return 0
		}
		return 1
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// Each endpoint has a distinct browser origin. Project code must never run
// on either the dashboard origin or the guest feedback origin.
type endpoint struct {
	net.Listener
	http *http.Server
	url  string
}

func bind(ip string, port int) (*endpoint, error) {
	ln, err := net.Listen("tcp4", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	return &endpoint{ln, &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second, WriteTimeout: 90 * time.Second,
		IdleTimeout: 45 * time.Second, MaxHeaderBytes: 32 << 10,
	}, "http://" + ln.Addr().String()}, nil
}

func (e *endpoint) serve(handler http.Handler) error {
	e.http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if "http://"+r.Host != e.url {
			http.Error(w, "Use the address shown in PocketDeploy.", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	})
	err := e.http.Serve(e.Listener)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (e *endpoint) close() {
	// Close the listener too if shutdown raced with the start of Serve.
	e.http.Close()
	e.Listener.Close()
}

func serveProject(w http.ResponseWriter, r *http.Request, p *bundle.Project, parent string, tracker *requestTracker, sup *runtime.Supervisor, expectedOrigin string) {
	// Prevent preview service workers from persisting on a reused local port.
	if r.Header.Get("Service-Worker") != "" {
		http.Error(w, "Service workers are disabled in previews.", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Security-Policy", "frame-ancestors "+parent)
	if sup != nil && sup.MatchesAPIPath(r.URL.Path) {
		if expectedOrigin != "" {
			if origin := r.Header.Get("Origin"); origin != "" && origin != expectedOrigin {
				problem(w, http.StatusForbidden, "Cross-origin API request blocked.")
				return
			}
		}
		proxy := sup.ProxyHandler()
		if tracker == nil {
			proxy.ServeHTTP(w, r)
			return
		}
		rec := &statusRecorder{ResponseWriter: w}
		proxy.ServeHTTP(rec, r)
		if code := rec.statusCode(); code >= 400 {
			tracker.record(r.URL.Path, code)
		}
		return
	}
	if tracker == nil {
		p.ServeHTTP(w, r)
		return
	}
	rec := &statusRecorder{ResponseWriter: w}
	p.ServeHTTP(rec, r)
	if code := rec.statusCode(); code >= 400 {
		tracker.record(r.URL.Path, code)
	}
}

type buildSnapshot struct {
	project *bundle.Project
	build   int
	local   *endpoint
	diff    bundle.BuildDiff
}

type packetInfo struct {
	// Target is the snapshot the imported file was saved for. The reviewed
	// origin below can be older, even when that file matches the current site.
	Target        packet.OriginMeta   `json:"target"`
	Name          string              `json:"name"`
	Fingerprint   string              `json:"fingerprint"`
	Build         int                 `json:"build"`
	Status        string              `json:"status"`
	Matched       bool                `json:"matched"`
	OriginDiffers bool                `json:"originDiffers,omitempty"`
	Sources       []packet.OriginMeta `json:"sources,omitempty"`
	SavedAt       time.Time           `json:"savedAt,omitempty"`
}

// Server owns the workspace projects and at most one active share link.
// Dashboard mutations are serialized separately so uploads don't prevent
// guests from viewing the current project.
type Server struct {
	changes        sync.Mutex
	mu             sync.Mutex
	closed         bool
	version        string
	host           *endpoint
	projects       []*workspaceEntry
	activeIdx      int
	nextProjectSeq int
	revision       int
	active         *review
	// Active entry mirrors kept synchronized under mu for internal package tests.
	notes        []note
	nextID       int
	listNetworks func() []network
}

// New binds the dashboard and preview exclusively to loopback. A nil
// project starts with the interactive example.
func New(version string, port int, initial *bundle.Project) (*Server, error) {
	isSample := initial == nil
	if isSample {
		var err error
		initial, err = sample()
		if err != nil {
			return nil, err
		}
	}
	host, err := bind("127.0.0.1", port)
	if err != nil {
		return nil, fmt.Errorf("cannot open local dashboard: %w", err)
	}
	s := &Server{
		version:      version,
		host:         host,
		listNetworks: networks,
	}
	if err := s.replace(initial, replacement{sample: isSample}); err != nil {
		host.close()
		return nil, err
	}
	return s, nil
}

func (s *Server) URL() string { return s.host.url + "/" }

func (s *Server) Serve() error { return s.host.serve(s.dashboard()) }

func (s *Server) Close() {
	type teardown struct {
		local   *endpoint
		prev    *buildSnapshot
		offline *endpoint
		sup     *runtime.Supervisor
	}
	s.mu.Lock()
	s.closed = true
	active := s.active
	s.active = nil
	items := make([]teardown, 0, len(s.projects))
	for _, entry := range s.projects {
		items = append(items, teardown{
			local:   entry.local,
			prev:    entry.prev,
			offline: entry.offlinePreview,
			sup:     entry.runtimeSup,
		})
		entry.local = nil
		entry.prev = nil
		entry.offlinePreview = nil
		entry.runtimeSup = nil
	}
	s.mu.Unlock()

	s.host.close()
	active.close()
	for _, item := range items {
		closeEntryResources(item.local, item.prev, item.offline, item.sup)
	}
}

type replacement struct {
	sample, keep bool
	revision     string
}

// PacketLoadOptions configures restoring or merging a review packet into the active project.
type PacketLoadOptions struct {
	AllowMismatch bool
	Merge         bool
	OverrideSPA   *bool
	Revision      string
}

var (
	errChanged    = errors.New("the review changed while you were deciding. Check the latest feedback and try again")
	errMismatch   = errors.New("review packet fingerprint does not match the loaded project")
	errInboxLimit = errors.New("merging this packet would exceed the inbox limit")
)

// Called with mu held at the point of deletion, not before reading the upload.
func (s *Server) changed(revision string) bool {
	return revision != "" && revision != strconv.Itoa(s.revision)
}

func mergeOriginLists(existing []packet.OriginMeta, additions ...packet.OriginMeta) []packet.OriginMeta {
	type key struct {
		fp    string
		build int
	}
	seen := make(map[key]int)
	var out []packet.OriginMeta
	add := func(o packet.OriginMeta) {
		if o.Fingerprint == "" || o.Build < 1 {
			return
		}
		k := key{fp: o.Fingerprint, build: o.Build}
		if idx, exists := seen[k]; exists {
			if out[idx].SavedAt.IsZero() && !o.SavedAt.IsZero() {
				out[idx].SavedAt = o.SavedAt
			}
			if out[idx].Name == "" {
				out[idx].Name = o.Name
			}
			return
		}
		seen[k] = len(out)
		out = append(out, o)
	}
	for _, e := range existing {
		add(e)
	}
	for _, a := range additions {
		add(a)
	}
	return out
}

func (s *Server) applyPacketWithOptions(pkt *packet.Packet, p *bundle.Project, res packet.VerifyResult, opts PacketLoadOptions) error {
	notes := cloneNotes(pkt.Notes)
	savedAt := pkt.Project.SavedAt
	if savedAt.IsZero() {
		savedAt = time.Now().UTC()
	}
	// Backfill note origins from pkt.Project if notes came from a legacy packet.
	for i := range notes {
		if notes[i].OriginFingerprint == "" && pkt.Project.Fingerprint != "" {
			notes[i].OriginFingerprint = pkt.Project.Fingerprint
			notes[i].OriginName = pkt.Project.Name
			ob := notes[i].Build
			if ob < 1 {
				ob = pkt.Project.Build
			}
			notes[i].OriginBuild = ob
		}
	}
	incomingOrigins := packet.Origins(pkt)
	target := packet.OriginMeta{
		Name:        res.PacketName,
		Fingerprint: res.PacketFingerprint,
		Build:       res.PacketBuild,
		SavedAt:     savedAt,
	}
	primaryOrigin := target
	if res.SourceFingerprint != "" && res.SourceBuild >= 1 {
		primaryOrigin = packet.OriginMeta{
			Name:        res.SourceName,
			Fingerprint: res.SourceFingerprint,
			Build:       res.SourceBuild,
			SavedAt:     savedAt,
		}
		if primaryOrigin.Name == "" {
			primaryOrigin.Name = res.PacketName
		}
	}
	infoSources := mergeOriginLists(nil, primaryOrigin)
	infoSources = mergeOriginLists(infoSources, incomingOrigins...)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return http.ErrServerClosed
	}
	cur := s.current()
	if s.changed(opts.Revision) || cur == nil || cur.project != p {
		return errChanged
	}
	if !res.Matched && !opts.AllowMismatch {
		return fmt.Errorf("%w: %s", errMismatch, res.Message)
	}
	if opts.Merge {
		if len(cur.notes)+len(notes) > packet.MaxNotes {
			return fmt.Errorf("%w: %d existing + %d incoming exceeds %d notes", errInboxLimit, len(cur.notes), len(notes), packet.MaxNotes)
		}
		nextID := max(cur.nextID, maxNoteID(cur.notes))
		// Ensure existing live notes also carry origin provenance before merging foreign notes.
		for i := range cur.notes {
			if cur.notes[i].OriginFingerprint == "" && cur.fingerprint != "" {
				cur.notes[i].OriginFingerprint = cur.fingerprint
				cur.notes[i].OriginName = cur.project.Name
				cur.notes[i].OriginBuild = max(1, cur.notes[i].Build)
			}
		}
		merged := make([]note, 0, len(cur.notes)+len(notes))
		merged = append(merged, cur.notes...)
		for i := range notes {
			nextID++
			notes[i].ID = nextID
			merged = append(merged, notes[i])
		}
		allSources := []packet.OriginMeta(nil)
		if cur.importedPacket != nil {
			allSources = mergeOriginLists(allSources, cur.importedPacket.Sources...)
			allSources = mergeOriginLists(allSources, packet.OriginMeta{
				Name:        cur.importedPacket.Name,
				Fingerprint: cur.importedPacket.Fingerprint,
				Build:       cur.importedPacket.Build,
				SavedAt:     cur.importedPacket.SavedAt,
			})
		} else if len(cur.notes) > 0 && cur.fingerprint != "" {
			allSources = mergeOriginLists(allSources, packet.OriginMeta{
				Name:        cur.project.Name,
				Fingerprint: cur.fingerprint,
				Build:       cur.build,
			})
		}
		allSources = mergeOriginLists(allSources, infoSources...)
		lead := primaryOrigin
		if len(allSources) > 0 && allSources[0].Fingerprint != cur.fingerprint {
			lead = allSources[0]
		}
		originDiffers := res.OriginDiffers || !res.Matched
		for _, src := range allSources {
			if src.Fingerprint != "" && src.Fingerprint != cur.fingerprint {
				originDiffers = true
				break
			}
		}
		cur.importedPacket = &packetInfo{
			Target:        target,
			Name:          lead.Name,
			Fingerprint:   lead.Fingerprint,
			Build:         lead.Build,
			Status:        res.Status,
			Matched:       res.Matched,
			OriginDiffers: originDiffers,
			Sources:       allSources,
			SavedAt:       savedAt,
		}
		cur.notes = merged
		cur.nextID = nextID
		cur.inboxGen++
		s.revision++
		s.syncMirrorLocked()
		return nil
	}
	originDiffers := res.OriginDiffers || !res.Matched || (primaryOrigin.Fingerprint != "" && primaryOrigin.Fingerprint != cur.fingerprint)
	info := &packetInfo{
		Target:        target,
		Name:          primaryOrigin.Name,
		Fingerprint:   primaryOrigin.Fingerprint,
		Build:         primaryOrigin.Build,
		Status:        res.Status,
		Matched:       res.Matched,
		OriginDiffers: originDiffers,
		Sources:       infoSources,
		SavedAt:       savedAt,
	}
	if res.Matched {
		if pkt.Project.Build >= 1 && pkt.Project.Build > cur.build {
			cur.build = pkt.Project.Build
		}
		targetSPA := pkt.Project.SPA
		if opts.OverrideSPA != nil {
			targetSPA = *opts.OverrideSPA
		}
		if cur.project.SPA != targetSPA {
			updated := *cur.project
			updated.SPA = targetSPA
			cur.project = &updated
			cur.analysis = updated.Analyze()
		}
	}
	cur.notes = notes
	cur.nextID = maxNoteID(notes)
	cur.importedPacket = info
	cur.inboxGen++
	s.revision++
	s.syncMirrorLocked()
	return nil
}

// LoadPacketWithOptions verifies and restores or merges a review packet into the active project's inbox.
func (s *Server) LoadPacketWithOptions(pkt *packet.Packet, opts PacketLoadOptions) (*packet.VerifyResult, error) {
	if pkt == nil {
		return nil, errors.New("review packet is missing")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, http.ErrServerClosed
	}
	if s.changed(opts.Revision) {
		s.mu.Unlock()
		return nil, errChanged
	}
	cur := s.current()
	var p *bundle.Project
	if cur != nil {
		p = cur.project
	}
	s.mu.Unlock()
	res := packet.Verify(pkt, p)
	if err := s.applyPacketWithOptions(pkt, p, res, opts); err != nil {
		return &res, err
	}
	return &res, nil
}

// LoadPacket verifies and restores a review packet into the active project's inbox.
func (s *Server) LoadPacket(pkt *packet.Packet, allowMismatch bool) (*packet.VerifyResult, error) {
	return s.LoadPacketWithOptions(pkt, PacketLoadOptions{AllowMismatch: allowMismatch})
}

// Never carry a live invitation over to files the host hasn't shared.
func (s *Server) replace(p *bundle.Project, opts replacement) error {
	analysis := p.Analyze()
	fp := p.Fingerprint()
	var (
		compared *bundle.Project
		diff     bundle.BuildDiff
	)
	if opts.keep {
		s.mu.Lock()
		if cur := s.current(); cur != nil {
			compared = cur.project
		}
		s.mu.Unlock()
		if compared == nil {
			return errChanged
		}
		// File maps are immutable. Compare outside the lock so a large site
		// doesn't block a reviewer sending a note.
		if maps.EqualFunc(compared.Files, p.Files, bytes.Equal) {
			return errors.New("these files match the current build. Rebuild your site and choose the updated output")
		}
		diff = bundle.Diff(compared, p)
	}
	local, err := bind("127.0.0.1", 0)
	if err != nil {
		return errors.New("could not open a local preview port")
	}
	s.mu.Lock()
	if s.closed || s.changed(opts.revision) {
		closed := s.closed
		s.mu.Unlock()
		local.close()
		if closed {
			return http.ErrServerClosed
		}
		return errChanged
	}
	cur := s.current()
	if cur == nil {
		if opts.keep {
			s.mu.Unlock()
			local.close()
			return errChanged
		}
		cur = &workspaceEntry{
			id:         s.allocProjectIDLocked(),
			build:      1,
			inboxGen:   1,
			hostFailed: newRequestTracker(),
			notes:      []note{},
		}
		s.projects = []*workspaceEntry{cur}
		s.activeIdx = 0
	}
	old, oldProject, oldBuild, oldPrev, oldOffline, active := cur.local, cur.project, cur.build, cur.prev, cur.offlinePreview, s.active
	cur.offlinePreview = nil
	var (
		toClose *endpoint
		oldSup  *runtime.Supervisor
	)
	if opts.keep {
		if oldProject != compared {
			s.mu.Unlock()
			recomputed := bundle.Diff(oldProject, p)
			s.mu.Lock()
			if s.closed || s.changed(opts.revision) || s.current() != cur || cur.project != oldProject {
				closed := s.closed
				s.mu.Unlock()
				local.close()
				if closed {
					return http.ErrServerClosed
				}
				return errChanged
			}
			diff = recomputed
		}
		p.SPA = oldProject.SPA
		cur.build++
		cur.prev = &buildSnapshot{project: oldProject, build: oldBuild, local: old, diff: diff}
		toClose = nil
		if oldPrev != nil {
			toClose = oldPrev.local
		}
		if cur.importedPacket != nil {
			pi := *cur.importedPacket
			pi.Matched = pi.Target.Fingerprint == fp
			pi.OriginDiffers = pi.Fingerprint != fp
			for _, source := range pi.Sources {
				if source.Fingerprint != "" && source.Fingerprint != fp {
					pi.OriginDiffers = true
					break
				}
			}
			if pi.Matched {
				pi.Status = "match"
			} else {
				pi.Status = "mismatch"
			}
			cur.importedPacket = &pi
		}
	} else {
		cur.notes = []note{}
		cur.nextID = 0
		cur.inboxGen++
		cur.build = 1
		cur.prev = nil
		cur.importedPacket = nil
		oldSup = cur.runtimeSup
		cur.runtimeSup = nil
		cur.manifest = nil
		cur.projectDir = ""
		cur.envKeysSet = nil
		toClose = old
	}
	cur.local, cur.project, cur.fingerprint, cur.analysis, cur.isSample = local, p, fp, analysis, opts.sample
	cur.hostFailed = newRequestTracker()
	s.active = nil
	s.revision++
	s.syncMirrorLocked()
	s.mu.Unlock()

	go s.serveEntryEndpoint(cur, local)
	if oldOffline != nil {
		oldOffline.close()
	}
	if toClose != nil {
		toClose.close()
	}
	if !opts.keep && oldPrev != nil && oldPrev.local != nil {
		oldPrev.local.close()
	}
	if oldSup != nil {
		_ = oldSup.Stop()
	}
	active.close()
	return nil
}
