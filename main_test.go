package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStrictPackaging(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "home.html")
	archive := filepath.Join(dir, "site.zip")
	if err := os.WriteFile(page, []byte(`<img src="absent.png">`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"check", page}); err != nil {
		t.Fatal("warnings should be advisory by default:", err)
	}
	if run([]string{"check", "--strict", page}) == nil || run([]string{"pack", "--strict", "-o", archive, page}) == nil {
		t.Fatal("strict commands must fail on a missing resource")
	}
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatal("failed preflight left an archive")
	}
	if err := os.WriteFile(page, []byte("<h1>Ready</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	args := []string{"pack", "--strict", "-o", archive, page}
	if err := run(args); err != nil {
		t.Fatal(err)
	}
	if run(args) == nil {
		t.Fatal("overwrote an existing ZIP")
	}
	if err := run([]string{"check", "--strict", archive}); err != nil {
		t.Fatal("could not reopen the site ZIP:", err)
	}
}
