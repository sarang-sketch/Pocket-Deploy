package web

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	qrcode "github.com/skip2/go-qrcode"
)

// Coordinates are relative to the visible preview, in CSS pixels.
type spot struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type note struct {
	ID       int       `json:"id"`
	Build    int       `json:"build"`
	Resolved bool      `json:"resolved"`
	Message  string    `json:"message"`
	Width    int       `json:"width"`
	Height   int       `json:"height"`
	Spot     *spot     `json:"spot,omitempty"`
	Device   string    `json:"device"`
	Created  time.Time `json:"created"`
}

type visitor struct {
	seen, posted time.Time
}

type review struct {
	owner        *Server
	shell, site  *endpoint
	link, cookie string
	localOnly    bool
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
		cookie: "pd_" + rand.Text(), guests: make(map[string]*visitor),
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
		v.guests[id] = &visitor{seen: now}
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
	ok := v.guest(r) != nil
	p := v.owner.project
	v.owner.mu.Unlock()
	if !ok {
		expired(w)
		return
	}
	serveProject(w, r, p, v.shell.url)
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
	name := s.project.Name
	s.mu.Unlock()
	jsonReply(w, http.StatusOK, map[string]string{"name": name, "preview": v.site.url + "/"})
}

func device(ua string) string {
	for _, label := range []string{"iPad", "iPhone", "Android", "Windows", "Macintosh", "Linux"} {
		if strings.Contains(ua, label) {
			return label
		}
	}
	return "Browser"
}

func (v *review) feedback(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Message string `json:"message"`
		Width   int    `json:"width"`
		Height  int    `json:"height"`
		Spot    *spot  `json:"spot"`
	}
	if err := readJSON(w, r, &input); err != nil {
		problem(w, http.StatusBadRequest, "Check your note and try again.")
		return
	}
	input.Message = strings.TrimSpace(input.Message)
	if input.Message == "" || utf8.RuneCountInString(input.Message) > 1000 ||
		input.Width < 1 || input.Height < 1 || input.Width > 16384 || input.Height > 16384 {
		problem(w, http.StatusBadRequest, "Send a note of up to 1,000 characters with the preview open.")
		return
	}
	if pt := input.Spot; pt != nil && (pt.X < 0 || pt.X >= input.Width || pt.Y < 0 || pt.Y >= input.Height) {
		problem(w, http.StatusBadRequest, "Mark a spot inside the preview and try again.")
		return
	}
	s := v.owner
	s.mu.Lock()
	g := v.guest(r)
	now := time.Now().UTC()
	switch {
	case g == nil:
		s.mu.Unlock()
		expired(w)
		return
	case now.Sub(g.posted) < time.Second:
		s.mu.Unlock()
		problem(w, http.StatusTooManyRequests, "Wait a second before sending another note.")
		return
	case len(s.notes) >= 200:
		s.mu.Unlock()
		problem(w, http.StatusConflict, "The inbox is full. Ask the host to clear it.")
		return
	}
	g.posted, g.seen = now, now
	s.nextID++
	n := note{
		ID: s.nextID, Build: s.build, Message: input.Message, Device: device(r.UserAgent()), Created: now,
		Width: input.Width, Height: input.Height, Spot: input.Spot,
	}
	s.notes = append([]note{n}, s.notes...)
	s.revision++
	s.mu.Unlock()
	jsonReply(w, http.StatusOK, map[string]bool{"ok": true})
}
