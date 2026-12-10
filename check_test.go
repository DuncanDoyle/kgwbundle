package kgwbundle

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// checkBundle is a bundle of the given format with report at CheckPath.
func checkBundle(t *testing.T, format int, report string) *Bundle {
	t.Helper()
	m := Manifest{FormatVersion: format, Items: []Item{{Path: CheckPath, Size: int64(len(report)), ContentType: ContentJSON, Status: ItemOK}}}
	b := mustRead(t, tgz(t, append(metadata(t, m), file(CheckPath, []byte(report)))...))
	if b.Manifest().FormatVersion != format {
		t.Fatalf("format = %d, want %d", b.Manifest().FormatVersion, format)
	}
	return b
}

// checkReport is a Check envelope of schema v around one install.
func checkReport(v, counts, findings string) string {
	return `{"schemaVersion":"kgwctl.kgateway.dev/` + v + `","kind":"Check","item":{"generatedAt":"2026-01-02T03:04:05Z",` +
		`"installs":[{"install":{"id":"ns.kgw","namespace":"ns","name":"kgw"},"state":"degraded","counts":` + counts +
		`,"findings":[` + findings + `]}]}}`
}

const oneWarning = `{"error":0,"warning":1,"info":0}`

// warning is a KGWUI-005 warning on a Deployment with extra fields, compare among them.
func warning(extra string) string {
	f := `{"id":"f1","code":"KGWUI-005","severity":"warning","resource":{"group":"apps","kind":"Deployment","namespace":"ns","name":"kgw"},"message":"m"`
	if extra != "" {
		f += "," + extra
	}
	return f + "}"
}

var wantWarning = RecordedFinding{Install: "ns.kgw", ID: "f1", Code: "KGWUI-005", Severity: SeverityWarning,
	Resource: &ResourceRef{Group: "apps", Kind: "Deployment", Namespace: "ns", Name: "kgw"}, Message: "m"}

// TestDecodeCheckFixtures reads the recorded report of a format 0 bundle
// (kgwctl v0.1.1), a v0.2.x writer and the current writer: usable, no findings.
func TestDecodeCheckFixtures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		producer bool
	}{{"v0.1.1", false}, {"v0.2.x", true}, {"clean", true}} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(writerDir, tc.name+".tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			b := mustRead(t, data)
			r, ev, reason := DecodeCheck(b)
			if reason != "" || !ev.Usable || r.SchemaVersion != "kgwctl.kgateway.dev/v1alpha2" || r.GeneratedAt.IsZero() || len(r.Item) == 0 {
				t.Fatalf("DecodeCheck: %+v, %+v, %q", r, ev, reason)
			}
			if (r.Producer != nil) != tc.producer || len(r.Installs) != 1 || r.Installs[0].ID != "kgateway-system.kgateway" {
				t.Errorf("report = %+v", r)
			}
			if fs, _, reason := DecodeCheckFindings(b); reason != "" || len(fs) != 0 {
				t.Errorf("findings = %+v, %q", fs, reason)
			}
		})
	}
}

// TestDecodeCheckCompareFixture reads a writer-produced KGWUI-005 whose
// compare key and reason survived the pattern pass.
func TestDecodeCheckCompareFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(writerDir, "check-compare.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	fs, _, reason := DecodeCheckFindings(mustRead(t, data))
	i := slices.IndexFunc(fs, func(f RecordedFinding) bool { return f.Code == "KGWUI-005" })
	if reason != "" || i < 0 {
		t.Fatalf("findings %+v, %q; want a KGWUI-005", fs, reason)
	}
	if f := fs[i]; f.Severity != SeverityError || f.CompareState != ComparePresent || f.CompareKey == "" || LabelRewritten(f.CompareKey) {
		t.Errorf("finding %+v, want an error with a usable compare key", f)
	}
}

// TestDecodeCheckFindings types the findings and the state of their
// comparison data. A bad compare is unusable; the finding, its install's
// counts and the report's verdict stay.
func TestDecodeCheckFindings(t *testing.T) {
	present := func(key, reason string) RecordedFinding {
		f := wantWarning
		f.CompareState, f.CompareKey, f.CompareReason = ComparePresent, key, reason
		return f
	}
	state := func(s CompareState) RecordedFinding {
		f := wantWarning
		f.CompareState = s
		return f
	}
	for _, tc := range []struct {
		name   string
		format int
		schema string
		extra  string
		want   RecordedFinding
	}{
		{"format 0, no compare", 0, "v1alpha1", "", state(CompareAbsent)},
		{"v0.2.x, no compare", 1, "v1alpha2", "", state(CompareAbsent)},
		{"compare", 1, "v1alpha2", `"compare":{"key":"k1","reason":"r1"}`, present("k1", "r1")},
		{"compare without reason", 1, "v1alpha2", `"compare":{"key":"k1"}`, present("k1", "")},
		{"compare with an unknown field", 1, "v1alpha2", `"compare":{"key":"k1","reason":"r1","future":[1]}`, present("k1", "r1")},
		{"key rewritten by redaction", 1, "v1alpha2", `"compare":{"key":"k1|token=[redacted]","reason":"r1"}`, state(CompareUnusable)},
		{"reason rewritten by redaction", 1, "v1alpha2", `"compare":{"key":"k1","reason":"[redacted]"}`, state(CompareUnusable)},
		{"compare null", 1, "v1alpha2", `"compare":null`, state(CompareUnusable)},
		{"compare without key", 1, "v1alpha2", `"compare":{"reason":"r1"}`, state(CompareUnusable)},
		{"compare with an empty key", 1, "v1alpha2", `"compare":{"key":"","reason":"r1"}`, state(CompareUnusable)},
		{"key a number", 1, "v1alpha2", `"compare":{"key":5,"reason":"r1"}`, state(CompareUnusable)},
		{"key null", 1, "v1alpha2", `"compare":{"key":null,"reason":"r1"}`, state(CompareUnusable)},
		{"reason an object", 1, "v1alpha2", `"compare":{"key":"k1","reason":{}}`, state(CompareUnusable)},
		{"reason null", 1, "v1alpha2", `"compare":{"key":"k1","reason":null}`, state(CompareUnusable)},
		{"compare a string", 1, "v1alpha2", `"compare":"k1"`, state(CompareUnusable)},
		{"compare a list", 1, "v1alpha2", `"compare":[]`, state(CompareUnusable)},
		{"key in two cases", 1, "v1alpha2", `"compare":{"key":"k1","Key":"k2"}`, state(CompareUnusable)},
		{"compare repeated", 1, "v1alpha2", `"compare":{"key":"k1"},"compare":{"key":"k1"}`, state(CompareUnusable)},
		{"compare in two cases", 1, "v1alpha2", `"compare":{"key":"k1"},"Compare":{"key":"k2"}`, state(CompareUnusable)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := checkBundle(t, tc.format, checkReport(tc.schema, oneWarning, warning(tc.extra)))
			fs, ev, reason := DecodeCheckFindings(b)
			if reason != "" || !ev.Usable {
				t.Fatalf("DecodeCheckFindings: %+v, %q", ev, reason)
			}
			if len(fs) != 1 || !reflect.DeepEqual(fs[0], tc.want) {
				t.Fatalf("findings = %+v, want %+v", fs, tc.want)
			}
			r, _, _ := DecodeCheck(b)
			if in := r.Installs[0]; in.Counts != (FindingCounts{Warning: 1}) || in.State != "degraded" || len(in.Findings) != 1 {
				t.Errorf("install = %+v, want its warning kept", in)
			}
		})
	}
}

// TestDecodeCheckFindingsOrder keeps report order across installs, each
// finding naming its own install.
func TestDecodeCheckFindingsOrder(t *testing.T) {
	rep := `{"schemaVersion":"kgwctl.kgateway.dev/v1alpha2","kind":"Check","item":{"installs":[` +
		`{"install":{"id":"a.x"},"counts":{"error":1,"warning":0,"info":0},"findings":[{"id":"1","severity":"error"}]},` +
		`{"install":{"id":"b.y"},"counts":{"error":0,"warning":0,"info":1},"findings":[{"id":"2","severity":"info","compare":{"key":"k"}}]}]}}`
	fs, _, reason := DecodeCheckFindings(checkBundle(t, 1, rep))
	want := []RecordedFinding{
		{Install: "a.x", ID: "1", Severity: SeverityError, CompareState: CompareAbsent},
		{Install: "b.y", ID: "2", Severity: SeverityInfo, CompareState: ComparePresent, CompareKey: "k"},
	}
	if reason != "" || !reflect.DeepEqual(fs, want) {
		t.Errorf("findings = %+v, %q; want %+v", fs, reason, want)
	}
}

// TestDecodeCheckInvalid refuses a report that fails validation, and a
// missing one; neither gives findings.
func TestDecodeCheckInvalid(t *testing.T) {
	for _, tc := range []struct{ name, report, err string }{
		{"not a Check", `{"schemaVersion":"kgwctl.kgateway.dev/v1alpha2","kind":"Other","item":{"installs":[]}}`, "kind"},
		{"no schema version", `{"kind":"Check","item":{"installs":[]}}`, "schema version"},
		{"unknown severity", checkReport("v1alpha2", oneWarning, `{"id":"f","severity":"fatal"}`), `severity "fatal"`},
		{"counts off", checkReport("v1alpha2", `{"error":0,"warning":0,"info":0}`, warning("")), "counts"},
		{"code not a string", checkReport("v1alpha2", oneWarning, `{"id":"f","severity":"warning","code":5}`), "code"},
		{"findings in two cases", `{"schemaVersion":"kgwctl.kgateway.dev/v1alpha2","kind":"Check","item":{"installs":[{"counts":` + oneWarning +
			`,"findings":[` + warning("") + `],"Findings":[]}]}}`, "repeats"},
		{"unknown field repeated", checkReport("v1alpha2", oneWarning, warning(`"x":1,"x":2`)), `"x" repeats`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := checkBundle(t, 1, tc.report)
			fs, ev, reason := DecodeCheckFindings(b)
			if reason != ReasonInvalidPayload || ev.Usable || fs != nil || !errors.Is(ev.Err, ErrInvalidPayload) || !strings.Contains(ev.Err.Error(), tc.err) {
				t.Errorf("%+v, %+v, %q; want %q with %q", fs, ev, reason, ReasonInvalidPayload, tc.err)
			}
		})
	}
	empty := mustRead(t, tgz(t, metadata(t, Manifest{FormatVersion: 1})...))
	if fs, _, reason := DecodeCheckFindings(empty); reason != ReasonNoRecord || fs != nil {
		t.Errorf("missing report: %+v, %q", fs, reason)
	}
}

// TestCheckReportShape flattens the shape with compare as its only lenient field.
func TestCheckReportShape(t *testing.T) {
	s := CheckReportShape()
	for path, want := range map[string]string{
		"":                                 "object",
		".installs[].findings[].resource":  "object?",
		".installs[].findings[].compare":   "lenient",
		".installs[].counts.warning":       "integer",
		".observation.observed[].evidence": "any object",
	} {
		if s[path] != want {
			t.Errorf("%q = %q, want %q", path, s[path], want)
		}
	}
	for path, kind := range s {
		if kind == "lenient" && path != ".installs[].findings[].compare" {
			t.Errorf("%q is lenient", path)
		}
	}
}
