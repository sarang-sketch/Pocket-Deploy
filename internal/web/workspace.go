package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/manifest"
	"pocketdeploy/internal/runtime"
)

// MaxWorkspaceProjects caps the number of independent projects held in one workspace.
const MaxWorkspaceProjects = 12

type workspaceEntry struct {
	id             string
	project        *bundle.Project
	isSample       bool
	fingerprint    string
	analysis       bundle.CompatibilityReport
	build          int
	local          *endpoint
	prev           *buildSnapshot
	offlinePreview *endpoint
	hostFailed     *requestTracker
	importedPacket *packetInfo
	notes          []note
	nextID         int
	inboxGen       int
	manifest       *manifest.Manifest
	projectDir     string
	runtimeSup     *runtime.Supervisor
	envKeysSet     []string
}

type workspaceSummary struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Build               int    `json:"build"`
	Sample              bool   `json:"sample"`
	Files               int    `json:"files"`
	CompatibilityStatus string `json:"compatibilityStatus"`
	OpenNotes           int    `json:"openNotes"`
	TotalNotes          int    `json:"totalNotes"`
	HasManifest         bool   `json:"hasManifest"`
	RuntimeState        string `json:"runtimeState"`
	Active              bool   `json:"active"`
}

type workspaceEntrySnapshot struct {
	id          string
	name        string
	build       int
	sample      bool
	files       int
	compat      string
	openNotes   int
	totalNotes  int
	hasManifest bool
	hasBackend  bool
	sup         *runtime.Supervisor
	active      bool
}

// current returns the active workspace entry. Caller must hold s.mu.
func (s *Server) current() *workspaceEntry {
	if len(s.projects) == 0 {
		return nil
	}
	if s.activeIdx < 0 || s.activeIdx >= len(s.projects) {
		s.activeIdx = 0
	}
	return s.projects[s.activeIdx]
}

// allocProjectIDLocked assigns a unique workspace project ID. Caller must hold s.mu.
func (s *Server) allocProjectIDLocked() string {
	s.nextProjectSeq++
	return fmt.Sprintf("p%d", s.nextProjectSeq)
}

// syncMirrorLocked keeps s.notes and s.nextID aligned with the active entry.
// Caller must hold s.mu.
func (s *Server) syncMirrorLocked() {
	if cur := s.current(); cur != nil {
		s.notes = cur.notes
		s.nextID = cur.nextID
		return
	}
	s.notes = []note{}
	s.nextID = 0
}

func (s *Server) serveEntryEndpoint(entry *workspaceEntry, local *endpoint) {
	_ = local.serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		var (
			current    *bundle.Project
			reqTracker *requestTracker
			sup        *runtime.Supervisor
		)
		switch {
		case local == entry.local:
			current = entry.project
			reqTracker = entry.hostFailed
			sup = entry.runtimeSup
		case entry.prev != nil && local == entry.prev.local:
			current = entry.prev.project
		}
		s.mu.Unlock()
		if current == nil {
			http.NotFound(w, r)
			return
		}
		serveProject(w, r, current, s.host.url, reqTracker, sup, local.url)
	}))
}

func closeEntryResources(local *endpoint, prev *buildSnapshot, offlinePreview *endpoint, sup *runtime.Supervisor) {
	if local != nil {
		local.close()
	}
	if prev != nil && prev.local != nil {
		prev.local.close()
	}
	if offlinePreview != nil {
		offlinePreview.close()
	}
	if sup != nil {
		_ = sup.Stop()
	}
}

// AddProject adds an independent project to the workspace without disturbing
// existing projects or changing the active project.
func (s *Server) AddProject(p *bundle.Project) (string, error) {
	return s.addProject(p, false, false, "")
}

func (s *Server) addProject(p *bundle.Project, isSample, selectNew bool, revision string) (string, error) {
	if p == nil {
		return "", errors.New("project is missing")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", http.ErrServerClosed
	}
	if len(s.projects) >= MaxWorkspaceProjects {
		s.mu.Unlock()
		return "", fmt.Errorf("workspace limit reached (%d projects)", MaxWorkspaceProjects)
	}
	s.mu.Unlock()

	analysis := p.Analyze()
	fp := p.Fingerprint()
	local, err := bind("127.0.0.1", 0)
	if err != nil {
		return "", errors.New("could not open a local preview port")
	}

	var retired *review
	s.mu.Lock()
	if s.closed || s.changed(revision) || len(s.projects) >= MaxWorkspaceProjects {
		closed := s.closed
		full := len(s.projects) >= MaxWorkspaceProjects
		s.mu.Unlock()
		local.close()
		if closed {
			return "", http.ErrServerClosed
		}
		if full {
			return "", fmt.Errorf("workspace limit reached (%d projects)", MaxWorkspaceProjects)
		}
		return "", errChanged
	}
	entry := &workspaceEntry{
		id:          s.allocProjectIDLocked(),
		project:     p,
		isSample:    isSample,
		fingerprint: fp,
		analysis:    analysis,
		build:       1,
		inboxGen:    1,
		local:       local,
		hostFailed:  newRequestTracker(),
		notes:       []note{},
	}
	s.projects = append(s.projects, entry)
	if selectNew {
		s.activeIdx = len(s.projects) - 1
		retired = s.active
		s.active = nil
	}
	s.revision++
	s.syncMirrorLocked()
	s.mu.Unlock()

	go s.serveEntryEndpoint(entry, local)
	retired.close()
	return entry.id, nil
}

func (s *Server) selectWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(w, r, &req); err != nil || req.ID == "" {
		problem(w, http.StatusBadRequest, "Choose a project to open.")
		return
	}
	revision := r.Header.Get("X-PocketDeploy-Revision")

	var retired *review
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
	idx := slices.IndexFunc(s.projects, func(e *workspaceEntry) bool { return e.id == req.ID })
	if idx < 0 {
		s.mu.Unlock()
		problem(w, http.StatusBadRequest, "That project is no longer in the workspace.")
		return
	}
	if idx != s.activeIdx {
		s.activeIdx = idx
		retired = s.active
		s.active = nil
		s.revision++
		s.syncMirrorLocked()
	}
	s.mu.Unlock()

	retired.close()
	s.state(w, r)
}

func (s *Server) addWorkspace(read func(http.ResponseWriter, *http.Request) (*bundle.Project, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.changes.TryLock() {
			problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
			return
		}
		defer s.changes.Unlock()

		revision := r.Header.Get("X-PocketDeploy-Revision")
		p, err := read(w, r)
		if err != nil {
			problem(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := s.addProject(p, false, true, revision); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errChanged) {
				status = http.StatusConflict
			}
			problem(w, status, err.Error())
			return
		}
		s.state(w, r)
	}
}

func (s *Server) removeWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.changes.TryLock() {
		problem(w, http.StatusConflict, "A project change is in progress. Try again in a moment.")
		return
	}
	defer s.changes.Unlock()

	var req struct {
		ID string `json:"id"`
	}
	if err := readJSON(w, r, &req); err != nil || req.ID == "" {
		problem(w, http.StatusBadRequest, "Choose a project to remove.")
		return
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
	idx := slices.IndexFunc(s.projects, func(e *workspaceEntry) bool { return e.id == req.ID })
	if idx < 0 {
		s.mu.Unlock()
		problem(w, http.StatusBadRequest, "That project is no longer in the workspace.")
		return
	}
	needSample := len(s.projects) == 1
	s.mu.Unlock()

	var (
		sampleProj  *bundle.Project
		sampleLocal *endpoint
	)
	if needSample {
		var err error
		sampleProj, err = sample()
		if err != nil {
			problem(w, http.StatusInternalServerError, "Could not restore the example project.")
			return
		}
		sampleLocal, err = bind("127.0.0.1", 0)
		if err != nil {
			problem(w, http.StatusInternalServerError, "Could not open a local preview port.")
			return
		}
	}

	var (
		oldLocal   *endpoint
		oldPrev    *buildSnapshot
		oldOffline *endpoint
		oldSup     *runtime.Supervisor
		retired    *review
		newEntry   *workspaceEntry
	)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if sampleLocal != nil {
			sampleLocal.close()
		}
		problem(w, http.StatusConflict, http.ErrServerClosed.Error())
		return
	}
	if s.changed(revision) {
		s.mu.Unlock()
		if sampleLocal != nil {
			sampleLocal.close()
		}
		problem(w, http.StatusConflict, errChanged.Error())
		return
	}
	idx = slices.IndexFunc(s.projects, func(e *workspaceEntry) bool { return e.id == req.ID })
	if idx < 0 {
		s.mu.Unlock()
		if sampleLocal != nil {
			sampleLocal.close()
		}
		problem(w, http.StatusBadRequest, "That project is no longer in the workspace.")
		return
	}
	removed := s.projects[idx]
	oldLocal, oldPrev, oldOffline, oldSup = removed.local, removed.prev, removed.offlinePreview, removed.runtimeSup
	removed.local, removed.prev, removed.offlinePreview, removed.runtimeSup = nil, nil, nil, nil

	if len(s.projects) == 1 {
		if sampleProj == nil || sampleLocal == nil {
			s.mu.Unlock()
			problem(w, http.StatusConflict, errChanged.Error())
			return
		}
		newEntry = &workspaceEntry{
			id:          s.allocProjectIDLocked(),
			project:     sampleProj,
			isSample:    true,
			fingerprint: sampleProj.Fingerprint(),
			analysis:    sampleProj.Analyze(),
			build:       1,
			inboxGen:    1,
			local:       sampleLocal,
			hostFailed:  newRequestTracker(),
			notes:       []note{},
		}
		s.projects = []*workspaceEntry{newEntry}
		s.activeIdx = 0
		retired = s.active
		s.active = nil
		sampleLocal = nil
	} else {
		removingActive := idx == s.activeIdx
		s.projects = slices.Delete(s.projects, idx, idx+1)
		if idx < s.activeIdx {
			s.activeIdx--
		} else if removingActive {
			if s.activeIdx >= len(s.projects) {
				s.activeIdx = len(s.projects) - 1
			}
			retired = s.active
			s.active = nil
		}
	}
	s.revision++
	s.syncMirrorLocked()
	s.mu.Unlock()

	if sampleLocal != nil {
		sampleLocal.close()
	}
	if newEntry != nil {
		go s.serveEntryEndpoint(newEntry, newEntry.local)
	}
	retired.close()
	closeEntryResources(oldLocal, oldPrev, oldOffline, oldSup)
	s.state(w, r)
}
