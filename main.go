// PocketDeploy previews a static site locally and lets the host invite
// reviewers on a trusted network.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"

	"pocketdeploy/internal/bundle"
	"pocketdeploy/internal/web"
)

var version = "dev"

const help = `PocketDeploy — preview a site and get feedback from a phone.

Usage:
  pocketdeploy [options] [folder | file.html | site.zip]
  pocketdeploy check [--strict] PATH
  pocketdeploy pack [--strict] -o site.zip PATH
  pocketdeploy --version

Run with no project to try Weekend vote. Sharing is off until you start it
in the dashboard. Use a built website folder, not a source repository.
Use --strict with check or pack to fail on project warnings.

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
			f := flag.NewFlagSet("check", flag.ContinueOnError)
			strict := f.Bool("strict", false, "Fail if the site has warnings")
			if err := f.Parse(args[1:]); err != nil {
				return err
			}
			if f.NArg() != 1 {
				return errors.New("usage: pocketdeploy check [--strict] PATH")
			}
			p, err := bundle.FromPath(f.Arg(0))
			if err != nil {
				return err
			}
			fmt.Printf("%s: %s, %s\n", p.Name, count(int64(len(p.Files)), "file"), count(p.Size, "byte"))
			return reportWarnings(p, *strict)
		case "pack":
			return pack(args[1:])
		}
	}
	options := flag.NewFlagSet("pocketdeploy", flag.ContinueOnError)
	port := options.Int("port", 0, "Dashboard port (default: choose an available port)")
	noOpen := options.Bool("no-open", false, "Print the dashboard URL without opening a browser")
	spa := options.Bool("spa", false, "Use index.html for client-side routes in your project")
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
	if options.NArg() > 1 || (*spa && options.NArg() == 0) {
		return errors.New("specify one project path after the options; see --help")
	}
	var initial *bundle.Project
	if options.NArg() == 1 {
		p, err := bundle.FromPath(options.Arg(0))
		if err != nil {
			return err
		}
		p.SPA = *spa
		initial = p
	}
	s, err := web.New(version, *port, initial)
	if err != nil {
		return err
	}
	defer s.Close()
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	done := make(chan error, 1)
	go func() { done <- s.Serve() }()
	fmt.Printf("PocketDeploy %s\nDashboard: %s\nKeep this window open. Press Ctrl+C to quit.\n", version, s.URL())
	if !*noOpen {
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

func pack(args []string) error {
	f := flag.NewFlagSet("pack", flag.ContinueOnError)
	output := f.String("o", "", "New output ZIP path")
	strict := f.Bool("strict", false, "Do not write a ZIP if the site has warnings")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *output == "" || f.NArg() != 1 {
		return errors.New("usage: pocketdeploy pack [--strict] -o site.zip PATH")
	}
	p, err := bundle.FromPath(f.Arg(0))
	if err != nil {
		return err
	}
	if err := reportWarnings(p, *strict); err != nil {
		return err
	}
	file, err := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	err = p.WriteZip(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(*output)
		return err
	}
	fmt.Printf("Saved %s (%s)\n", *output, count(int64(len(p.Files)), "file"))
	return nil
}
