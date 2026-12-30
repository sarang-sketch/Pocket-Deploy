// Package packet defines the portable, versioned .pocketreview file format,
// validation rules, privacy sanitization, and project fingerprint verification.
package packet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"pocketdeploy/internal/bundle"
)

const (
	SchemaVersion     = "pocketreview/v1"
	FormatVersion     = 1
	Extension         = ".pocketreview"
	MaxPacketBytes    = 8 << 20 // 8 MiB
	MaxNotes          = 200
	MaxMessageRunes   = 1000
	MaxStepsRunes     = 500
	MaxRouteRunes     = 200
	MaxFailedRequests = 30
	MaxViewport       = 16384

	maxNameRunes   = 255
	maxDeviceRunes = 64
	maxLoadTimeMs  = 600000 // 10 minutes
	maxPixelRatio  = 16.0
)

var fingerprintPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Spot holds marked coordinates relative to the visible preview, in CSS pixels.
type Spot struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// FailedRequest summarizes a failed local asset request without query strings or fragments.
type FailedRequest struct {
	Path   string `json:"path"`
	Status int    `json:"status"`
	Count  int    `json:"count"`
}

// DiagnosticSummary holds optional, privacy-safe client diagnostics for a note.
type DiagnosticSummary struct {
	FailedRequests []FailedRequest `json:"failedRequests,omitempty"`
	LoadTimeMs     int             `json:"loadTimeMs,omitempty"`
	PixelRatio     float64         `json:"pixelRatio,omitempty"`
}

// Note is a single reviewer note stored inside a review packet.
type Note struct {
	ID                int                `json:"id"`
	Build             int                `json:"build"`
	Resolved          bool               `json:"resolved"`
	Message           string             `json:"message"`
	Width             int                `json:"width"`
	Height            int                `json:"height"`
	Spot              *Spot              `json:"spot,omitempty"`
	Device            string             `json:"device"`
	Created           time.Time          `json:"created"`
	Route             string             `json:"route,omitempty"`
	Category          string             `json:"category,omitempty"`
	Steps             string             `json:"steps,omitempty"`
	Diagnostics       *DiagnosticSummary `json:"diagnostics,omitempty"`
	OriginName        string             `json:"originName,omitempty"`
	OriginFingerprint string             `json:"originFingerprint,omitempty"`
	OriginBuild       int                `json:"originBuild,omitempty"`
}

// OriginMeta identifies the reviewed snapshot where feedback originally came from,
// stored separately from Project when a packet is attached or merged onto another build.
type OriginMeta struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Build       int       `json:"build"`
	SavedAt     time.Time `json:"savedAt,omitempty"`
}

// ProjectMeta describes the built website snapshot a packet was saved against.
// It never includes site source bytes, invitation URLs, cookies, or credentials.
type ProjectMeta struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Build       int       `json:"build"`
	Files       int       `json:"files"`
	Bytes       int64     `json:"bytes"`
	SPA         bool      `json:"spa"`
	SavedAt     time.Time `json:"savedAt"`
}

// Packet is a versioned, portable .pocketreview artifact.
type Packet struct {
	Schema     string       `json:"schema"`
	Version    int          `json:"version"`
	AppVersion string       `json:"appVersion,omitempty"`
	Project    ProjectMeta  `json:"project"`
	Source     *OriginMeta  `json:"source,omitempty"`
	Sources    []OriginMeta `json:"sources,omitempty"`
	Notes      []Note       `json:"notes"`
}

// VerifyResult describes whether a packet's content fingerprint matches a loaded project.
type VerifyResult struct {
	Status             string       `json:"status"`
	Matched            bool         `json:"matched"`
	PacketFingerprint  string       `json:"packetFingerprint"`
	CurrentFingerprint string       `json:"currentFingerprint"`
	PacketName         string       `json:"packetName"`
	CurrentName        string       `json:"currentName"`
	PacketBuild        int          `json:"packetBuild"`
	SourceName         string       `json:"sourceName,omitempty"`
	SourceFingerprint  string       `json:"sourceFingerprint,omitempty"`
	SourceBuild        int          `json:"sourceBuild,omitempty"`
	Sources            []OriginMeta `json:"sources,omitempty"`
	OriginDiffers      bool         `json:"originDiffers,omitempty"`
	FileMatchOnly      bool         `json:"fileMatchOnly,omitempty"`
	TotalNotes         int          `json:"totalNotes"`
	OpenNotes          int          `json:"openNotes"`
	Message            string       `json:"message"`
}

// ReportOptions configures Markdown report rendering for a review packet.
type ReportOptions struct {
	Verification *VerifyResult
	CurrentBuild int
	CurrentName  string
}

// SanitizeRoute strips origin, credentials, query strings, fragments, and control
// characters from raw, returning a cleaned root-relative path capped at MaxRouteRunes.
func SanitizeRoute(raw string) string {
	s := strings.TrimSpace(stripControl(raw))
	if s == "" {
		return ""
	}
	if isAbsoluteURL(s) {
		noQuery := cutQueryFragment(s)
		if u, err := url.Parse(noQuery); err == nil && u.Scheme != "" {
			if u.Path == "" {
				s = "/"
			} else {
				s = u.Path
			}
		} else if idx := strings.Index(noQuery, "://"); idx >= 0 {
			rest := noQuery[idx+3:]
			if slash := strings.IndexAny(rest, `/\`); slash >= 0 {
				s = rest[slash:]
			} else {
				s = "/"
			}
		}
	}
	// Strip again after URL parsing so percent-encoded %3F/%23 never reintroduce ? or #.
	s = strings.TrimSpace(cutQueryFragment(s))
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	cleaned := path.Clean(s)
	if cleaned == "" || cleaned == "." {
		return ""
	}
	return truncateRunes(cleaned, MaxRouteRunes)
}

// ValidateCategory normalizes cat to lowercase and checks it against the supported set.
func ValidateCategory(cat string) (string, error) {
	c := strings.ToLower(strings.TrimSpace(cat))
	switch c {
	case "", "visual", "interaction", "content", "performance":
		return c, nil
	default:
		return "", fmt.Errorf("invalid category %q: choose visual, interaction, content, performance, or leave empty", cat)
	}
}

// SanitizeDiagnostics validates and deduplicates client diagnostics, stripping query
// strings and fragments from paths and returning nil when all fields are empty.
func SanitizeDiagnostics(d *DiagnosticSummary) (*DiagnosticSummary, error) {
	if d == nil {
		return nil, nil
	}
	if d.LoadTimeMs < 0 || d.LoadTimeMs > maxLoadTimeMs {
		return nil, fmt.Errorf("loadTimeMs must be between 0 and %d", maxLoadTimeMs)
	}
	if math.IsNaN(d.PixelRatio) || math.IsInf(d.PixelRatio, 0) || d.PixelRatio < 0 || d.PixelRatio > maxPixelRatio {
		return nil, fmt.Errorf("pixelRatio must be between 0 and %g", maxPixelRatio)
	}
	pixelRatio := d.PixelRatio
	if pixelRatio == 0 {
		// Normalize -0.0 to +0.0 for deterministic JSON output.
		pixelRatio = 0
	}

	type reqKey struct {
		path   string
		status int
	}
	merged := make(map[reqKey]int, len(d.FailedRequests))
	for i, fr := range d.FailedRequests {
		cleanPath := SanitizeRoute(fr.Path)
		if cleanPath == "" {
			continue
		}
		if fr.Status < 100 || fr.Status > 599 {
			return nil, fmt.Errorf("failedRequests[%d].status must be between 100 and 599", i)
		}
		if fr.Count < 1 {
			return nil, fmt.Errorf("failedRequests[%d].count must be at least 1", i)
		}
		key := reqKey{path: cleanPath, status: fr.Status}
		if merged[key] > math.MaxInt-fr.Count {
			return nil, fmt.Errorf("failedRequests[%d].count overflows", i)
		}
		merged[key] += fr.Count
	}

	var reqs []FailedRequest
	if len(merged) > 0 {
		reqs = make([]FailedRequest, 0, len(merged))
		for k, count := range merged {
			reqs = append(reqs, FailedRequest{
				Path:   k.path,
				Status: k.status,
				Count:  count,
			})
		}
		sort.Slice(reqs, func(i, j int) bool {
			if reqs[i].Path != reqs[j].Path {
				return reqs[i].Path < reqs[j].Path
			}
			return reqs[i].Status < reqs[j].Status
		})
		if len(reqs) > MaxFailedRequests {
			reqs = reqs[:MaxFailedRequests]
		}
	}

	if len(reqs) == 0 && d.LoadTimeMs == 0 && pixelRatio == 0 {
		return nil, nil
	}
	return &DiagnosticSummary{
		FailedRequests: reqs,
		LoadTimeMs:     d.LoadTimeMs,
		PixelRatio:     pixelRatio,
	}, nil
}

// New builds a deep-copied Packet for the given project snapshot and notes.
// Only project metadata and its content fingerprint are recorded; site bytes,
// invitation URLs, cookies, and credentials are never included.
func New(appVersion string, proj *bundle.Project, build int, notes []Note) *Packet {
	meta := ProjectMeta{
		Build:   build,
		SavedAt: time.Now().UTC(),
	}
	if proj != nil {
		meta.Name = proj.Name
		meta.Fingerprint = proj.Fingerprint()
		meta.Files = len(proj.Files)
		meta.Bytes = proj.Size
		meta.SPA = proj.SPA
	}
	copied := make([]Note, len(notes))
	for i, n := range notes {
		cp := Note{
			ID:                n.ID,
			Build:             n.Build,
			Resolved:          n.Resolved,
			Message:           n.Message,
			Width:             n.Width,
			Height:            n.Height,
			Device:            n.Device,
			Created:           n.Created,
			Route:             SanitizeRoute(n.Route),
			Category:          n.Category,
			Steps:             n.Steps,
			OriginName:        n.OriginName,
			OriginFingerprint: n.OriginFingerprint,
			OriginBuild:       n.OriginBuild,
		}
		if !cp.Created.IsZero() {
			cp.Created = cp.Created.UTC()
		}
		if cat, err := ValidateCategory(n.Category); err == nil {
			cp.Category = cat
		}
		if n.Spot != nil {
			sp := *n.Spot
			cp.Spot = &sp
		}
		if n.Diagnostics != nil {
			if clean, err := SanitizeDiagnostics(n.Diagnostics); err == nil {
				cp.Diagnostics = clean
			} else {
				cp.Diagnostics = cloneDiagnostics(n.Diagnostics)
			}
		}
		copied[i] = cp
	}
	return &Packet{
		Schema:     SchemaVersion,
		Version:    FormatVersion,
		AppVersion: appVersion,
		Project:    meta,
		Notes:      copied,
	}
}

// Validate checks that p conforms to the pocketreview/v1 schema and privacy invariants.
func Validate(p *Packet) error {
	if p == nil {
		return errors.New("review packet is missing")
	}
	if p.Schema != SchemaVersion {
		return fmt.Errorf("unsupported packet schema %q: expected %q", p.Schema, SchemaVersion)
	}
	if p.Version != FormatVersion {
		return fmt.Errorf("unsupported packet version %d: expected %d", p.Version, FormatVersion)
	}
	if strings.TrimSpace(p.Project.Name) == "" {
		return errors.New("project name is required")
	}
	if utf8.RuneCountInString(p.Project.Name) > maxNameRunes {
		return fmt.Errorf("project name must be %d characters or fewer", maxNameRunes)
	}
	if hasControlChar(p.Project.Name) {
		return errors.New("project name must not contain control characters")
	}
	if !fingerprintPattern.MatchString(p.Project.Fingerprint) {
		return fmt.Errorf("project fingerprint %q must match sha256:<64 lowercase hex>", p.Project.Fingerprint)
	}
	if p.Project.Build < 1 {
		return errors.New("project build must be at least 1")
	}
	if p.Project.Files < 0 {
		return errors.New("project file count must not be negative")
	}
	if p.Project.Bytes < 0 {
		return errors.New("project byte size must not be negative")
	}
	if len(p.Notes) > MaxNotes {
		return fmt.Errorf("packet contains %d notes; maximum is %d", len(p.Notes), MaxNotes)
	}
	if p.Source != nil {
		if err := validateOriginMeta("source", *p.Source); err != nil {
			return err
		}
	}
	for i, src := range p.Sources {
		if err := validateOriginMeta(fmt.Sprintf("sources[%d]", i), src); err != nil {
			return err
		}
	}

	seen := make(map[int]struct{}, len(p.Notes))
	for i, n := range p.Notes {
		if n.ID <= 0 {
			return fmt.Errorf("notes[%d].id must be a positive integer", i)
		}
		if _, dup := seen[n.ID]; dup {
			return fmt.Errorf("duplicate note id %d", n.ID)
		}
		seen[n.ID] = struct{}{}
		if n.Build < 1 {
			return fmt.Errorf("notes[%d].build must be at least 1", i)
		}
		if n.OriginBuild < 0 {
			return fmt.Errorf("notes[%d].originBuild must not be negative", i)
		}
		if n.OriginName != "" && (utf8.RuneCountInString(n.OriginName) > maxNameRunes || hasControlChar(n.OriginName)) {
			return fmt.Errorf("notes[%d].originName is invalid", i)
		}
		if n.OriginFingerprint != "" {
			if !fingerprintPattern.MatchString(n.OriginFingerprint) {
				return fmt.Errorf("notes[%d].originFingerprint %q must match sha256:<64 lowercase hex>", i, n.OriginFingerprint)
			}
			if n.OriginBuild < 1 {
				return fmt.Errorf("notes[%d].originBuild must be at least 1 when originFingerprint is set", i)
			}
		}
		msg := strings.TrimSpace(n.Message)
		if msg == "" || utf8.RuneCountInString(msg) > MaxMessageRunes {
			return fmt.Errorf("notes[%d].message must be between 1 and %d characters", i, MaxMessageRunes)
		}
		if n.Width < 1 || n.Width > MaxViewport || n.Height < 1 || n.Height > MaxViewport {
			return fmt.Errorf("notes[%d] viewport must be between 1 and %d pixels", i, MaxViewport)
		}
		if n.Spot != nil {
			if n.Spot.X < 0 || n.Spot.X >= n.Width || n.Spot.Y < 0 || n.Spot.Y >= n.Height {
				return fmt.Errorf("notes[%d].spot (%d, %d) is outside viewport %dx%d", i, n.Spot.X, n.Spot.Y, n.Width, n.Height)
			}
		}
		if strings.TrimSpace(n.Device) == "" || utf8.RuneCountInString(n.Device) > maxDeviceRunes {
			return fmt.Errorf("notes[%d].device must be between 1 and %d characters", i, maxDeviceRunes)
		}
		if hasControlChar(n.Device) {
			return fmt.Errorf("notes[%d].device must not contain control characters", i)
		}
		if _, err := ValidateCategory(n.Category); err != nil {
			return fmt.Errorf("notes[%d]: %w", i, err)
		}
		if utf8.RuneCountInString(n.Steps) > MaxStepsRunes {
			return fmt.Errorf("notes[%d].steps must be %d characters or fewer", i, MaxStepsRunes)
		}
		if utf8.RuneCountInString(n.Route) > MaxRouteRunes {
			return fmt.Errorf("notes[%d].route must be %d characters or fewer", i, MaxRouteRunes)
		}
		if strings.ContainsAny(n.Route, "?#") {
			return fmt.Errorf("notes[%d].route must not contain query strings or fragments", i)
		}
		if hasControlChar(n.Route) {
			return fmt.Errorf("notes[%d].route must not contain control characters", i)
		}
		if err := validateDiagnostics(i, n.Diagnostics); err != nil {
			return err
		}
	}
	return nil
}

func encodePacket(p *Packet, indent bool) ([]byte, error) {
	if err := Validate(p); err != nil {
		return nil, err
	}
	normalized := *p
	if normalized.Notes == nil {
		normalized.Notes = []Note{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(&normalized); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func packetSizeLimitError(limit int) error {
	if limit >= 1<<20 && limit%(1<<20) == 0 {
		return fmt.Errorf("review packet exceeds %d bytes (%d MiB)", limit, limit>>20)
	}
	return fmt.Errorf("review packet exceeds %d bytes", limit)
}

// CompactMarshal validates p and encodes it as deterministic, single-line JSON
// with a trailing newline, failing if the encoded output exceeds MaxPacketBytes.
func CompactMarshal(p *Packet) ([]byte, error) {
	return compactMarshalWithLimit(p, MaxPacketBytes)
}

func compactMarshalWithLimit(p *Packet, limit int) ([]byte, error) {
	data, err := encodePacket(p, false)
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, packetSizeLimitError(limit)
	}
	return data, nil
}

// Marshal validates p and encodes it as deterministic, indented JSON with a trailing newline.
// If the pretty-printed payload exceeds MaxPacketBytes, Marshal falls back to CompactMarshal
// so any valid packet that fits within MaxPacketBytes remains reopenable.
func Marshal(p *Packet) ([]byte, error) {
	return marshalWithLimit(p, MaxPacketBytes)
}

func marshalWithLimit(p *Packet, limit int) ([]byte, error) {
	data, err := encodePacket(p, true)
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return compactMarshalWithLimit(p, limit)
	}
	return data, nil
}

// Parse strictly decodes and validates a .pocketreview JSON payload, rejecting
// unknown fields, null roots, trailing tokens, empty input, and oversized packets.
func Parse(data []byte) (*Packet, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("review packet is empty")
	}
	if len(data) > MaxPacketBytes {
		return nil, packetSizeLimitError(MaxPacketBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	var p *Packet
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("cannot read review packet: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("cannot read review packet: unexpected trailing content")
	}
	if p == nil {
		return nil, errors.New("cannot read review packet: expected a JSON object, not null")
	}
	if err := Validate(p); err != nil {
		return nil, err
	}
	if p.Notes == nil {
		p.Notes = []Note{}
	}
	return p, nil
}

func validateOriginMeta(field string, o OriginMeta) error {
	if strings.TrimSpace(o.Name) == "" {
		return fmt.Errorf("%s name is required", field)
	}
	if utf8.RuneCountInString(o.Name) > maxNameRunes || hasControlChar(o.Name) {
		return fmt.Errorf("%s name is invalid", field)
	}
	if !fingerprintPattern.MatchString(o.Fingerprint) {
		return fmt.Errorf("%s fingerprint %q must match sha256:<64 lowercase hex>", field, o.Fingerprint)
	}
	if o.Build < 1 {
		return fmt.Errorf("%s build must be at least 1", field)
	}
	return nil
}

// Origins returns distinct review origin identities recorded on p in order of appearance.
func Origins(p *Packet) []OriginMeta {
	if p == nil {
		return nil
	}
	type originKey struct {
		fp    string
		build int
	}
	seen := make(map[originKey]int)
	var out []OriginMeta
	add := func(o OriginMeta) {
		if o.Fingerprint == "" || o.Build < 1 {
			return
		}
		if o.Name == "" {
			o.Name = p.Project.Name
		}
		k := originKey{fp: o.Fingerprint, build: o.Build}
		if idx, exists := seen[k]; exists {
			if out[idx].SavedAt.IsZero() && !o.SavedAt.IsZero() {
				out[idx].SavedAt = o.SavedAt
			}
			return
		}
		seen[k] = len(out)
		out = append(out, o)
	}
	if p.Source != nil {
		add(*p.Source)
	}
	for _, s := range p.Sources {
		add(s)
	}
	for _, n := range p.Notes {
		if n.OriginFingerprint != "" {
			b := n.OriginBuild
			if b < 1 {
				b = n.Build
			}
			add(OriginMeta{Name: n.OriginName, Fingerprint: n.OriginFingerprint, Build: b})
		}
	}
	return out
}

// Verify compares a packet's saved content fingerprint against the loaded project.
func Verify(p *Packet, proj *bundle.Project) VerifyResult {
	res := VerifyResult{}
	if p != nil {
		res.PacketFingerprint = p.Project.Fingerprint
		res.PacketName = p.Project.Name
		res.PacketBuild = p.Project.Build
		res.TotalNotes = len(p.Notes)
		for _, n := range p.Notes {
			if !n.Resolved {
				res.OpenNotes++
			}
		}
		origins := Origins(p)
		if p.Source != nil || len(p.Sources) > 0 {
			res.Sources = origins
		}
		if p.Source != nil {
			res.SourceName = p.Source.Name
			res.SourceFingerprint = p.Source.Fingerprint
			res.SourceBuild = p.Source.Build
		} else if len(p.Sources) > 0 && len(origins) > 0 {
			res.SourceName = origins[0].Name
			res.SourceFingerprint = origins[0].Fingerprint
			res.SourceBuild = origins[0].Build
		}
	}
	if proj != nil {
		res.CurrentFingerprint = proj.Fingerprint()
		res.CurrentName = proj.Name
	}

	originDiffers := false
	if p != nil && (p.Source != nil || len(p.Sources) > 0) {
		for _, o := range res.Sources {
			if o.Fingerprint != "" && res.CurrentFingerprint != "" && o.Fingerprint != res.CurrentFingerprint {
				originDiffers = true
				break
			}
		}
		if res.SourceFingerprint != "" && res.CurrentFingerprint != "" && res.SourceFingerprint != res.CurrentFingerprint {
			originDiffers = true
		}
	}
	res.OriginDiffers = originDiffers

	if res.PacketFingerprint != "" && res.CurrentFingerprint != "" && res.PacketFingerprint == res.CurrentFingerprint {
		res.Status = "match"
		res.Matched = true
		res.FileMatchOnly = true
		if res.OriginDiffers && res.SourceFingerprint != "" {
			res.Message = fmt.Sprintf(
				"Matches %q (%s) at build %d, but carries feedback originally reviewed on %q (build %d, %s) with %d open of %d %s. Snapshot match does not confirm fixes visually or functionally — verify manually.",
				res.CurrentName, shortFingerprint(res.CurrentFingerprint), res.PacketBuild,
				res.SourceName, res.SourceBuild, shortFingerprint(res.SourceFingerprint),
				res.OpenNotes, res.TotalNotes, pluralNote(res.TotalNotes),
			)
		} else {
			res.Message = fmt.Sprintf(
				"Matches %q (%s). Saved from build %d with %d open of %d %s. File match confirms snapshot identity; verify resolved fixes manually.",
				res.CurrentName, shortFingerprint(res.CurrentFingerprint),
				res.PacketBuild, res.OpenNotes, res.TotalNotes, pluralNote(res.TotalNotes),
			)
		}
		return res
	}

	res.Status = "mismatch"
	res.Matched = false
	if res.OriginDiffers && res.SourceFingerprint != "" && res.SourceFingerprint != res.PacketFingerprint {
		res.Message = fmt.Sprintf(
			"Does not match %q. Packet target is %q (build %d, %s) carrying original feedback from %q (build %d, %s), while loaded project is %s. Open the matching build, or explicitly attach these notes.",
			res.CurrentName, res.PacketName, res.PacketBuild, shortFingerprint(res.PacketFingerprint),
			res.SourceName, res.SourceBuild, shortFingerprint(res.SourceFingerprint),
			shortFingerprint(res.CurrentFingerprint),
		)
	} else {
		res.Message = fmt.Sprintf(
			"Does not match %q. Packet %q (build %d) expects %s, but the loaded project is %s. Open the matching build, or explicitly attach these notes as an updated build.",
			res.CurrentName, res.PacketName, res.PacketBuild,
			shortFingerprint(res.PacketFingerprint), shortFingerprint(res.CurrentFingerprint),
		)
	}
	return res
}

func validateDiagnostics(noteIdx int, d *DiagnosticSummary) error {
	if d == nil {
		return nil
	}
	if d.LoadTimeMs < 0 || d.LoadTimeMs > maxLoadTimeMs {
		return fmt.Errorf("notes[%d].diagnostics.loadTimeMs must be between 0 and %d", noteIdx, maxLoadTimeMs)
	}
	if math.IsNaN(d.PixelRatio) || math.IsInf(d.PixelRatio, 0) || d.PixelRatio < 0 || d.PixelRatio > maxPixelRatio {
		return fmt.Errorf("notes[%d].diagnostics.pixelRatio must be between 0 and %g", noteIdx, maxPixelRatio)
	}
	if len(d.FailedRequests) > MaxFailedRequests {
		return fmt.Errorf("notes[%d].diagnostics.failedRequests contains %d entries; maximum is %d", noteIdx, len(d.FailedRequests), MaxFailedRequests)
	}
	for j, fr := range d.FailedRequests {
		if strings.TrimSpace(fr.Path) == "" {
			return fmt.Errorf("notes[%d].diagnostics.failedRequests[%d].path is required", noteIdx, j)
		}
		if utf8.RuneCountInString(fr.Path) > MaxRouteRunes {
			return fmt.Errorf("notes[%d].diagnostics.failedRequests[%d].path must be %d characters or fewer", noteIdx, j, MaxRouteRunes)
		}
		if strings.ContainsAny(fr.Path, "?#") {
			return fmt.Errorf("notes[%d].diagnostics.failedRequests[%d].path must not contain query strings or fragments", noteIdx, j)
		}
		if hasControlChar(fr.Path) {
			return fmt.Errorf("notes[%d].diagnostics.failedRequests[%d].path must not contain control characters", noteIdx, j)
		}
		if fr.Status < 100 || fr.Status > 599 {
			return fmt.Errorf("notes[%d].diagnostics.failedRequests[%d].status must be between 100 and 599", noteIdx, j)
		}
		if fr.Count < 1 {
			return fmt.Errorf("notes[%d].diagnostics.failedRequests[%d].count must be at least 1", noteIdx, j)
		}
	}
	return nil
}

func cloneDiagnostics(d *DiagnosticSummary) *DiagnosticSummary {
	cp := &DiagnosticSummary{
		LoadTimeMs: d.LoadTimeMs,
		PixelRatio: d.PixelRatio,
	}
	if d.FailedRequests != nil {
		cp.FailedRequests = make([]FailedRequest, len(d.FailedRequests))
		copy(cp.FailedRequests, d.FailedRequests)
	}
	return cp
}

func isAbsoluteURL(s string) bool {
	idx := strings.Index(s, "://")
	if idx <= 0 {
		return false
	}
	if cut := strings.IndexAny(s, "/?#"); cut >= 0 && cut < idx {
		return false
	}
	scheme := s[:idx]
	for i := 0; i < len(scheme); i++ {
		c := scheme[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isLetter {
				return false
			}
		} else if !isLetter && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func cutQueryFragment(s string) string {
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		return s[:i]
	}
	return s
}

func stripControl(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func shortFingerprint(fp string) string {
	const prefix = "sha256:"
	if strings.HasPrefix(fp, prefix) && len(fp) > len(prefix)+12 {
		return fp[:len(prefix)+12]
	}
	if fp == "" {
		return "missing"
	}
	return fp
}

func pluralNote(n int) string {
	if n == 1 {
		return "note"
	}
	return "notes"
}
