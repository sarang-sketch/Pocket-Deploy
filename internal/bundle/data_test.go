package bundle

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func testBackup(fp, exportedAt string, records map[string]DataRecord) *DataBackup {
	return &DataBackup{
		Schema:      DataSchemaVersion,
		Version:     DataFormatVersion,
		Fingerprint: fp,
		ExportedAt:  exportedAt,
		Records:     records,
	}
}

func TestParseAndMarshalBackupRoundTripAndDeterminism(t *testing.T) {
	in := testBackup("sha256:abc123", "2026-12-30T10:00:00.000Z", map[string]DataRecord{
		"z-key": {
			Value:     map[string]any{"b": 2, "a": "<tag>&val"},
			Rev:       2,
			UpdatedAt: "2026-12-30T10:00:00.000Z",
		},
		"a-key": {
			Value:     "hello\nworld",
			Rev:       1,
			UpdatedAt: "2026-12-30T09:00:00.000Z",
		},
	})

	first, err := MarshalBackup(in)
	if err != nil {
		t.Fatalf("MarshalBackup failed: %v", err)
	}
	if !bytes.HasSuffix(first, []byte("\n")) {
		t.Fatal("MarshalBackup output must end with newline")
	}
	if !strings.Contains(string(first), `"<tag>&val"`) {
		t.Fatalf("MarshalBackup should preserve literal HTML characters for JS compatibility, got:\n%s", first)
	}
	second, err := MarshalBackup(in)
	if err != nil {
		t.Fatalf("second MarshalBackup failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("MarshalBackup output is not deterministic")
	}
	if strings.Index(string(first), `"a-key"`) > strings.Index(string(first), `"z-key"`) {
		t.Fatalf("MarshalBackup keys are not sorted:\n%s", first)
	}

	parsed, err := ParseBackup(first)
	if err != nil {
		t.Fatalf("ParseBackup failed: %v", err)
	}
	if parsed.Schema != DataSchemaVersion || parsed.Version != DataFormatVersion || parsed.Fingerprint != "sha256:abc123" {
		t.Fatalf("unexpected parsed header: %+v", parsed)
	}
	if parsed.Records["a-key"].Hash == "" || parsed.Records["z-key"].Hash == "" {
		t.Fatalf("expected computed record hashes, got: %+v", parsed.Records)
	}
	reencoded, err := MarshalBackup(parsed)
	if err != nil {
		t.Fatalf("re-marshal failed: %v", err)
	}
	if !bytes.Equal(first, reencoded) {
		t.Fatalf("round-trip mismatch:\nfirst:\n%s\nsecond:\n%s", first, reencoded)
	}
}

func TestParseBackupValidation(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
	}{
		{"empty", []byte("   \n")},
		{"oversized", make([]byte, MaxDataBackupBytes+1)},
		{"bad json", []byte("{not json")},
		{"trailing garbage", []byte(`{"schema":"pocketdeploy-data/v1","version":1,"fingerprint":"sha256:a","exportedAt":"","records":{}} {}`)},
		{"unknown top field", []byte(`{"schema":"pocketdeploy-data/v1","version":1,"fingerprint":"sha256:a","exportedAt":"","records":{},"extra":1}`)},
		{"unknown record field", []byte(`{"schema":"pocketdeploy-data/v1","version":1,"fingerprint":"sha256:a","exportedAt":"","records":{"k":{"value":"x","rev":1,"updatedAt":"","deleted":false,"baseHash":"","hash":"","bogus":true}}}`)},
		{"bad schema", []byte(`{"schema":"other/v1","version":1,"fingerprint":"sha256:a","exportedAt":"","records":{}}`)},
		{"bad version", []byte(`{"schema":"pocketdeploy-data/v1","version":2,"fingerprint":"sha256:a","exportedAt":"","records":{}}`)},
		{"missing fingerprint", []byte(`{"schema":"pocketdeploy-data/v1","version":1,"fingerprint":"","exportedAt":"","records":{}}`)},
		{"null records", []byte(`{"schema":"pocketdeploy-data/v1","version":1,"fingerprint":"sha256:a","exportedAt":"","records":null}`)},
		{"missing records", []byte(`{"schema":"pocketdeploy-data/v1","version":1,"fingerprint":"sha256:a","exportedAt":""}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseBackup(tc.raw); err == nil {
				t.Fatalf("expected error for case %q", tc.name)
			}
		})
	}
}

func TestMergeBackupsFingerprintMismatch(t *testing.T) {
	a := testBackup("sha256:111", "2026-12-30T10:00:00Z", map[string]DataRecord{})
	b := testBackup("sha256:222", "2026-12-30T10:00:00Z", map[string]DataRecord{})
	if _, err := MergeBackups(a, b); err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("expected fingerprint mismatch error, got: %v", err)
	}
}

func TestMergeBackupsScenarios(t *testing.T) {
	fp := "sha256:same"
	baseHash := RecordHash("v1", false)
	localNewHash := RecordHash("v2-local", false)

	local := testBackup(fp, "2026-12-30T10:05:00Z", map[string]DataRecord{
		"only-local": {Value: "L", Rev: 1, UpdatedAt: "2026-12-30T10:00:00Z"},
		"same-val":   {Value: "X", Rev: 1, UpdatedAt: "2026-12-30T10:00:00Z"},
		"ff-inc":     {Value: "v1", Rev: 1, UpdatedAt: "2026-12-30T10:00:00Z"},
		"ff-local":   {Value: "v2-local", Rev: 2, UpdatedAt: "2026-12-30T10:02:00Z", BaseHash: baseHash},
		"conflict-b": {Value: "local-b", Rev: 2, UpdatedAt: "2026-12-30T10:03:00Z", BaseHash: baseHash},
		"conflict-a": {Value: "local-a", Rev: 2, UpdatedAt: "2026-12-30T10:04:00Z", BaseHash: baseHash},
		"del-ff":     {Value: "keep-or-del", Rev: 1, UpdatedAt: "2026-12-30T10:00:00Z"},
		"del-conf":   {Value: "edited", Rev: 2, UpdatedAt: "2026-12-30T10:03:00Z", BaseHash: baseHash},
	})
	delBaseHash := RecordHash("keep-or-del", false)

	incoming := testBackup(fp, "2026-12-30T10:06:00Z", map[string]DataRecord{
		"only-inc":   {Value: "I", Rev: 1, UpdatedAt: "2026-12-30T10:01:00Z"},
		"same-val":   {Value: "X", Rev: 3, UpdatedAt: "2026-12-30T10:02:00Z"},
		"ff-inc":     {Value: "v2-inc", Rev: 2, UpdatedAt: "2026-12-30T10:02:00Z", BaseHash: baseHash},
		"ff-local":   {Value: "v1", Rev: 1, UpdatedAt: "2026-12-30T10:00:00Z"},
		"conflict-b": {Value: "inc-b", Rev: 2, UpdatedAt: "2026-12-30T10:04:00Z", BaseHash: baseHash},
		"conflict-a": {Value: "inc-a", Rev: 3, UpdatedAt: "2026-12-30T10:05:00Z", BaseHash: baseHash},
		"del-ff":     {Value: "ignored", Rev: 2, UpdatedAt: "2026-12-30T10:02:00Z", Deleted: true, BaseHash: delBaseHash},
		"del-conf":   {Value: nil, Rev: 2, UpdatedAt: "2026-12-30T10:04:00Z", Deleted: true, BaseHash: baseHash},
	})

	res, err := MergeBackups(local, incoming)
	if err != nil {
		t.Fatalf("MergeBackups failed: %v", err)
	}
	if res.Added != 1 || res.Updated != 2 || res.Unchanged != 3 || len(res.Conflicts) != 3 {
		t.Fatalf("unexpected summary counts: added=%d updated=%d unchanged=%d conflicts=%d",
			res.Added, res.Updated, res.Unchanged, len(res.Conflicts))
	}
	if res.Merged.ExportedAt != "2026-12-30T10:06:00Z" {
		t.Fatalf("expected deterministic max ExportedAt, got %q", res.Merged.ExportedAt)
	}

	got := res.Merged.Records
	if got["only-local"].Value != "L" || got["only-inc"].Value != "I" {
		t.Fatalf("missing single-sided records: %+v", got)
	}
	if got["same-val"].Rev != 3 {
		t.Fatalf("expected identical merge to keep higher rev, got %+v", got["same-val"])
	}
	if got["ff-inc"].Value != "v2-inc" || got["ff-inc"].Rev != 2 {
		t.Fatalf("expected incoming fast-forward, got %+v", got["ff-inc"])
	}
	if got["ff-local"].Value != "v2-local" || got["ff-local"].Hash != localNewHash {
		t.Fatalf("expected local fast-forward retained, got %+v", got["ff-local"])
	}
	if !got["del-ff"].Deleted || got["del-ff"].Value != nil {
		t.Fatalf("expected deletion fast-forward with nil value, got %+v", got["del-ff"])
	}
	// Conflicts must preserve local values and be sorted by key.
	if got["conflict-a"].Value != "local-a" || got["conflict-b"].Value != "local-b" || got["del-conf"].Deleted || got["del-conf"].Value != "edited" {
		t.Fatalf("conflicts must preserve local values: %+v", got)
	}
	wantKeys := []string{"conflict-a", "conflict-b", "del-conf"}
	for i, want := range wantKeys {
		if res.Conflicts[i].Key != want || res.Conflicts[i].Reason == "" {
			t.Fatalf("conflict[%d] = %+v, want key %q with reason", i, res.Conflicts[i], want)
		}
	}

	// Empty conflict slice must serialize as [] not null.
	cleanRes, err := MergeBackups(
		testBackup(fp, "2026-12-30T10:00:00Z", map[string]DataRecord{}),
		testBackup(fp, "2026-12-30T10:00:00Z", map[string]DataRecord{}),
	)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cleanRes)
	if !strings.Contains(string(raw), `"conflicts":[]`) {
		t.Fatalf("expected non-nil empty conflicts array, got: %s", raw)
	}
}

func TestMergeBackupsEarlierTimestampDescendantConflict(t *testing.T) {
	fp := "sha256:skew"
	h1 := RecordHash("v1", false)
	local := testBackup(fp, "2026-12-30T10:05:00Z", map[string]DataRecord{
		"k": {Value: "v1", Rev: 1, UpdatedAt: "2026-12-30T10:05:00Z"},
	})
	incoming := testBackup(fp, "2026-12-30T10:04:00Z", map[string]DataRecord{
		"k": {Value: "v2", Rev: 2, UpdatedAt: "2026-12-30T10:04:00Z", BaseHash: h1},
	})
	res, err := MergeBackups(local, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Merged.Records["k"].Value != "v1" {
		t.Fatalf("expected clock-skew descendant conflict preserving local to match singlefile.go JS, got: %+v", res)
	}
}

func TestRecordHashMatchesSingleFileJS(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not available to cross-check singlefile.go JS hash")
	}

	js := `
function stableJSON(v) {
  if (v === null || typeof v !== 'object') return JSON.stringify(v);
  if (Array.isArray(v)) return '[' + v.map(stableJSON).join(',') + ']';
  const keys = Object.keys(v).sort();
  return '{' + keys.map(k => JSON.stringify(k) + ':' + stableJSON(v[k])).join(',') + '}';
}
function hashEntry(value, deleted) {
  const s = (deleted ? 'D:' : 'V:') + stableJSON(value);
  let h1 = 0x811c9dc5, h2 = 0x9e3779b1;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    h1 = Math.imul(h1 ^ c, 0x01000193) >>> 0;
    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b) >>> 0;
  }
  return h1.toString(16).padStart(8, '0') + h2.toString(16).padStart(8, '0');
}
const cases = JSON.parse(process.argv[1]);
console.log(JSON.stringify(cases.map(c => hashEntry(c.deleted ? null : c.value, c.deleted))));
`
	cases := []struct {
		Value   any  `json:"value"`
		Deleted bool `json:"deleted"`
	}{
		{Value: nil, Deleted: true},
		{Value: "ignored", Deleted: true},
		{Value: "hello <world> & \"friends\"\n\t\x01", Deleted: false},
		{Value: map[string]any{"z": 1, "a": []any{true, nil, 3.5, "😀"}, "\uE000": "bmp", "😀": "surrogate"}, Deleted: false},
		{Value: float64(0), Deleted: false},
		{Value: float64(42), Deleted: false},
	}
	payload, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", "-e", js, string(payload)).Output()
	if err != nil {
		t.Fatalf("node hash check failed: %v", err)
	}
	var want []string
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatalf("parse node output %q: %v", out, err)
	}
	for i, tc := range cases {
		got := RecordHash(tc.Value, tc.Deleted)
		if got != want[i] {
			t.Errorf("case %d hash mismatch: Go=%s JS=%s (value=%#v deleted=%v)", i, got, want[i], tc.Value, tc.Deleted)
		}
	}
}
