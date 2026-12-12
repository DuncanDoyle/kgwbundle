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
			// Only the current writer records the producing build and the install UID.
			wantModule, wantRegistry, wantUID := Unknown, Unknown, Unknown
			if tc.name == "clean" {
				wantModule, wantRegistry, wantUID = "github.com/DuncanDoyle/kgwctl", RegistryStock, controllerUID(t, b, "install/kgateway-system/kgateway.yaml")
			}
			if p := r.Producer; p != nil && (p.Module != wantModule || p.Registry != wantRegistry) {
				t.Errorf("producer = %+v, want module %q, registry %q", p, wantModule, wantRegistry)
			}
			if len(r.Installs) == 1 && r.Installs[0].UID != wantUID {
				t.Errorf("install uid = %q, want %q", r.Installs[0].UID, wantUID)
			}
		})
	}
}

// controllerUID is the metadata.uid of the archived controller copy at path.
func controllerUID(t *testing.T, b *Bundle, path string) string {
	t.Helper()
	var obj struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
	}
	if _, reason := DecodeEvidence(b, path, ContentObject, &obj); reason != "" || obj.Metadata.UID == "" {
		t.Fatalf("%s: uid %q, %q", path, obj.Metadata.UID, reason)
	}
	return obj.Metadata.UID
}

// TestDecodeCheckProducerFacts reads the producing module and registry
// leniently: a missing or malformed value is Unknown, and the report stays
// usable with its findings and counts.
func TestDecodeCheckProducerFacts(t *testing.T) {
	report := func(producer string) string {
		return `{"schemaVersion":"kgwctl.kgateway.dev/v1alpha2","kind":"Check","item":{"generatedAt":"2026-01-02T03:04:05Z",` +
			`"installs":[{"install":{"id":"ns.kgw","namespace":"ns","name":"kgw"},"state":"degraded","counts":` + oneWarning +
			`,"findings":[` + warning("") + `]}],"producer":{"kgwctl":"v0.3.0","snellius":"v0.10.0"` + producer + `}}}`
	}
	const kgwctl = "github.com/DuncanDoyle/kgwctl"
	for _, tc := range []struct {
		name, producer          string
		wantModule, wantRegKind string
	}{
		{"stock", `,"module":"` + kgwctl + `","registry":"stock"`, kgwctl, RegistryStock},
		{"custom", `,"module":"example.test/vendorctl","registry":"custom"`, "example.test/vendorctl", RegistryCustom},
		{"missing", ``, Unknown, Unknown},
		{"module a number", `,"module":5,"registry":"stock"`, Unknown, RegistryStock},
		{"module empty", `,"module":"","registry":"stock"`, Unknown, RegistryStock},
		{"module null", `,"module":null,"registry":"stock"`, Unknown, RegistryStock},
		{"module redacted", `,"module":"[redacted]","registry":"stock"`, Unknown, RegistryStock},
		{"registry unknown value", `,"module":"` + kgwctl + `","registry":"vendor"`, kgwctl, Unknown},
		{"registry in upper case", `,"module":"` + kgwctl + `","registry":"STOCK"`, kgwctl, Unknown},
		{"registry an object", `,"module":"` + kgwctl + `","registry":{}`, kgwctl, Unknown},
		{"registry in two cases", `,"module":"` + kgwctl + `","registry":"stock","Registry":"stock"`, Unknown, Unknown},
		{"module repeated", `,"module":"` + kgwctl + `","module":"` + kgwctl + `","registry":"stock"`, Unknown, Unknown},
		{"field names in another case", `,"Module":"` + kgwctl + `","REGISTRY":"stock"`, kgwctl, RegistryStock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := checkBundle(t, 1, report(tc.producer))
			r, ev, reason := DecodeCheck(b)
			if reason != "" || !ev.Usable {
				t.Fatalf("DecodeCheck: %+v, %q", ev, reason)
			}
			want := &Producer{Kgwctl: "v0.3.0", Snellius: "v0.10.0", Module: tc.wantModule, Registry: tc.wantRegKind}
			if !reflect.DeepEqual(r.Producer, want) {
				t.Errorf("DecodeCheck producer = %+v, want %+v", r.Producer, want)
			}
			if p, _, reason := DecodeCheckProducer(b); reason != "" || !reflect.DeepEqual(p, want) {
				t.Errorf("DecodeCheckProducer = %+v, %q; want %+v", p, reason, want)
			}
			if fs, _, _ := DecodeCheckFindings(b); len(fs) != 1 || r.Installs[0].Counts != (FindingCounts{Warning: 1}) {
				t.Errorf("findings %+v, install %+v; want the warning kept", fs, r.Installs[0])
			}
		})
	}
}

// TestDecodeCheckInstallUID reads each install's controller UID leniently:
// a missing or malformed value is Unknown, and the install keeps its
// findings and counts.
func TestDecodeCheckInstallUID(t *testing.T) {
	report := func(uid string) string {
		return `{"schemaVersion":"kgwctl.kgateway.dev/v1alpha2","kind":"Check","item":{"generatedAt":"2026-01-02T03:04:05Z",` +
			`"installs":[{"install":{"id":"ns.kgw","namespace":"ns","name":"kgw"` + uid + `},"state":"degraded","counts":` + oneWarning +
			`,"findings":[` + warning("") + `]}]}}`
	}
	const uid = "0b5c1a4e-2f1d-4c33-9a8e-1f2d3c4b5a69"
	for _, tc := range []struct {
		name, uid, format string
		want              string
	}{
		{"recorded", `,"uid":"` + uid + `"`, "", uid},
		{"in another case", `,"UID":"` + uid + `"`, "", uid},
		{"missing", ``, "", Unknown},
		{"empty", `,"uid":""`, "", Unknown},
		{"null", `,"uid":null`, "", Unknown},
		{"a number", `,"uid":5`, "", Unknown},
		{"a list", `,"uid":["` + uid + `"]`, "", Unknown},
		{"redacted", `,"uid":"[redacted]"`, "", Unknown},
		{"in two cases", `,"uid":"` + uid + `","Uid":"` + uid + `"`, "", Unknown},
		{"repeated", `,"uid":"` + uid + `","uid":"` + uid + `"`, "", Unknown},
		{"format 0", ``, "v1alpha1", Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format, body := 1, report(tc.uid)
			if tc.format != "" {
				format, body = 0, checkReport(tc.format, oneWarning, warning(""))
			}
			r, ev, reason := DecodeCheck(checkBundle(t, format, body))
			if reason != "" || !ev.Usable || len(r.Installs) != 1 {
				t.Fatalf("DecodeCheck: %+v, %+v, %q", r, ev, reason)
			}
			in := r.Installs[0]
			if in.UID != tc.want {
				t.Errorf("uid = %q, want %q", in.UID, tc.want)
			}
			if in.Counts != (FindingCounts{Warning: 1}) || in.State != "degraded" || len(in.Findings) != 1 || in.ID != "ns.kgw" {
				t.Errorf("install = %+v, want its warning kept", in)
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

// TestCheckReportShape flattens the shape; compare, the producer module and
// registry and the install uid are its only lenient fields.
func TestCheckReportShape(t *testing.T) {
	s := CheckReportShape()
	for path, want := range map[string]string{
		"":                                 "object",
		".installs[].findings[].resource":  "object?",
		".installs[].findings[].compare":   "lenient",
		".installs[].counts.warning":       "integer",
		".observation.observed[].evidence": "any object",
		".producer.module":                 "lenient",
		".producer.registry":               "lenient",
		".installs[].install.uid":          "lenient",
	} {
		if s[path] != want {
			t.Errorf("%q = %q, want %q", path, s[path], want)
		}
	}
	for path, kind := range s {
		switch path {
		case ".installs[].findings[].compare", ".producer.module", ".producer.registry", ".installs[].install.uid":
			continue
		}
		if kind == "lenient" {
			t.Errorf("%q is lenient", path)
		}
	}
}
