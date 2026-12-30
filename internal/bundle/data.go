package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	// DataSchemaVersion identifies the portable browser/CLI backup format.
	DataSchemaVersion = "pocketdeploy-data/v1"
	// DataFormatVersion is the integer version for pocketdeploy-data/v1 backups.
	DataFormatVersion = 1
	// MaxDataBackupBytes bounds backup JSON payloads read or written by the CLI.
	MaxDataBackupBytes = 16 << 20
)

// DataBackup matches the JSON emitted by window.PocketDeployData.exportBackup().
type DataBackup struct {
	Schema      string                `json:"schema"`
	Version     int                   `json:"version"`
	Fingerprint string                `json:"fingerprint"`
	ExportedAt  string                `json:"exportedAt"`
	Records     map[string]DataRecord `json:"records"`
}

// DataRecord represents a single versioned record in a portable backup.
type DataRecord struct {
	Value     any      `json:"value"`
	Rev       int      `json:"rev"`
	UpdatedAt string   `json:"updatedAt"`
	Deleted   bool     `json:"deleted"`
	BaseHash  string   `json:"baseHash"`
	History   []string `json:"history,omitempty"`
	Hash      string   `json:"hash"`
}

// DataConflict captures a concurrent divergent edit that cannot be auto-merged.
type DataConflict struct {
	Key      string     `json:"key"`
	Local    DataRecord `json:"local"`
	Incoming DataRecord `json:"incoming"`
	Reason   string     `json:"reason"`
}

// MergeResult summarizes a deterministic conflict-aware backup merge.
type MergeResult struct {
	Merged    *DataBackup    `json:"merged"`
	Conflicts []DataConflict `json:"conflicts"`
	Added     int            `json:"added"`
	Updated   int            `json:"updated"`
	Unchanged int            `json:"unchanged"`
}

// ParseBackup parses and strictly validates a pocketdeploy-data/v1 JSON backup.
func ParseBackup(raw []byte) (*DataBackup, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("backup data is empty")
	}
	if len(raw) > MaxDataBackupBytes {
		return nil, fmt.Errorf("backup data exceeds %d MiB limit", MaxDataBackupBytes>>20)
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()

	var backup DataBackup
	if err := dec.Decode(&backup); err != nil {
		return nil, fmt.Errorf("invalid backup JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("invalid backup JSON: unexpected trailing data")
	}

	if err := validateBackup(&backup); err != nil {
		return nil, err
	}
	backup.Records = normalizeRecordMap(backup.Records)
	return &backup, nil
}

// MarshalBackup serializes a backup deterministically with sorted keys and a
// trailing newline.
func MarshalBackup(b *DataBackup) ([]byte, error) {
	if err := validateBackup(b); err != nil {
		return nil, err
	}
	normalized := &DataBackup{
		Schema:      b.Schema,
		Version:     b.Version,
		Fingerprint: b.Fingerprint,
		ExportedAt:  b.ExportedAt,
		Records:     normalizeRecordMap(b.Records),
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(normalized); err != nil {
		return nil, fmt.Errorf("encode backup JSON: %w", err)
	}
	if buf.Len() > MaxDataBackupBytes {
		return nil, fmt.Errorf("encoded backup exceeds %d MiB limit", MaxDataBackupBytes>>20)
	}
	return buf.Bytes(), nil
}

// MergeBackups deterministically merges two backups belonging to the same app
// fingerprint. Divergent concurrent edits preserve local values and emit an
// explicit conflict entry instead of silently overwriting data.
func MergeBackups(local, incoming *DataBackup) (*MergeResult, error) {
	if err := validateBackup(local); err != nil {
		return nil, fmt.Errorf("invalid local backup: %w", err)
	}
	if err := validateBackup(incoming); err != nil {
		return nil, fmt.Errorf("invalid incoming backup: %w", err)
	}
	if local.Fingerprint != incoming.Fingerprint {
		return nil, fmt.Errorf("backup fingerprint mismatch: local is %q, incoming is %q; export both backups from the same app build", local.Fingerprint, incoming.Fingerprint)
	}

	keySet := make(map[string]struct{}, len(local.Records)+len(incoming.Records))
	for k := range local.Records {
		keySet[k] = struct{}{}
	}
	for k := range incoming.Records {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	mergedRecords := make(map[string]DataRecord, len(keys))
	conflicts := make([]DataConflict, 0)
	var added, updated, unchanged int

	for _, key := range keys {
		rawL, hasL := local.Records[key]
		rawI, hasI := incoming.Records[key]

		if hasL && !hasI {
			mergedRecords[key] = normalizeRecord(rawL)
			unchanged++
			continue
		}
		if !hasL && hasI {
			mergedRecords[key] = normalizeRecord(rawI)
			added++
			continue
		}

		l := normalizeRecord(rawL)
		inc := normalizeRecord(rawI)

		if l.Hash == inc.Hash {
			if inc.Rev > l.Rev || (inc.Rev == l.Rev && inc.UpdatedAt > l.UpdatedAt) {
				mergedRecords[key] = inc
			} else {
				mergedRecords[key] = l
			}
			unchanged++
			continue
		}

		incDescends := isRecordDescendant(inc, l)
		localDescends := isRecordDescendant(l, inc)

		if incDescends && !localDescends && inc.UpdatedAt >= l.UpdatedAt {
			mergedRecords[key] = inc
			updated++
			continue
		}
		if localDescends && !incDescends && l.UpdatedAt >= inc.UpdatedAt {
			mergedRecords[key] = l
			unchanged++
			continue
		}
		if incDescends && localDescends {
			if inc.UpdatedAt > l.UpdatedAt {
				mergedRecords[key] = inc
				updated++
				continue
			}
			if l.UpdatedAt > inc.UpdatedAt {
				mergedRecords[key] = l
				unchanged++
				continue
			}
		}

		reason := "concurrent edit with divergent values"
		if incDescends && !localDescends && inc.UpdatedAt < l.UpdatedAt {
			reason = "incoming descendant edit has an earlier timestamp than local"
		} else if localDescends && !incDescends && l.UpdatedAt < inc.UpdatedAt {
			reason = "local descendant edit has an earlier timestamp than incoming"
		}

		mergedRecords[key] = l
		conflicts = append(conflicts, DataConflict{
			Key:      key,
			Local:    l,
			Incoming: inc,
			Reason:   reason,
		})
	}

	exportedAt := local.ExportedAt
	if incoming.ExportedAt > exportedAt {
		exportedAt = incoming.ExportedAt
	}

	return &MergeResult{
		Merged: &DataBackup{
			Schema:      DataSchemaVersion,
			Version:     DataFormatVersion,
			Fingerprint: local.Fingerprint,
			ExportedAt:  exportedAt,
			Records:     mergedRecords,
		},
		Conflicts: conflicts,
		Added:     added,
		Updated:   updated,
		Unchanged: unchanged,
	}, nil
}

// RecordHash computes the exact 16-hex-character entry hash produced by the
// embedded browser script in singlefile.go.
func RecordHash(value any, deleted bool) string {
	if deleted {
		value = nil
	}
	prefix := "V:"
	if deleted {
		prefix = "D:"
	}
	s := prefix + stableJSON(value)
	units := utf16.Encode([]rune(s))
	var h1 uint32 = 0x811c9dc5
	var h2 uint32 = 0x9e3779b1
	for i, u := range units {
		c := uint32(u)
		h1 = (h1 ^ c) * 0x01000193
		h2 = (h2 ^ (c + uint32(i))) * 0x85ebca6b
	}
	return fmt.Sprintf("%08x%08x", h1, h2)
}

func validateBackup(b *DataBackup) error {
	if b == nil {
		return errors.New("backup is nil")
	}
	if b.Schema != DataSchemaVersion {
		return fmt.Errorf("unsupported backup schema %q (expected %q)", b.Schema, DataSchemaVersion)
	}
	if b.Version != DataFormatVersion {
		return fmt.Errorf("unsupported backup version %d (expected %d)", b.Version, DataFormatVersion)
	}
	if strings.TrimSpace(b.Fingerprint) == "" {
		return errors.New("backup fingerprint is missing")
	}
	if b.Records == nil {
		return errors.New("backup records map is missing")
	}
	return nil
}

func normalizeRecordMap(records map[string]DataRecord) map[string]DataRecord {
	out := make(map[string]DataRecord, len(records))
	for k, r := range records {
		out[k] = normalizeRecord(r)
	}
	return out
}

func normalizeRecord(rec DataRecord) DataRecord {
	deleted := rec.Deleted
	value := rec.Value
	if deleted {
		value = nil
	} else {
		value = cloneJSONValue(value)
	}
	rev := rec.Rev
	if rev <= 0 {
		rev = 1
	}
	updatedAt := rec.UpdatedAt
	if updatedAt == "" {
		updatedAt = "1970-01-01T00:00:00.000Z"
	}
	return DataRecord{
		Value:     value,
		Rev:       rev,
		UpdatedAt: updatedAt,
		Deleted:   deleted,
		BaseHash:  rec.BaseHash,
		History:   cleanHistory(rec.History),
		Hash:      RecordHash(value, deleted),
	}
}

const maxRecordHistory = 16

func cleanHistory(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, h := range in {
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	if len(out) > maxRecordHistory {
		out = out[len(out)-maxRecordHistory:]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isRecordDescendant(child, ancestor DataRecord) bool {
	if ancestor.Hash == "" {
		return false
	}
	if child.BaseHash != "" && child.BaseHash == ancestor.Hash {
		return true
	}
	for _, h := range child.History {
		if h == ancestor.Hash {
			return true
		}
	}
	return false
}

func cloneJSONValue(v any) any {
	switch x := v.(type) {
	case nil, bool, string, json.Number, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return x
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = cloneJSONValue(x[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneJSONValue(val)
		}
		return out
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return v
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var out any
		if err := dec.Decode(&out); err != nil {
			return v
		}
		return out
	}
}

// stableJSON mirrors singlefile.go's JS stableJSON() so hashes match byte-for-byte.
func stableJSON(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return encodeJSString(x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return x.String()
		}
		return formatJSNumber(f)
	case float64:
		return formatJSNumber(x)
	case float32:
		return formatJSNumber(float64(x))
	case int:
		return formatJSNumber(float64(x))
	case int8:
		return formatJSNumber(float64(x))
	case int16:
		return formatJSNumber(float64(x))
	case int32:
		return formatJSNumber(float64(x))
	case int64:
		return formatJSNumber(float64(x))
	case uint:
		return formatJSNumber(float64(x))
	case uint8:
		return formatJSNumber(float64(x))
	case uint16:
		return formatJSNumber(float64(x))
	case uint32:
		return formatJSNumber(float64(x))
	case uint64:
		return formatJSNumber(float64(x))
	case []any:
		var buf strings.Builder
		buf.WriteByte('[')
		for i, elem := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(stableJSON(elem))
		}
		buf.WriteByte(']')
		return buf.String()
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareUTF16(keys[i], keys[j]) < 0
		})
		var buf strings.Builder
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.WriteString(encodeJSString(k))
			buf.WriteByte(':')
			buf.WriteString(stableJSON(x[k]))
		}
		buf.WriteByte('}')
		return buf.String()
	default:
		return stableJSON(cloneJSONValue(v))
	}
}

func formatJSNumber(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null"
	}
	if f == 0 {
		return "0"
	}
	abs := math.Abs(f)
	if abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'e', -1, 64)
}

func encodeJSString(s string) string {
	var buf strings.Builder
	buf.Grow(len(s) + 2)
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			if r >= 0 && r < 0x20 {
				fmt.Fprintf(&buf, `\u%04x`, r)
			} else {
				buf.WriteRune(r)
			}
		}
	}
	buf.WriteByte('"')
	return buf.String()
}

func compareUTF16(a, b string) int {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	n := len(ua)
	if len(ub) < n {
		n = len(ub)
	}
	for i := 0; i < n; i++ {
		if ua[i] < ub[i] {
			return -1
		}
		if ua[i] > ub[i] {
			return 1
		}
	}
	if len(ua) < len(ub) {
		return -1
	}
	if len(ua) > len(ub) {
		return 1
	}
	return 0
}
