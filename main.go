// PocketDeploy previews a static site locally and lets the host invite
// reviewers on a trusted network.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/manifest"
	"pocketdeploy/internal/mcp"
	"pocketdeploy/internal/packet"
	"pocketdeploy/internal/web"
)

var version = "dev"

const maxWorkspaceProjects = 12

const help = `PocketDeploy — preview, package, review, and run web apps locally.

Usage:
  pocketdeploy [options] [path1 path2 ...]
  pocketdeploy check [--strict] [--json] PATH
  pocketdeploy pack [--strict] [--json] -o site.zip PATH
  pocketdeploy bundle-html [--strict] [--portable-data] [--report report.json] [--json] -o app.html PATH
  pocketdeploy review verify --packet file.pocketreview [--json] PATH
  pocketdeploy review report --packet file.pocketreview [--site PATH] [--json] -o report.md
  pocketdeploy manifest check [--lan-ip IP] [--json] PATH
  pocketdeploy run [--trust] [--allow-unconfigured-auth] [--port 0] [--no-open] [DIR | pocketdeploy.json]
  pocketdeploy data merge --local a.json --incoming b.json [-o merged.json] [--fail-on-conflict] [--json]
  pocketdeploy mcp
  pocketdeploy --version

Run with no project to try Weekend vote. Pass up to 12 paths to open a
multi-project workspace. Opening a single directory with pocketdeploy.json
loads its frontend with a Full-Stack Runtime approval gate; nothing runs
automatically. Sharing is off until you start it in the dashboard.
Use --strict with check, pack or bundle-html to fail on warnings.
Output-writing commands never overwrite an existing file.

Options:`

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "PocketDeploy:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "check":
			return check(args[1:])
		case "pack":
			return pack(args[1:])
		case "bundle-html":
			return bundleHTML(args[1:])
		case "review":
			return reviewCmd(args[1:])
		case "manifest":
			return manifestCmd(args[1:])
		case "run":
			return runAppCmd(args[1:])
		case "data":
			return dataCmd(args[1:])
		case "mcp":
			return mcpCmd(args[1:])
		}
	}
	options := flag.NewFlagSet("pocketdeploy", flag.ContinueOnError)
	port := options.Int("port", 0, "Dashboard port (default: choose an available port)")
	noOpen := options.Bool("no-open", false, "Print the dashboard URL without opening a browser")
	spa := options.Bool("spa", false, "Use index.html for client-side routes in your project")
	packetPath := options.String("packet", "", "Reopen a saved .pocketreview packet")
	allowMismatch := options.Bool("allow-mismatch", false, "Allow --packet when the loaded project fingerprint differs")
	showVersion := options.Bool("version", false, "Print the version and exit")
	options.Usage = func() {
		fmt.Fprintln(options.Output(), help)
		options.PrintDefaults()
	}
	if err := options.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Println("PocketDeploy", version)
		return nil
	}
	if *allowMismatch && *packetPath == "" {
		return errors.New("--allow-mismatch requires --packet")
	}
	nArgs := options.NArg()
	if nArgs > maxWorkspaceProjects {
		return fmt.Errorf("specify at most %d project paths after the options; see --help", maxWorkspaceProjects)
	}
	if *spa && nArgs == 0 {
		return errors.New("specify one project path after the options; see --help")
	}
	if nArgs > 1 && *spa {
		return errors.New("--spa cannot be combined with multiple project paths")
	}
	if nArgs > 1 && *packetPath != "" {
		return errors.New("--packet cannot be combined with multiple project paths")
	}
	var pkt *packet.Packet
	if *packetPath != "" {
		var err error
		pkt, err = readPacketFile(*packetPath)
		if err != nil {
			return err
		}
	}

	var (
		initial     *bundle.Project
		extra       []*bundle.Project
		attachedMan *manifest.Manifest
		attachedDir string
	)
	if nArgs == 1 {
		target := options.Arg(0)
		if !*spa && isDirWithManifest(target) {
			m, projDir, err := manifest.Load(target)
			if err != nil {
				return err
			}
			report := manifest.Validate(m, projDir)
			if !report.Valid {
				printManifestIssues(os.Stderr, report)
				return errors.New("manifest validation failed; fix the issues above")
			}
			p, err := loadManifestFrontend(m, projDir)
			if err != nil {
				return err
			}
			initial = p
			attachedMan = m
			attachedDir = projDir
		} else {
			p, err := bundle.FromPath(target)
			if err != nil {
				return err
			}
			p.SPA = *spa
			initial = p
		}
	} else if nArgs > 1 {
		projects := make([]*bundle.Project, 0, nArgs)
		for i := 0; i < nArgs; i++ {
			p, err := bundle.FromPath(options.Arg(i))
			if err != nil {
				return err
			}
			projects = append(projects, p)
		}
		initial = projects[0]
		extra = projects[1:]
	}

	s, err := web.New(version, *port, initial)
	if err != nil {
		return err
	}
	defer s.Close()

	if attachedMan != nil {
		if err := s.AttachManifest(attachedMan, attachedDir, false, nil); err != nil {
			return err
		}
		if attachedMan.Backend != nil {
			fmt.Println("Manifest detected: backend NOT started yet. Approve and start it in the dashboard, or use `pocketdeploy run --trust`.")
		}
	}
	if len(extra) > 0 {
		for _, p := range extra {
			if _, err := s.AddProject(p); err != nil {
				return err
			}
		}
		fmt.Printf("Workspace loaded: %s\n", count(int64(1+len(extra)), "project"))
	}
	if pkt != nil {
		var overrideSPA *bool
		if *spa {
			v := true
			overrideSPA = &v
		}
		res, err := s.LoadPacketWithOptions(pkt, web.PacketLoadOptions{
			AllowMismatch: *allowMismatch,
			OverrideSPA:   overrideSPA,
		})
		if err != nil {
			return err
		}
		status := "matched"
		if res != nil && !res.Matched {
			status = "attached despite mismatch"
		}
		fmt.Printf("Restored review packet: build %d, %s (%s)\n", pkt.Project.Build, count(int64(len(pkt.Notes)), "note"), status)
	}
	return serveDashboard(s, *noOpen)
}

func serveDashboard(s *web.Server, noOpen bool) error {
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	fmt.Printf("PocketDeploy %s\nDashboard: %s\nKeep this window open. Press Ctrl+C to quit.\n", version, s.URL())
	if !noOpen {
		if err := openBrowser(s.URL()); err != nil {
			fmt.Println("Open the dashboard link above in your browser.")
		}
	}
	select {
	case <-interrupt:
		return nil
	case err := <-done:
		return err
	}
}

func isDirWithManifest(target string) bool {
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		return false
	}
	manInfo, err := os.Stat(filepath.Join(target, manifest.Filename))
	return err == nil && !manInfo.IsDir()
}

func loadManifestFrontend(m *manifest.Manifest, projDir string) (*bundle.Project, error) {
	rel := filepath.FromSlash(strings.ReplaceAll(m.Frontend.Dir, "\\", "/"))
	p, err := bundle.FromPath(filepath.Join(projDir, rel))
	if err != nil {
		return nil, err
	}
	if name := strings.TrimSpace(m.Name); name != "" {
		p.Name = name
	}
	p.SPA = m.Frontend.SPA
	return p, nil
}

func collectDeclaredEnv(keys []string) map[string]string {
	env := make(map[string]string)
	for _, key := range keys {
		if val, ok := os.LookupEnv(key); ok {
			env[key] = val
		}
	}
	return env
}

func runAppCmd(args []string) error {
	f := flag.NewFlagSet("run", flag.ContinueOnError)
	trust := f.Bool("trust", false, "Approve and start the manifest-declared backend automatically")
	allowUnconfiguredAuth := f.Bool("allow-unconfigured-auth", false, "Allow --trust start when Google authentication keys or origins are not yet configured")
	port := f.Int("port", 0, "Dashboard port (default: choose an available port)")
	noOpen := f.Bool("no-open", false, "Print the dashboard URL without opening a browser")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 1 {
		return errors.New("usage: pocketdeploy run [--trust] [--allow-unconfigured-auth] [--port 0] [--no-open] [DIR | pocketdeploy.json]")
	}
	target := "."
	if f.NArg() == 1 {
		target = f.Arg(0)
	}
	m, projDir, err := manifest.Load(target)
	if err != nil {
		return err
	}
	report := manifest.Validate(m, projDir)
	if !report.Valid {
		printManifestIssues(os.Stderr, report)
		return errors.New("manifest validation failed; fix the issues above before running")
	}
	for _, issue := range report.Issues {
		if issue.Severity == "warning" {
			fmt.Fprintf(os.Stderr, "Warning [%s]: %s\n", issue.Field, issue.Message)
		}
	}
	for _, note := range report.FallbackNotes {
		fmt.Fprintf(os.Stderr, "Note: %s\n", note)
	}
	if *trust && m.Backend != nil && report.GoogleProfile != nil && report.GoogleProfile.Enabled && !report.AuthConfigured && !*allowUnconfiguredAuth {
		return errors.New("Google sign-in is not configured yet (run `pocketdeploy manifest check` to see missing keys or origins, or pass --allow-unconfigured-auth for local-only startup)")
	}
	p, err := loadManifestFrontend(m, projDir)
	if err != nil {
		return err
	}
	s, err := web.New(version, *port, p)
	if err != nil {
		return err
	}
	defer s.Close()

	autoStart := *trust && m.Backend != nil
	var env map[string]string
	if autoStart {
		env = collectDeclaredEnv(m.Backend.EnvKeys)
	}
	if err := s.AttachManifest(m, projDir, autoStart, env); err != nil {
		return err
	}
	switch {
	case m.Backend == nil:
		fmt.Printf("Loaded %s (frontend only; no backend configured).\n", m.Name)
	case !*trust:
		fmt.Println("Backend NOT started yet. Approve and start it in the dashboard, or pass --trust to start automatically.")
	default:
		fmt.Printf("Backend healthy (%s, health %s). Ctrl+C stops the backend and invalidates any active QR link.\n", m.Backend.Runtime, m.Backend.HealthPath)
	}
	return serveDashboard(s, *noOpen)
}

func manifestCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pocketdeploy manifest check [--lan-ip IP] [--json] PATH")
	}
	switch args[0] {
	case "check":
		return manifestCheck(args[1:])
	default:
		return fmt.Errorf("unknown manifest command %q; expected check", args[0])
	}
}

func manifestCheck(args []string) error {
	f := flag.NewFlagSet("manifest check", flag.ContinueOnError)
	lanIP := f.String("lan-ip", "", "Optional LAN IPv4 address to check against Google OAuth allowedOrigins")
	asJSON := f.Bool("json", false, "Print the validation report as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy manifest check [--lan-ip IP] [--json] PATH"))
	}
	m, projDir, err := manifest.Load(f.Arg(0))
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	report := manifest.Validate(m, projDir)
	if *lanIP != "" {
		gp := manifest.ValidateGoogleProfile(m, projDir, *lanIP, os.LookupEnv)
		report.GoogleProfile = &gp
		if report.AuthProvider == "google-oauth" || report.AuthProvider == "firebase-auth" {
			report.AuthConfigured = gp.Configured
		}
	}
	if *asJSON {
		if err := writeJSON(os.Stdout, report); err != nil {
			return err
		}
	} else {
		printManifestReport(os.Stdout, report, *lanIP != "")
	}
	if !report.Valid {
		return errors.New("manifest validation failed; review the issues above")
	}
	return nil
}

func printManifestIssues(w io.Writer, report manifest.ValidationReport) {
	for _, issue := range report.Issues {
		fmt.Fprintf(w, "  [%s] %s: %s\n", strings.ToUpper(issue.Severity), issue.Field, issue.Message)
		if issue.Remediation != "" {
			fmt.Fprintf(w, "         Fix: %s\n", issue.Remediation)
		}
	}
}

func printManifestReport(w io.Writer, report manifest.ValidationReport, showGoogle bool) {
	status := "valid"
	if !report.Valid {
		status = "invalid"
	}
	fmt.Fprintf(w, "%s (%s): %s\n", report.Name, report.Schema, status)
	if report.HasBackend {
		rt := report.Runtime
		rtState := "unavailable"
		if rt.Available {
			rtState = "available"
		}
		detail := rtState
		if rt.Version != "" {
			detail += ", " + rt.Version
		}
		if rt.Executable != "" {
			fmt.Fprintf(w, "Runtime: %s (%s) — %s\n", rt.Runtime, rt.Executable, detail)
		} else {
			fmt.Fprintf(w, "Runtime: %s — %s\n", rt.Runtime, detail)
		}
	} else {
		fmt.Fprintln(w, "Runtime: none (frontend only)")
	}
	if report.DatabaseType == "sqlite" || report.DatabaseType == "cloudsql" || len(report.Migrations) > 0 {
		fmt.Fprintf(w, "Database: %s (%s)\n", report.DatabaseType, count(int64(len(report.Migrations)), "migration"))
	} else {
		fmt.Fprintf(w, "Database: %s\n", report.DatabaseType)
	}
	if len(report.RequiredEnvKeys) > 0 {
		fmt.Fprintf(w, "Required env keys (names only): %s\n", strings.Join(report.RequiredEnvKeys, ", "))
	}
	if len(report.Issues) > 0 {
		fmt.Fprintln(w, "Issues:")
		printManifestIssues(w, report)
	}
	if len(report.FallbackNotes) > 0 {
		fmt.Fprintln(w, "Fallback notes:")
		for _, note := range report.FallbackNotes {
			fmt.Fprintf(w, "  - %s\n", note)
		}
	}
	if gp := report.GoogleProfile; gp != nil && (gp.Enabled || showGoogle) {
		fmt.Fprintf(w, "Google profile: enabled=%t, configured=%t, db=%s, auth=%s, deploy=%s, emulatorConfig=%t, emulatorCLI=%t\n",
			gp.Enabled, gp.Configured, gp.DatabaseProduct, gp.AuthProvider, gp.DeployTarget, gp.EmulatorConfigFound, gp.EmulatorAvailable)
		if gp.LANCallbackWarning {
			fmt.Fprintln(w, "  [WARNING] LAN callback warning: active LAN IP is not covered by allowedOrigins.")
		}
		if len(gp.MissingEnvKeys) > 0 {
			fmt.Fprintf(w, "  Missing env keys (names only): %s\n", strings.Join(gp.MissingEnvKeys, ", "))
		}
		for _, chk := range gp.Checks {
			if chk.Status == "not-configured" {
				continue
			}
			fmt.Fprintf(w, "  [%s] %s: %s\n", chk.Status, chk.Layer, chk.Message)
			if chk.ProviderURL != "" {
				fmt.Fprintf(w, "         Console: %s\n", chk.ProviderURL)
			}
		}
	}
}

func dataCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pocketdeploy data merge --local a.json --incoming b.json [-o merged.json] [--fail-on-conflict] [--json]")
	}
	switch args[0] {
	case "merge":
		return dataMerge(args[1:])
	default:
		return fmt.Errorf("unknown data command %q; expected merge", args[0])
	}
}

func dataMerge(args []string) error {
	f := flag.NewFlagSet("data merge", flag.ContinueOnError)
	localPath := f.String("local", "", "Path to local pocketdeploy-data/v1 JSON backup")
	incomingPath := f.String("incoming", "", "Path to incoming pocketdeploy-data/v1 JSON backup")
	output := f.String("o", "", "Optional new output JSON path (never overwrites)")
	failOnConflict := f.Bool("fail-on-conflict", false, "Exit non-zero if any merge conflicts are detected")
	asJSON := f.Bool("json", false, "Print the merge result as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *localPath == "" || *incomingPath == "" || f.NArg() != 0 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy data merge --local a.json --incoming b.json [-o merged.json] [--fail-on-conflict] [--json]"))
	}
	localBackup, err := readBackupFile(*localPath)
	if err != nil {
		return emitJSONError(*asJSON, fmt.Errorf("read local backup: %w", err))
	}
	incomingBackup, err := readBackupFile(*incomingPath)
	if err != nil {
		return emitJSONError(*asJSON, fmt.Errorf("read incoming backup: %w", err))
	}
	res, err := bundle.MergeBackups(localBackup, incomingBackup)
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	if *output != "" {
		mergedBytes, err := bundle.MarshalBackup(res.Merged)
		if err != nil {
			return emitJSONError(*asJSON, err)
		}
		if err := writeExclusive(*output, mergedBytes); err != nil {
			return emitJSONError(*asJSON, err)
		}
	}
	if *asJSON {
		if err := writeJSON(os.Stdout, res); err != nil {
			return err
		}
	} else {
		fmt.Printf("Merged: +%d added, ~%d updated, =%d unchanged, !%d conflicts\n",
			res.Added, res.Updated, res.Unchanged, len(res.Conflicts))
		if *output != "" {
			fmt.Printf("Saved %s\n", *output)
		}
		for _, c := range res.Conflicts {
			fmt.Printf("Conflict [%s]: %s\n", c.Key, c.Reason)
		}
	}
	if *failOnConflict && len(res.Conflicts) > 0 {
		return fmt.Errorf("merge reported %s", count(int64(len(res.Conflicts)), "conflict"))
	}
	return nil
}

func readBackupFile(path string) (*bundle.DataBackup, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, bundle.MaxDataBackupBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > bundle.MaxDataBackupBytes {
		return nil, fmt.Errorf("backup exceeds %d bytes (%d MiB)", bundle.MaxDataBackupBytes, bundle.MaxDataBackupBytes>>20)
	}
	return bundle.ParseBackup(data)
}

func mcpCmd(args []string) error {
	f := flag.NewFlagSet("mcp", flag.ContinueOnError)
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: pocketdeploy mcp")
	}
	return mcp.New(version).Serve(os.Stdin, os.Stdout)
}

func count(n int64, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func reportWarnings(p *bundle.Project, strict bool) error {
	for _, warning := range p.Warnings {
		fmt.Fprintln(os.Stderr, "Warning:", warning)
	}
	if strict && len(p.Warnings) > 0 {
		return errors.New("strict check failed; review the warnings above")
	}
	return nil
}

func emitJSONError(asJSON bool, err error) error {
	if asJSON && err != nil {
		_ = writeJSON(os.Stdout, map[string]string{"error": err.Error()})
	}
	return err
}

func check(args []string) error {
	f := flag.NewFlagSet("check", flag.ContinueOnError)
	strict := f.Bool("strict", false, "Fail if the site has warnings")
	asJSON := f.Bool("json", false, "Print the compatibility report as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy check [--strict] [--json] PATH"))
	}
	p, err := bundle.FromPath(f.Arg(0))
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	report := p.Analyze()
	strictFail := *strict && (len(report.Warnings) > 0 || report.Status != "ready")
	if *asJSON {
		if err := writeJSON(os.Stdout, report); err != nil {
			return err
		}
		if strictFail {
			return errors.New("strict check failed; review the warnings in the JSON report")
		}
		return nil
	}
	fmt.Printf("%s: %s, %s (status: %s)\n", p.Name, count(int64(len(p.Files)), "file"), count(p.Size, "byte"), report.Status)
	for _, warning := range report.Warnings {
		fmt.Fprintln(os.Stderr, "Warning:", warning)
	}
	if strictFail {
		return errors.New("strict check failed; review the warnings above")
	}
	return nil
}

type packJSON struct {
	Output      string   `json:"output"`
	Name        string   `json:"name"`
	Fingerprint string   `json:"fingerprint"`
	Files       int      `json:"files"`
	Bytes       int64    `json:"bytes"`
	Warnings    []string `json:"warnings"`
}

func pack(args []string) error {
	f := flag.NewFlagSet("pack", flag.ContinueOnError)
	output := f.String("o", "", "New output ZIP path")
	strict := f.Bool("strict", false, "Do not write a ZIP if the site has warnings")
	asJSON := f.Bool("json", false, "Print the packaging summary as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *output == "" || f.NArg() != 1 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy pack [--strict] [--json] -o site.zip PATH"))
	}
	p, err := bundle.FromPath(f.Arg(0))
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	warnings := p.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	if *asJSON {
		if *strict && len(warnings) > 0 {
			if err := writeJSON(os.Stdout, packJSON{
				Output:      "",
				Name:        p.Name,
				Fingerprint: p.Fingerprint(),
				Files:       len(p.Files),
				Bytes:       p.Size,
				Warnings:    warnings,
			}); err != nil {
				return err
			}
			return errors.New("strict check failed; review the warnings in the JSON report")
		}
	} else {
		if err := reportWarnings(p, *strict); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	err = p.WriteZip(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(*output)
		return emitJSONError(*asJSON, err)
	}
	if *asJSON {
		return writeJSON(os.Stdout, packJSON{
			Output:      *output,
			Name:        p.Name,
			Fingerprint: p.Fingerprint(),
			Files:       len(p.Files),
			Bytes:       p.Size,
			Warnings:    warnings,
		})
	}
	fmt.Printf("Saved %s (%s)\n", *output, count(int64(len(p.Files)), "file"))
	return nil
}

func bundleHTML(args []string) error {
	f := flag.NewFlagSet("bundle-html", flag.ContinueOnError)
	output := f.String("o", "", "New output HTML path")
	strict := f.Bool("strict", false, "Do not write HTML if compatibility warnings exist")
	portableData := f.Bool("portable-data", false, "Include an optional local browser-storage backup helper")
	reportPath := f.String("report", "", "Optional new JSON compatibility report path")
	asJSON := f.Bool("json", false, "Print the bundle report as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *output == "" || f.NArg() != 1 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy bundle-html [--strict] [--portable-data] [--report report.json] [--json] -o app.html PATH"))
	}
	if *reportPath != "" && samePath(*output, *reportPath) {
		return emitJSONError(*asJSON, errors.New("--report path must differ from -o output path"))
	}
	p, err := bundle.FromPath(f.Arg(0))
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	htmlBytes, report, buildErr := p.WriteSingleFile(bundle.SingleFileOptions{
		Strict:       *strict,
		PortableData: *portableData,
	})
	var reportJSON []byte
	if *reportPath != "" || *asJSON {
		reportJSON, err = marshalJSON(report)
		if err != nil {
			return emitJSONError(*asJSON, err)
		}
	}
	if buildErr != nil {
		if *reportPath != "" {
			if writeErr := writeExclusive(*reportPath, reportJSON); writeErr != nil {
				return emitJSONError(*asJSON, fmt.Errorf("%w (also failed to write report: %v)", buildErr, writeErr))
			}
		}
		if *asJSON {
			if _, writeErr := os.Stdout.Write(reportJSON); writeErr != nil {
				return writeErr
			}
		}
		return buildErr
	}
	if err := writeExclusive(*output, htmlBytes); err != nil {
		return emitJSONError(*asJSON, err)
	}
	if *reportPath != "" {
		if err := writeExclusive(*reportPath, reportJSON); err != nil {
			os.Remove(*output)
			return emitJSONError(*asJSON, err)
		}
	}
	if *asJSON {
		_, err := os.Stdout.Write(reportJSON)
		return err
	}
	fmt.Printf("Saved %s (%s)\n", *output, count(int64(len(htmlBytes)), "byte"))
	return nil
}

func reviewCmd(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: pocketdeploy review <verify|report> [options]")
	}
	switch args[0] {
	case "verify":
		return reviewVerify(args[1:])
	case "report":
		return reviewReport(args[1:])
	default:
		return fmt.Errorf("unknown review command %q; expected verify or report", args[0])
	}
}

func reviewVerify(args []string) error {
	f := flag.NewFlagSet("review verify", flag.ContinueOnError)
	packetPath := f.String("packet", "", "Path to the .pocketreview file")
	asJSON := f.Bool("json", false, "Print the verification result as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *packetPath == "" || f.NArg() != 1 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy review verify --packet file.pocketreview [--json] PATH"))
	}
	pkt, err := readPacketFile(*packetPath)
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	proj, err := bundle.FromPath(f.Arg(0))
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	res := packet.Verify(pkt, proj)
	if *asJSON {
		if err := writeJSON(os.Stdout, res); err != nil {
			return err
		}
	} else if res.Matched {
		fmt.Printf("Match: %s\n", res.Message)
	} else {
		fmt.Printf("Mismatch: %s\n", res.Message)
	}
	if !res.Matched {
		return errors.New("review packet does not match the project")
	}
	return nil
}

type reviewReportJSON struct {
	Output            string `json:"output"`
	PacketFingerprint string `json:"packetFingerprint"`
	Verified          bool   `json:"verified"`
	Matched           bool   `json:"matched"`
	TotalNotes        int    `json:"totalNotes"`
	OpenNotes         int    `json:"openNotes"`
}

func reviewReport(args []string) error {
	f := flag.NewFlagSet("review report", flag.ContinueOnError)
	packetPath := f.String("packet", "", "Path to the .pocketreview file")
	sitePath := f.String("site", "", "Optional site path to verify against")
	output := f.String("o", "", "New output Markdown path")
	asJSON := f.Bool("json", false, "Print the report summary as JSON")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *packetPath == "" || *output == "" || f.NArg() != 0 {
		return emitJSONError(*asJSON, errors.New("usage: pocketdeploy review report --packet file.pocketreview [--site PATH] [--json] -o report.md"))
	}
	pkt, err := readPacketFile(*packetPath)
	if err != nil {
		return emitJSONError(*asJSON, err)
	}
	opts := packet.ReportOptions{}
	var verified, matched bool
	var mismatchMsg string
	if *sitePath != "" {
		proj, err := bundle.FromPath(*sitePath)
		if err != nil {
			return emitJSONError(*asJSON, err)
		}
		res := packet.Verify(pkt, proj)
		opts.Verification = &res
		opts.CurrentName = proj.Name
		verified = true
		matched = res.Matched
		if !matched {
			mismatchMsg = res.Message
		}
	}
	md := packet.RenderMarkdown(pkt, opts)
	if err := writeExclusive(*output, []byte(md)); err != nil {
		return emitJSONError(*asJSON, err)
	}
	totalNotes := len(pkt.Notes)
	openNotes := 0
	for _, n := range pkt.Notes {
		if !n.Resolved {
			openNotes++
		}
	}
	if *asJSON {
		return writeJSON(os.Stdout, reviewReportJSON{
			Output:            *output,
			PacketFingerprint: pkt.Project.Fingerprint,
			Verified:          verified,
			Matched:           matched,
			TotalNotes:        totalNotes,
			OpenNotes:         openNotes,
		})
	}
	fmt.Printf("Saved %s (%s, %d open)\n", *output, count(int64(totalNotes), "note"), openNotes)
	if mismatchMsg != "" {
		fmt.Fprintln(os.Stderr, "Mismatch:", mismatchMsg)
	}
	return nil
}

func writeExclusive(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func readPacketFile(path string) (*packet.Packet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, packet.MaxPacketBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > packet.MaxPacketBytes {
		return nil, fmt.Errorf("review packet exceeds %d bytes (%d MiB)", packet.MaxPacketBytes, packet.MaxPacketBytes>>20)
	}
	return packet.Parse(data)
}

func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeJSON(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	if runtime.GOOS == "windows" {
		return bytes.EqualFold([]byte(filepath.Clean(absA)), []byte(filepath.Clean(absB)))
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}
