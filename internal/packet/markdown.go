package packet

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const isoMilliUTC = "2006-01-02T15:04:05.000Z"

// RenderMarkdown formats a Packet as a plain, injection-safe Markdown feedback report
// matching PocketDeploy's existing export format while adding fingerprint, verification,
// route, category, reproduction steps, and privacy-safe diagnostics when available.
func RenderMarkdown(p *Packet, opts ReportOptions) string {
	if p == nil {
		return ""
	}

	resolved := 0
	for _, n := range p.Notes {
		if n.Resolved {
			resolved++
		}
	}

	projectName := p.Project.Name
	if projectName == "" {
		projectName = opts.CurrentName
	}
	currentBuild := p.Project.Build
	if opts.CurrentBuild > 0 {
		currentBuild = opts.CurrentBuild
	}

	lines := []string{
		"# PocketDeploy feedback",
		"",
		literal(projectName),
		"",
		fmt.Sprintf("Current build: %d · %d of %d resolved", currentBuild, resolved, len(p.Notes)),
		"",
	}

	if p.Project.Fingerprint != "" {
		lines = append(lines, fmt.Sprintf("Project fingerprint: %s", inlineSafe(p.Project.Fingerprint)), "")
	}
	origins := Origins(p)
	var extraOrigins []OriginMeta
	for _, o := range origins {
		if o.Fingerprint != p.Project.Fingerprint || o.Build != p.Project.Build {
			extraOrigins = append(extraOrigins, o)
		}
	}
	if len(extraOrigins) > 0 {
		for _, o := range extraOrigins {
			lines = append(lines, fmt.Sprintf("Original reviewed build: %s · Build %d (%s)", inlineSafe(o.Name), o.Build, inlineSafe(o.Fingerprint)), "")
		}
	}

	if v := opts.Verification; v != nil {
		lines = append(lines, verificationLine(p, opts, v), "")
	}

	for _, n := range p.Notes {
		status := "Open"
		if n.Resolved {
			status = "Resolved"
		}
		lines = append(lines,
			fmt.Sprintf("## %s · Build %d · %s · %d × %d", status, n.Build, inlineSafe(n.Device), n.Width, n.Height),
			"",
			n.Created.UTC().Format(isoMilliUTC),
			"",
		)
		if n.Spot != nil {
			lines = append(lines,
				fmt.Sprintf("Marked position: %d px from the left, %d px from the top of the preview.", n.Spot.X, n.Spot.Y),
				"",
			)
		}
		if route := inlineSafe(n.Route); route != "" {
			lines = append(lines, fmt.Sprintf("Route: %s", route), "")
		}
		if n.OriginFingerprint != "" && n.OriginFingerprint != p.Project.Fingerprint {
			ob := n.OriginBuild
			if ob < 1 {
				ob = n.Build
			}
			on := inlineSafe(n.OriginName)
			if on == "" {
				on = inlineSafe(p.Project.Name)
			}
			lines = append(lines, fmt.Sprintf("Origin: %s · Build %d (%s)", on, ob, inlineSafe(shortFingerprint(n.OriginFingerprint))), "")
		}
		if cat, err := ValidateCategory(n.Category); err == nil && cat != "" {
			lines = append(lines, fmt.Sprintf("Category: %s", categoryLabel(cat)), "")
		} else if rawCat := inlineSafe(n.Category); rawCat != "" {
			lines = append(lines, fmt.Sprintf("Category: %s", rawCat), "")
		}
		lines = append(lines, literal(n.Message), "")
		if strings.TrimSpace(n.Steps) != "" {
			lines = append(lines, "Reproduction steps:", "", literal(n.Steps), "")
		}
		if diag := formatDiagnostics(n.Diagnostics); diag != "" {
			lines = append(lines, fmt.Sprintf("Diagnostics: %s", diag), "")
		}
	}

	return strings.Join(lines, "\n")
}

func verificationLine(p *Packet, opts ReportOptions, v *VerifyResult) string {
	packetBuild := v.PacketBuild
	if packetBuild <= 0 {
		packetBuild = p.Project.Build
	}
	packetFP := v.PacketFingerprint
	if packetFP == "" {
		packetFP = p.Project.Fingerprint
	}
	if v.Matched {
		line := fmt.Sprintf("Verification: Match (packet saved for Build %d", packetBuild)
		if packetFP != "" {
			line += ", " + inlineSafe(shortFingerprint(packetFP))
		}
		line += ")"
		if v.OriginDiffers && v.SourceFingerprint != "" {
			line += fmt.Sprintf(" · Originally reviewed on %s Build %d (%s)", inlineSafe(v.SourceName), v.SourceBuild, inlineSafe(shortFingerprint(v.SourceFingerprint)))
		}
		if msg := inlineSafe(v.Message); msg != "" {
			line += " — " + msg
		} else {
			line += " — snapshot match does not verify fixes; confirm resolution manually."
		}
		return line
	}

	line := fmt.Sprintf("Verification: Mismatch — packet saved for Build %d (%s)", packetBuild, inlineSafe(shortFingerprint(packetFP)))
	if v.OriginDiffers && v.SourceFingerprint != "" && v.SourceFingerprint != packetFP {
		line += fmt.Sprintf(" [originally reviewed on %s Build %d (%s)]", inlineSafe(v.SourceName), v.SourceBuild, inlineSafe(shortFingerprint(v.SourceFingerprint)))
	}
	if v.CurrentFingerprint != "" {
		curName := inlineSafe(v.CurrentName)
		if curName == "" {
			curName = inlineSafe(opts.CurrentName)
		}
		if curName != "" {
			line += fmt.Sprintf(", loaded project %s (%s)", curName, inlineSafe(shortFingerprint(v.CurrentFingerprint)))
		} else {
			line += fmt.Sprintf(", loaded project (%s)", inlineSafe(shortFingerprint(v.CurrentFingerprint)))
		}
	}
	return line
}

func formatDiagnostics(d *DiagnosticSummary) string {
	if d == nil {
		return ""
	}
	var parts []string
	if d.LoadTimeMs > 0 {
		parts = append(parts, fmt.Sprintf("Load time: %d ms", d.LoadTimeMs))
	}
	if d.PixelRatio > 0 {
		parts = append(parts, fmt.Sprintf("Pixel ratio: %s", strconv.FormatFloat(d.PixelRatio, 'f', -1, 64)))
	}
	if len(d.FailedRequests) > 0 {
		items := make([]string, 0, len(d.FailedRequests))
		for _, fr := range d.FailedRequests {
			safePath := inlineSafe(fr.Path)
			if fr.Count > 1 {
				items = append(items, fmt.Sprintf("%d %s (×%d)", fr.Status, safePath, fr.Count))
			} else {
				items = append(items, fmt.Sprintf("%d %s", fr.Status, safePath))
			}
		}
		parts = append(parts, "Failed requests: "+strings.Join(items, ", "))
	}
	return strings.Join(parts, " · ")
}

func categoryLabel(cat string) string {
	switch cat {
	case "visual":
		return "Visual"
	case "interaction":
		return "Interaction"
	case "content":
		return "Content"
	case "performance":
		return "Performance"
	default:
		return inlineSafe(cat)
	}
}

// literal indents user text by four spaces so Markdown headings, links, and HTML
// remain plain text, matching PocketDeploy's existing Markdown export convention.
func literal(text string) string {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	var clean strings.Builder
	clean.Grow(len(norm))
	for _, r := range norm {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			clean.WriteRune(r)
		}
	}
	lines := strings.Split(clean.String(), "\n")
	for i, line := range lines {
		lines[i] = "    " + line
	}
	return strings.Join(lines, "\n")
}

// inlineSafe normalizes single-line metadata so newlines, control characters,
// HTML delimiters, Markdown link brackets, and backticks cannot spoof structure.
func inlineSafe(text string) string {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	var b strings.Builder
	b.Grow(len(norm))
	for _, r := range norm {
		switch {
		case r == '\n' || r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			continue
		case r == '<' || r == '>' || r == '[' || r == ']' || r == '`':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
