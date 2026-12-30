package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	qrcode "github.com/skip2/go-qrcode"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/packet"
	"pocketdeploy/internal/runtime"
)

const (
	maxClientIDLen     = 64
	maxVisitorReceipts = 32
)

// Coordinates are relative to the visible preview, in CSS pixels.
type spot = packet.Spot

type note = packet.Note

type visitor struct {
	seen, posted time.Time
	failed       *requestTracker
	receipts     map[string]string
	receiptOrder []string
}

func (g *visitor) recordReceipt(clientID, digest string) {
	if clientID == "" {
		return
	}
	if g.receipts == nil {
		g.receipts = make(map[string]string)
	}
	if _, exists := g.receipts[clientID]; exists {
		return
	}
	g.receipts[clientID] = digest
	if len(g.receiptOrder) >= maxVisitorReceipts {
		evicted := g.receiptOrder[0]
		delete(g.receipts, evicted)
		copy(g.receiptOrder, g.receiptOrder[1:])
		g.receiptOrder[len(g.receiptOrder)-1] = clientID
		return
	}
	g.receiptOrder = append(g.receiptOrder, clientID)
}

func noteContentDigest(msg string, width, height int, pt *spot, route, category, steps string, includeDiag bool) string {
	payload := struct {
		Message            string `json:"m"`
		Width              int    `json:"w"`
		Height             int    `json:"h"`
		Spot               *spot  `json:"s,omitempty"`
		Route              string `json:"r,omitempty"`
		Category           string `json:"c,omitempty"`
		Steps              string `json:"t,omitempty"`
		IncludeDiagnostics bool   `json:"d"`
	}{
		Message:            msg,
		Width:              width,
		Height:             height,
		Spot:               pt,
		Route:              route,
		Category:           category,
		Steps:              steps,
		IncludeDiagnostics: includeDiag,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type review struct {
	owner        *Server
	shell, site  *endpoint
	link, cookie string
	localOnly    bool
	lanIP        string
	png          []byte
	// Protected by owner.mu, as are the project and feedback inbox.
	guests map[string]*visitor
}

func (v *review) close() {
	if v != nil {
		v.shell.close()
		v.site.close()
	}
}

// A nil network keeps both reviewer origins on this computer.
func (s *Server) start(lan *network) error {
	ip := "127.0.0.1"
	if lan != nil {
		ip = lan.IP
	}
	shell, err := bind(ip, 0)
	if err != nil {
		return errors.New("could not share on that network; check your connection")
	}
	site, err := bind(ip, 0)
	if err != nil {
		shell.close()
		return errors.New("could not open a preview port on this network")
	}
	join := "/join/" + rand.Text()
	v := &review{
		owner: s, shell: shell, site: site, link: shell.url + join, localOnly: lan == nil,
		lanIP: ip, cookie: "pd_" + rand.Text(), guests: make(map[string]*visitor),
	}
	if !v.localOnly {
		v.png, err = qrcode.Encode(v.link, qrcode.Medium, -10)
		if err != nil {
			v.close()
			return errors.New("could not generate your QR code")
		}
	}
	s.mu.Lock()
	if s.closed || s.active != nil {
		s.mu.Unlock()
		v.close()
		return errors.New("end the current review before starting another")
	}
	s.active = v
	s.revision++
	s.mu.Unlock()
	go shell.serve(v.routes(join))
	go site.serve(http.HandlerFunc(v.project))
	return nil
}

func (v *review) routes(join string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+join, v.join)
	mux.Handle("GET /_pd/", v.authorize(http.StripPrefix("/_pd", http.FileServerFS(embedded("guest")))))
	mux.HandleFunc("GET /_pd/state", v.state)
	mux.HandleFunc("GET /_pd/diagnostics", v.diagnostics)
	mux.HandleFunc("POST /_pd/notes", v.feedback)
	return controls(v.shell.url, v.site.url, mux)
}

// The invitation is redeemed for an opaque, per-browser session. Both
// origins are on the selected IP, so root-relative project assets work
// without adding credentials to HTML, asset URLs or JavaScript.
func (v *review) join(w http.ResponseWriter, r *http.Request) {
	s := v.owner
	s.mu.Lock()
	now := time.Now()
	v.visitors(now)
	id := ""
	if c, err := r.Cookie(v.cookie); err == nil && v.guests[c.Value] != nil {
		id = c.Value
	}
	if id == "" {
		if len(v.guests) >= 512 {
			s.mu.Unlock()
			problem(w, http.StatusTooManyRequests, "This preview is full. Try again later.")
			return
		}
		id = rand.Text()
		v.guests[id] = &visitor{seen: now, failed: newRequestTracker(), receipts: make(map[string]string)}
	}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: v.cookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/_pd/", http.StatusSeeOther)
}

// Only count browsers whose guest view has checked in recently.
func (v *review) visitors(now time.Time) int {
	count := 0
	for key, g := range v.guests {
		idle := now.Sub(g.seen)
		if idle > 12*time.Hour {
			delete(v.guests, key)
		} else if idle < 20*time.Second {
			count++
		}
	}
	return count
}

func (v *review) guest(r *http.Request) *visitor {
	c, err := r.Cookie(v.cookie)
	if err != nil || v.owner.active != v {
		return nil
	}
	return v.guests[c.Value]
}

func expired(w http.ResponseWriter) {
	problem(w, http.StatusForbidden, "Scan the current QR code to join this preview.")
}

func (v *review) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.owner.mu.Lock()
		ok := v.guest(r) != nil
		v.owner.mu.Unlock()
		if !ok {
			expired(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (v *review) project(w http.ResponseWriter, r *http.Request) {
	v.owner.mu.Lock()
	g := v.guest(r)
	cur := v.owner.current()
	var (
		p   *bundle.Project
		sup *runtime.Supervisor
	)
	if cur != nil {
		p = cur.project
		sup = cur.runtimeSup
	}
	v.owner.mu.Unlock()
	if g == nil {
		expired(w)
		return
	}
	if p == nil {
		http.NotFound(w, r)
		return
	}
	serveProject(w, r, p, v.shell.url, g.failed, sup, v.site.url)
}

func (v *review) diagnostics(w http.ResponseWriter, r *http.Request) {
	s := v.owner
	s.mu.Lock()
	g := v.guest(r)
	s.mu.Unlock()
	if g == nil {
		expired(w)
		return
	}
	jsonReply(w, http.StatusOK, map[string]any{
		"failedRequests": g.failed.snapshot(),
	})
}

func (v *review) state(w http.ResponseWriter, r *http.Request) {
	s := v.owner
	s.mu.Lock()
	g := v.guest(r)
	if g == nil {
		s.mu.Unlock()
		expired(w)
		return
	}
	g.seen = time.Now()
	cur := s.current()
	name := ""
	var sup *runtime.Supervisor
	if cur != nil {
		name = cur.project.Name
		sup = cur.runtimeSup
	}
	s.mu.Unlock()

	fullStack := sup != nil && sup.Status().State == runtime.StateHealthy
	jsonReply(w, http.StatusOK, map[string]any{
		"name":      name,
		"preview":   v.site.url + "/",
		"fullStack": fullStack,
	})
}

func device(ua string) string {
	for _, label := range []string{"iPad", "iPhone", "Android", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(ua, label) {
			return label
		}
	}
	return "Browser"
}

func validateClientID(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > maxClientIDLen {
		return errors.New("clientId must be 64 characters or fewer")
	}
	hasNonSpace := false
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b < 0x20 || b > 0x7e {
			return errors.New("clientId must contain printable ASCII characters only")
		}
		if b != ' ' {
			hasNonSpace = true
		}
	}
	if !hasNonSpace {
		return errors.New("clientId must not be blank")
	}
	return nil
}

func (v *review) feedback(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Message            string  `json:"message"`
		Width              int     `json:"width"`
		Height             int     `json:"height"`
		Spot               *spot   `json:"spot"`
		Route              string  `json:"route"`
		Category           string  `json:"category"`
		Steps              string  `json:"steps"`
		IncludeDiagnostics bool    `json:"includeDiagnostics"`
		LoadTimeMs         int     `json:"loadTimeMs"`
		PixelRatio         float64 `json:"pixelRatio"`
		ClientID           string  `json:"clientId"`
	}
	if err := readJSON(w, r, &input); err != nil {
		problem(w, http.StatusBadRequest, "Check your note and try again.")
		return
	}
	if err := validateClientID(input.ClientID); err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	input.Message = strings.TrimSpace(input.Message)
	if input.Message == "" || utf8.RuneCountInString(input.Message) > packet.MaxMessageRunes ||
		input.Width < 1 || input.Height < 1 || input.Width > packet.MaxViewport || input.Height > packet.MaxViewport {
		problem(w, http.StatusBadRequest, "Send a note of up to 1,000 characters with the preview open.")
		return
	}
	if pt := input.Spot; pt != nil && (pt.X < 0 || pt.X >= input.Width || pt.Y < 0 || pt.Y >= input.Height) {
		problem(w, http.StatusBadRequest, "Mark a spot inside the preview and try again.")
		return
	}
	route := packet.SanitizeRoute(input.Route)
	category, err := packet.ValidateCategory(input.Category)
	if err != nil {
		problem(w, http.StatusBadRequest, err.Error())
		return
	}
	steps := strings.TrimSpace(input.Steps)
	if utf8.RuneCountInString(steps) > packet.MaxStepsRunes {
		problem(w, http.StatusBadRequest, "Keep reproduction steps under 500 characters.")
		return
	}
	contentDigest := noteContentDigest(input.Message, input.Width, input.Height, input.Spot, route, category, steps, input.IncludeDiagnostics)
	s := v.owner
	s.mu.Lock()
	g := v.guest(r)
	cur := s.current()
	now := time.Now().UTC()
	var prevDigest string
	var hasReceipt bool
	if g != nil && input.ClientID != "" {
		prevDigest, hasReceipt = g.receipts[input.ClientID]
	}
	switch {
	case g == nil:
		s.mu.Unlock()
		expired(w)
		return
	case cur == nil:
		s.mu.Unlock()
		problem(w, http.StatusConflict, "The project is unavailable.")
		return
	case hasReceipt && prevDigest == contentDigest:
		g.seen = now
		s.mu.Unlock()
		jsonReply(w, http.StatusOK, map[string]bool{"ok": true, "duplicate": true})
		return
	case hasReceipt && prevDigest != contentDigest:
		g.seen = now
		s.mu.Unlock()
		problem(w, http.StatusConflict, "You edited this draft after an unconfirmed send. Send the edited version separately so your changes are preserved.")
		return
	case now.Sub(g.posted) < time.Second:
		s.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "Wait a second before sending another note.")
		return
	case len(cur.notes) >= packet.MaxNotes:
		s.mu.Unlock()
		problem(w, http.StatusConflict, "The inbox is full. Ask the host to clear it.")
		return
	}
	var diag *packet.DiagnosticSummary
	if input.IncludeDiagnostics {
		diag, err = packet.SanitizeDiagnostics(&packet.DiagnosticSummary{
			FailedRequests: g.failed.snapshot(),
			LoadTimeMs:     input.LoadTimeMs,
			PixelRatio:     input.PixelRatio,
		})
		if err != nil {
			s.mu.Unlock()
			problem(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	g.posted, g.seen = now, now
	g.recordReceipt(input.ClientID, contentDigest)
	cur.nextID++
	n := note{
		ID: cur.nextID, Build: cur.build, Message: input.Message, Device: device(r.UserAgent()), Created: now,
		Width: input.Width, Height: input.Height, Spot: input.Spot,
		Route: route, Category: category, Steps: steps, Diagnostics: diag,
		OriginName: cur.project.Name, OriginFingerprint: cur.fingerprint, OriginBuild: cur.build,
	}
	cur.notes = append([]note{n}, cur.notes...)
	s.revision++
	s.syncMirrorLocked()
	s.mu.Unlock()
	jsonReply(w, http.StatusOK, map[string]bool{"ok": true})
}
