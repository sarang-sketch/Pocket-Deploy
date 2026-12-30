package packet

import (
	"bytes"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"pocketdeploy/internal/bundle"
)

func testProject(t *testing.T, name string, html string) *bundle.Project {
	t.Helper()
	p, err := bundle.Load(name+".html", []byte(html))
	if err != nil {
		t.Fatalf("bundle.Load failed: %v", err)
	}
	return p
}

func sampleNote(id int) Note {
	return Note{
		ID:       id,
		Build:    2,
		Resolved: false,
		Message:  "The hiking row button clips on narrow screens.",
		Width:    390,
		Height:   844,
		Spot:     &Spot{X: 180, Y: 420},
		Device:   "iPhone",
		Created:  time.Date(2026, 12, 30, 14, 5, 6, 789000000, time.UTC),
		Route:    "/vote?invite=secret#row-3",
		Category: " Visual ",
		Steps:    "1. Open /vote\n2. Scroll to hiking row",
		Diagnostics: &DiagnosticSummary{
			LoadTimeMs: 420,
			PixelRatio: 2.0,
			FailedRequests: []FailedRequest{
				{Path: "/missing.js?v=2", Status: 404, Count: 1},
				{Path: "/missing.js?v=1", Status: 404, Count: 1},
				{Path: "/api/vote#frag", Status: 500, Count: 1},
			},
		},
	}
}

func TestRoundTripAndVerify(t *testing.T) {
	proj := testProject(t, "weekend-vote", "<!doctype html><html><body><h1>Weekend vote</h1></body></html>")
	other := testProject(t, "weekend-vote", "<!doctype html><html><body><h1>Weekend vote v2</h1></body></html>")

	p := New("0.2.0", proj, 2, []Note{sampleNote(1)})
	data, err := Marshal(p)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		t.Fatalf("expected trailing newline in marshaled JSON")
	}
	if strings.Contains(string(data), "secret") || strings.Contains(string(data), "row-3") {
		t.Fatalf("sanitization leaked query or fragment:\n%s", data)
	}
	if strings.Contains(string(data), "<h1>Weekend vote</h1>") {
		t.Fatalf("packet leaked site source bytes:\n%s", data)
	}

	parsed, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if parsed.Schema != SchemaVersion || parsed.Version != FormatVersion {
		t.Fatalf("unexpected header: %s v%d", parsed.Schema, parsed.Version)
	}
	if parsed.AppVersion != "0.2.0" {
		t.Fatalf("unexpected appVersion: %q", parsed.AppVersion)
	}
	if len(parsed.Notes) != 1 {
		t.Fatalf("expected 1 note, got %d", len(parsed.Notes))
	}
	n := parsed.Notes[0]
	if n.Route != "/vote" {
		t.Fatalf("expected sanitized route /vote, got %q", n.Route)
	}
	if n.Category != "visual" {
		t.Fatalf("expected normalized category visual, got %q", n.Category)
	}
	if n.Diagnostics == nil || len(n.Diagnostics.FailedRequests) != 2 {
		t.Fatalf("expected 2 deduplicated failed requests, got %+v", n.Diagnostics)
	}
	if n.Diagnostics.FailedRequests[0].Path != "/api/vote" || n.Diagnostics.FailedRequests[1].Path != "/missing.js" || n.Diagnostics.FailedRequests[1].Count != 2 {
		t.Fatalf("unexpected failed requests ordering/counts: %+v", n.Diagnostics.FailedRequests)
	}

	match := Verify(parsed, proj)
	if !match.Matched || match.Status != "match" || match.TotalNotes != 1 || match.OpenNotes != 1 || match.PacketBuild != 2 {
		t.Fatalf("unexpected match result: %+v", match)
	}
	if !strings.Contains(match.Message, "Matches") {
		t.Fatalf("expected clear match message, got %q", match.Message)
	}

	mismatch := Verify(parsed, other)
	if mismatch.Matched || mismatch.Status != "mismatch" {
		t.Fatalf("unexpected mismatch result: %+v", mismatch)
	}
	if mismatch.PacketFingerprint == mismatch.CurrentFingerprint {
		t.Fatalf("expected differing fingerprints on mismatch")
	}
	if !strings.Contains(mismatch.Message, "build 2") || !strings.Contains(mismatch.Message, "Open the matching build") {
		t.Fatalf("expected actionable mismatch message, got %q", mismatch.Message)
	}
}

func TestMarshalDeterministic(t *testing.T) {
	proj := testProject(t, "site", "<html><body>Hi & bye</body></html>")
	notes := []Note{
		{
			ID:       1,
			Build:    1,
			Message:  "Check A & B <tag>",
			Width:    390,
			Height:   844,
			Device:   "Android",
			Created:  time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
			Route:    "/home",
			Category: "content",
		},
	}
	p1 := New("1.0.0", proj, 1, notes)
	p2 := New("1.0.0", proj, 1, notes)
	fixed := time.Date(2026, 12, 30, 12, 5, 0, 0, time.UTC)
	p1.Project.SavedAt = fixed
	p2.Project.SavedAt = fixed

	b1, err := Marshal(p1)
	if err != nil {
		t.Fatalf("Marshal p1: %v", err)
	}
	b2, err := Marshal(p2)
	if err != nil {
		t.Fatalf("Marshal p2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("expected deterministic output:\n%s\n---\n%s", b1, b2)
	}
	if !strings.Contains(string(b1), "Check A & B <tag>") {
		t.Fatalf("expected SetEscapeHTML(false), got:\n%s", b1)
	}
}

func TestNewDeepCopiesCallerState(t *testing.T) {
	proj := testProject(t, "site", "<html><body>ok</body></html>")
	notes := []Note{sampleNote(1)}
	p := New("1.0.0", proj, 2, notes)

	notes[0].Message = "mutated"
	notes[0].Spot.X = 1
	notes[0].Diagnostics.LoadTimeMs = 9999
	notes[0].Diagnostics.FailedRequests[0].Count = 99

	if p.Notes[0].Message == "mutated" {
		t.Fatal("packet aliased caller note slice")
	}
	if p.Notes[0].Spot.X == 1 {
		t.Fatal("packet aliased caller Spot pointer")
	}
	if p.Notes[0].Diagnostics.LoadTimeMs == 9999 {
		t.Fatal("packet aliased caller Diagnostics pointer")
	}
	for _, fr := range p.Notes[0].Diagnostics.FailedRequests {
		if fr.Count == 99 {
			t.Fatal("packet aliased caller FailedRequests slice")
		}
	}
}

func TestParseStrictRejections(t *testing.T) {
	proj := testProject(t, "site", "<html><body>ok</body></html>")
	valid := New("1.0.0", proj, 1, []Note{{
		ID:      1,
		Build:   1,
		Message: "Button overlaps title.",
		Width:   390,
		Height:  844,
		Device:  "iPhone",
		Created: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
	}})
	baseBytes, err := Marshal(valid)
	if err != nil {
		t.Fatalf("Marshal valid: %v", err)
	}

	var baseMap map[string]any
	if err := json.Unmarshal(baseBytes, &baseMap); err != nil {
		t.Fatalf("Unmarshal base: %v", err)
	}
	clone := func(fn func(m map[string]any)) []byte {
		var m map[string]any
		_ = json.Unmarshal(baseBytes, &m)
		fn(m)
		b, _ := json.Marshal(m)
		return b
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"whitespace", []byte("   \n\t ")},
		{"null", []byte("null")},
		{"trailing garbage", append(append([]byte{}, baseBytes...), []byte("{}")...)},
		{"oversized", bytes.Repeat([]byte(" "), MaxPacketBytes+1)},
		{"unknown invitationUrl", clone(func(m map[string]any) { m["invitationUrl"] = "http://127.0.0.1/join/secret" })},
		{"unknown cookies", clone(func(m map[string]any) { m["cookies"] = []string{"pd_abc=123"} })},
		{"unknown files", clone(func(m map[string]any) { m["files"] = map[string]string{"index.html": "<html/>"} })},
		{"wrong schema", clone(func(m map[string]any) { m["schema"] = "pocketreview/v99" })},
		{"wrong version", clone(func(m map[string]any) { m["version"] = 2 })},
		{"bad fingerprint", clone(func(m map[string]any) { m["project"].(map[string]any)["fingerprint"] = "sha256:NOTHEX" })},
		{"short fingerprint", clone(func(m map[string]any) { m["project"].(map[string]any)["fingerprint"] = "sha256:abcd" })},
		{"zero build", clone(func(m map[string]any) { m["project"].(map[string]any)["build"] = 0 })},
		{"duplicate note ids", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			m["notes"] = []any{ns[0], ns[0]}
		})},
		{"spot out of bounds", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			ns[0].(map[string]any)["spot"] = map[string]any{"x": 390, "y": 10}
		})},
		{"route with query", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			ns[0].(map[string]any)["route"] = "/vote?token=abc"
		})},
		{"route with fragment", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			ns[0].(map[string]any)["route"] = "/vote#top"
		})},
		{"bad category", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			ns[0].(map[string]any)["category"] = "security"
		})},
		{"oversized message", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			ns[0].(map[string]any)["message"] = strings.Repeat("a", MaxMessageRunes+1)
		})},
		{"oversized steps", clone(func(m map[string]any) {
			ns := m["notes"].([]any)
			ns[0].(map[string]any)["steps"] = strings.Repeat("s", MaxStepsRunes+1)
		})},
		{"too many notes", clone(func(m map[string]any) {
			many := make([]any, MaxNotes+1)
			for i := range many {
				many[i] = map[string]any{
					"id":      i + 1,
					"build":   1,
					"message": "Note",
					"width":   390,
					"height":  844,
					"device":  "iPhone",
					"created": "2026-12-30T12:00:00Z",
				}
			}
			m["notes"] = many
		})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.data); err == nil {
				t.Fatalf("expected Parse to reject %s", tc.name)
			}
		})
	}
}

func TestSanitizeRoute(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   \t\n  ", ""},
		{"/", "/"},
		{"///", "/"},
		{"?token=secret", ""},
		{"#section", ""},
		{"http://alice:s3cr3t@127.0.0.1:8080/vote?invite=xyz#row-3", "/vote"},
		{"https://user:pass@example.com?secret=1#frag", "/"},
		{"https://example.com/%3Fsecret=1", "/"},
		{"pricing/../about/", "/about"},
		{`docs\guide\..\intro?ref=mail`, "/docs/intro"},
		{"../../etc/passwd", "/etc/passwd"},
		{"/a\x00b\x1fc", "/abc"},
		{"http://[::1]:8080/app/settings/?k=v", "/app/settings"},
	}
	for _, tc := range cases {
		if got := SanitizeRoute(tc.raw); got != tc.want {
			t.Errorf("SanitizeRoute(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	long := "/" + strings.Repeat("あ", MaxRouteRunes+50)
	got := SanitizeRoute(long)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != MaxRouteRunes {
		t.Fatalf("expected valid UTF-8 truncated to %d runes, got %d runes", MaxRouteRunes, utf8.RuneCountInString(got))
	}
}

func TestSanitizeDiagnostics(t *testing.T) {
	if got, err := SanitizeDiagnostics(nil); err != nil || got != nil {
		t.Fatalf("expected nil, nil; got %+v, %v", got, err)
	}
	if got, err := SanitizeDiagnostics(&DiagnosticSummary{
		FailedRequests: []FailedRequest{{Path: "?only-query=1", Status: 404, Count: 1}},
	}); err != nil || got != nil {
		t.Fatalf("expected empty diagnostics to collapse to nil; got %+v, %v", got, err)
	}

	many := make([]FailedRequest, 0, MaxFailedRequests+10)
	for i := MaxFailedRequests + 9; i >= 0; i-- {
		many = append(many, FailedRequest{
			Path:   "/asset/" + string(rune('a'+(i%26))) + "/" + string(rune('a'+(i/26))) + "?cache=bust",
			Status: 404,
			Count:  1,
		})
	}
	many = append(many, FailedRequest{Path: "/asset/a/a?x=2", Status: 404, Count: 2})
	many = append(many, FailedRequest{Path: "/asset/a/a", Status: 500, Count: 1})

	clean, err := SanitizeDiagnostics(&DiagnosticSummary{
		FailedRequests: many,
		LoadTimeMs:     250,
		PixelRatio:     math.Copysign(0, -1),
	})
	if err != nil {
		t.Fatalf("SanitizeDiagnostics failed: %v", err)
	}
	if len(clean.FailedRequests) != MaxFailedRequests {
		t.Fatalf("expected cap at %d, got %d", MaxFailedRequests, len(clean.FailedRequests))
	}
	if clean.FailedRequests[0].Path != "/asset/a/a" || clean.FailedRequests[0].Status != 404 || clean.FailedRequests[0].Count != 3 {
		t.Fatalf("expected deduplicated first entry with count 3, got %+v", clean.FailedRequests[0])
	}
	if clean.FailedRequests[1].Path != "/asset/a/a" || clean.FailedRequests[1].Status != 500 {
		t.Fatalf("expected status tie-break ordering, got %+v", clean.FailedRequests[1])
	}
	if math.Signbit(clean.PixelRatio) {
		t.Fatalf("expected -0.0 normalized to +0.0")
	}

	bad := []DiagnosticSummary{
		{LoadTimeMs: -1},
		{LoadTimeMs: 600001},
		{PixelRatio: -0.5},
		{PixelRatio: 17},
		{PixelRatio: math.NaN()},
		{PixelRatio: math.Inf(1)},
		{FailedRequests: []FailedRequest{{Path: "/a", Status: 99, Count: 1}}},
		{FailedRequests: []FailedRequest{{Path: "/a", Status: 600, Count: 1}}},
		{FailedRequests: []FailedRequest{{Path: "/a", Status: 404, Count: 0}}},
	}
	for i, d := range bad {
		if _, err := SanitizeDiagnostics(&d); err == nil {
			t.Errorf("expected bad diagnostics case %d (%+v) to fail", i, d)
		}
	}
}

func TestRenderMarkdownParityAndInjectionSafety(t *testing.T) {
	proj := testProject(t, "weekend-vote", "<html><body>v1</body></html>")
	other := testProject(t, "weekend-vote-v2", "<html><body>v2</body></html>")

	p := New("0.2.0", proj, 2, []Note{
		{
			ID:       2,
			Build:    2,
			Resolved: true,
			Message:  "# Spoofed Heading\r\n<script>alert(1)</script>\r[evil](https://example.com)",
			Width:    390,
			Height:   844,
			Spot:     &Spot{X: 120, Y: 300},
			Device:   "iPhone\n## FakeDevice",
			Created:  time.Date(2026, 12, 30, 14, 5, 6, 123000000, time.UTC),
			Route:    "/vote",
			Category: "visual",
			Steps:    "## FakeStep\n<img src=x onerror=alert(1)>",
			Diagnostics: &DiagnosticSummary{
				LoadTimeMs: 420,
				PixelRatio: 2.0,
				FailedRequests: []FailedRequest{
					{Path: "/missing.js", Status: 404, Count: 2},
				},
			},
		},
		{
			ID:       1,
			Build:    1,
			Resolved: false,
			Message:  "Looks fine now.",
			Width:    1440,
			Height:   900,
			Device:   "Macintosh",
			Created:  time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC),
		},
	})
	p.Project.Name = "Weekend vote\n# InjectedName"

	vr := Verify(p, other)
	md := RenderMarkdown(p, ReportOptions{
		Verification: &vr,
		CurrentBuild: 3,
		CurrentName:  "Weekend vote v2\n## BadName",
	})

	wants := []string{
		"# PocketDeploy feedback\n",
		"    Weekend vote\n    # InjectedName\n",
		"Current build: 3 · 1 of 2 resolved\n",
		"Project fingerprint: " + p.Project.Fingerprint + "\n",
		"Verification: Mismatch — packet saved for Build 2",
		"## Resolved · Build 2 · iPhone ## FakeDevice · 390 × 844\n",
		"2026-12-30T14:05:06.123Z\n",
		"Marked position: 120 px from the left, 300 px from the top of the preview.\n",
		"Route: /vote\n",
		"Category: Visual\n",
		"    # Spoofed Heading\n    <script>alert(1)</script>\n    [evil](https://example.com)\n",
		"Reproduction steps:\n\n    ## FakeStep\n    <img src=x onerror=alert(1)>\n",
		"Diagnostics: Load time: 420 ms · Pixel ratio: 2 · Failed requests: 404 /missing.js (×2)\n",
		"## Open · Build 1 · Macintosh · 1440 × 900\n",
	}
	for _, want := range wants {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q\n--- full output ---\n%s", want, md)
		}
	}

	// Ensure no attacker-controlled line starts as an unindented Markdown heading or HTML tag.
	for _, line := range strings.Split(md, "\n") {
		for _, forbidden := range []string{"# Spoofed Heading", "# InjectedName", "## FakeDevice", "## FakeStep", "## BadName", "<script>", "<img "} {
			if strings.HasPrefix(line, forbidden) {
				t.Fatalf("unescaped markdown structure line: %q", line)
			}
		}
	}
}

func TestMaxSizePacketRoundTripAndCompactFallback(t *testing.T) {
	proj := testProject(t, "large-site", "<!doctype html><html><body>Large review</body></html>")

	notes := make([]Note, MaxNotes)
	baseTime := time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)
	for i := 0; i < MaxNotes; i++ {
		reqs := make([]FailedRequest, MaxFailedRequests)
		for j := 0; j < MaxFailedRequests; j++ {
			prefix := strings.Repeat("a", 160)
			reqs[j] = FailedRequest{
				Path:   "/" + prefix + "/n" + string(rune('a'+(i%26))) + string(rune('a'+((i/26)%26))) + "/r" + string(rune('a'+(j%26))) + string(rune('a'+((j/26)%26))),
				Status: 404,
				Count:  1,
			}
			if utf8.RuneCountInString(reqs[j].Path) < 170 {
				reqs[j].Path += strings.Repeat("x", 180-utf8.RuneCountInString(reqs[j].Path))
			}
		}
		notes[i] = Note{
			ID:       i + 1,
			Build:    2,
			Resolved: i%2 == 0,
			Message:  strings.Repeat("m", MaxMessageRunes),
			Width:    390,
			Height:   844,
			Spot:     &Spot{X: 100, Y: 200},
			Device:   "iPhone 15 Pro",
			Created:  baseTime.Add(time.Duration(i) * time.Second),
			Route:    "/section/" + strings.Repeat("r", 150),
			Category: "visual",
			Steps:    strings.Repeat("s", MaxStepsRunes),
			Diagnostics: &DiagnosticSummary{
				LoadTimeMs:     350,
				PixelRatio:     2.0,
				FailedRequests: reqs,
			},
		}
	}

	p := New("0.4.0", proj, 2, notes)
	pretty, err := Marshal(p)
	if err != nil {
		t.Fatalf("Marshal max-size packet failed: %v", err)
	}
	if len(pretty) > MaxPacketBytes {
		t.Fatalf("Marshal output %d bytes exceeds MaxPacketBytes %d", len(pretty), MaxPacketBytes)
	}
	if !bytes.HasSuffix(pretty, []byte("\n")) {
		t.Fatalf("expected trailing newline in marshaled packet")
	}

	parsed, err := Parse(pretty)
	if err != nil {
		t.Fatalf("Parse max-size packet failed: %v", err)
	}
	if len(parsed.Notes) != MaxNotes {
		t.Fatalf("expected %d notes after round-trip, got %d", MaxNotes, len(parsed.Notes))
	}
	if len(parsed.Notes[MaxNotes-1].Diagnostics.FailedRequests) != MaxFailedRequests {
		t.Fatalf("expected %d failedRequests on last note, got %d", MaxFailedRequests, len(parsed.Notes[MaxNotes-1].Diagnostics.FailedRequests))
	}

	compact, err := CompactMarshal(p)
	if err != nil {
		t.Fatalf("CompactMarshal failed: %v", err)
	}
	if len(compact) >= len(pretty) {
		t.Fatalf("expected CompactMarshal (%d) to be smaller than Marshal (%d)", len(compact), len(pretty))
	}
	if !bytes.HasSuffix(compact, []byte("\n")) || bytes.Contains(bytes.TrimSuffix(compact, []byte("\n")), []byte("\n")) {
		t.Fatalf("expected single-line JSON with trailing newline from CompactMarshal")
	}
	parsedCompact, err := Parse(compact)
	if err != nil {
		t.Fatalf("Parse CompactMarshal output failed: %v", err)
	}
	if len(parsedCompact.Notes) != MaxNotes {
		t.Fatalf("expected %d notes from CompactMarshal round-trip, got %d", MaxNotes, len(parsedCompact.Notes))
	}

	// Verify automatic compact fallback when indented encoding exceeds the limit while compact fits.
	smallP := New("0.4.0", proj, 1, []Note{sampleNote(1)})
	smallPretty, err := encodePacket(smallP, true)
	if err != nil {
		t.Fatalf("encodePacket pretty: %v", err)
	}
	smallCompact, err := encodePacket(smallP, false)
	if err != nil {
		t.Fatalf("encodePacket compact: %v", err)
	}
	if len(smallCompact) >= len(smallPretty) {
		t.Fatalf("expected compact (%d) < pretty (%d)", len(smallCompact), len(smallPretty))
	}

	fallbackOut, err := marshalWithLimit(smallP, len(smallCompact))
	if err != nil {
		t.Fatalf("marshalWithLimit fallback failed: %v", err)
	}
	if !bytes.Equal(fallbackOut, smallCompact) {
		t.Fatalf("expected Marshal fallback to return exact compact JSON")
	}
	if _, err := Parse(fallbackOut); err != nil {
		t.Fatalf("Parse of fallback compact packet failed: %v", err)
	}

	// Reject when even compact encoding exceeds the limit.
	if _, err := marshalWithLimit(smallP, len(smallCompact)-1); err == nil {
		t.Fatalf("expected marshalWithLimit to fail when compact encoding exceeds limit")
	}
	if _, err := CompactMarshal(&Packet{Schema: "bad"}); err == nil {
		t.Fatalf("expected CompactMarshal to reject invalid packet")
	}
}

func TestPacketOriginProvenanceAndMultiSiteMerge(t *testing.T) {
	b1 := testProject(t, "shop-v1", "<!doctype html><h1>Shop 1</h1>")
	b2 := testProject(t, "shop-v2", "<!doctype html><h1>Shop 2</h1>")
	other := testProject(t, "promo-v1", "<!doctype html><h1>Promo 1</h1>")

	// Legacy v1 packet without Source/Origin* fields remains readable and passes Validate.
	legacy := New("0.3.0", b1, 1, []Note{sampleNote(1)})
	legacyData, err := Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	parsedLegacy, err := Parse(legacyData)
	if err != nil {
		t.Fatalf("Parse legacy failed: %v", err)
	}

	// Attached/merged packet across two sites preserves Source and per-note origins.
	attached := New("0.4.0", b2, 2, []Note{
		{
			ID: 1, Build: 1, Resolved: true, Message: "Clipped checkout CTA",
			Width: 390, Height: 844, Device: "iPhone", Created: parsedLegacy.Project.SavedAt,
			Route: "/checkout.html", OriginName: b1.Name, OriginFingerprint: b1.Fingerprint(), OriginBuild: 1,
		},
		{
			ID: 2, Build: 1, Resolved: false, Message: "Promo banner contrast",
			Width: 390, Height: 844, Device: "Android", Created: parsedLegacy.Project.SavedAt,
			OriginName: other.Name, OriginFingerprint: other.Fingerprint(), OriginBuild: 1,
		},
	})
	src := OriginMeta{Name: b1.Name, Fingerprint: b1.Fingerprint(), Build: 1, SavedAt: parsedLegacy.Project.SavedAt}
	attached.Source = &src
	attached.Sources = Origins(attached)

	raw, err := Marshal(attached)
	if err != nil {
		t.Fatalf("Marshal attached packet: %v", err)
	}
	reopened, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse attached packet: %v", err)
	}

	// Verify against matching target b2: file matches b2, but OriginDiffers=true & Source points to b1!
	vr := Verify(reopened, b2)
	if !vr.Matched || !vr.OriginDiffers || !vr.FileMatchOnly {
		t.Fatalf("expected Matched=true OriginDiffers=true FileMatchOnly=true, got %+v", vr)
	}
	if vr.SourceFingerprint != b1.Fingerprint() || vr.SourceBuild != 1 || len(vr.Sources) != 2 {
		t.Fatalf("unexpected source provenance in VerifyResult: %+v", vr)
	}
	if !strings.Contains(vr.Message, "does not confirm fixes") {
		t.Fatalf("expected honest file-match vs human-verification disclaimer, got %q", vr.Message)
	}

	md := RenderMarkdown(reopened, ReportOptions{Verification: &vr, CurrentBuild: 2, CurrentName: b2.Name})
	for _, want := range []string{
		b1.Fingerprint(),
		"Original reviewed build: shop-v1 · Build 1",
		"Origin: promo-v1 · Build 1",
		"Snapshot match does not confirm fixes",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected %q in rendered Markdown:\n%s", want, md)
		}
	}
}
