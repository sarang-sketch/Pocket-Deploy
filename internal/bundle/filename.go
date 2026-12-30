package bundle

import (
	"strings"
	"unicode"
)

const maxSafeFilenameRunes = 80

// SafeFilename sanitizes a project name for use in Content-Disposition and
// download filenames across Windows, macOS, and Linux.
func SafeFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r == '/' || r == '\\' || unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r):
			b.WriteByte('-')
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}

	s := collapseSeparators(b.String())
	s = strings.Trim(s, " .-")
	s = trimRunes(s, maxSafeFilenameRunes)
	s = strings.Trim(s, " .-")
	if s == "" {
		return "site"
	}

	stem, _, _ := strings.Cut(s, ".")
	if deviceName.MatchString(strings.TrimSpace(stem)) {
		s = trimRunes("site-"+s, maxSafeFilenameRunes)
		s = strings.Trim(s, " .-")
	}
	if s == "" {
		return "site"
	}
	return s
}

func collapseSeparators(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	var prev rune
	for _, r := range s {
		if (r == '-' && prev == '-') || (r == ' ' && prev == ' ') {
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

func trimRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
