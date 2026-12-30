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

func serveProject(w http.ResponseWriter, r *http.Request, p *bundle.Project, parent string) {
	// Prevent preview service workers from persisting on a reused local port.
	if r.Header.Get("Service-Worker") != "" {
		http.Error(w, "Service workers are disabled in previews.", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Security-Policy", "frame-ancestors "+parent)
	p.ServeHTTP(w, r)
}

// Server owns one snapshot. Dashboard mutations are serialized separately
// so uploads don't prevent guests from viewing the current project.
type Server struct {
	changes      sync.Mutex
	mu           sync.Mutex
	closed       bool
	version      string
	host         *endpoint
	local        *endpoint
	project      *bundle.Project
	isSample     bool
	revision     int
	build        int
	active       *review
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
	s := &Server{version: version, host: host, listNetworks: networks}
	if err := s.replace(initial, replacement{sample: isSample}); err != nil {
		host.close()
		return nil, err
	}
	return s, nil
}

func (s *Server) URL() string { return s.host.url + "/" }

func (s *Server) Serve() error { return s.host.serve(s.dashboard()) }

func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	local, active := s.local, s.active
	s.active = nil
	s.mu.Unlock()
	s.host.close()
	local.close()
	active.close()
}

type replacement struct {
	sample, keep bool
	revision     string
}

var errChanged = errors.New("the review changed while you were deciding. Check the latest feedback and try again")

// Called with mu held at the point of deletion, not before reading the upload.
func (s *Server) changed(revision string) bool {
	return revision != "" && revision != strconv.Itoa(s.revision)
}

// Never carry a live invitation over to files the host hasn't shared.
func (s *Server) replace(p *bundle.Project, opts replacement) error {
	if opts.keep {
		s.mu.Lock()
		current := s.project
		s.mu.Unlock()
		// File maps are immutable. Compare outside the lock so a large site
		// doesn't block a reviewer sending a note.
		if maps.EqualFunc(current.Files, p.Files, bytes.Equal) {
			return errors.New("these files match the current build. Rebuild your site and choose the updated output")
		}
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
	old, active := s.local, s.active
	if opts.keep {
		p.SPA = s.project.SPA
		s.build++
	} else {
		s.notes = []note{}
		s.build = 1
	}
	s.local, s.project, s.isSample = local, p, opts.sample
	s.active = nil
	s.revision++
	s.mu.Unlock()
	go local.serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		current := s.project
		ok := local == s.local
		s.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		serveProject(w, r, current, s.host.url)
	}))
	if old != nil {
		old.close()
	}
	active.close()
	return nil
}
