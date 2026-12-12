package kgwbundle

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// payloadBundle is a format 1 bundle with one ok JSON item per path.
func payloadBundle(t *testing.T, files map[string]string) *Bundle {
	t.Helper()
	m := Manifest{FormatVersion: 1}
	var entries []entry
	for p, body := range files {
		m.Items = append(m.Items, Item{Path: p, Size: int64(len(body)), ContentType: ContentJSON, Status: ItemOK})
		entries = append(entries, file(p, []byte(body)))
	}
	return mustRead(t, tgz(t, append(metadata(t, m), entries...)...))
}

// TestDecodeServed decodes served.json with the writer's field names.
func TestDecodeServed(t *testing.T) {
	body := `{"resources":[{"group":"","version":"v1","resource":"services","kind":"Service","namespaced":true}],` +
		`"failures":[{"group":"metrics.k8s.io","version":"v1beta1","status":"failed","reason":"503 ServiceUnavailable"}]}`
	b := payloadBundle(t, map[string]string{ServedPath: body})
	s, ev, reason := DecodeServed(b)
	if reason != "" || !ev.Usable {
		t.Fatalf("DecodeServed: %+v, %q", ev, reason)
	}
	want := Served{
		Resources: []ServedResource{{Version: "v1", Resource: "services", Kind: "Service", Namespaced: true}},
		Failures:  []DiscoveryFailure{{Group: "metrics.k8s.io", Version: "v1beta1", Status: ItemFailed, Reason: "503 ServiceUnavailable"}},
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("served = %+v, want %+v", s, want)
	}
	// The wire types encode back to the writer's bytes.
	if enc, _ := json.Marshal(s); string(enc) != body {
		t.Errorf("encoded %s, want %s", enc, body)
	}
}

// TestDecodeCRDs decodes crds.json; bundleVersion and channel are optional.
func TestDecodeCRDs(t *testing.T) {
	body := `{"crds":[{"name":"gateways.gateway.networking.k8s.io","servedVersions":["v1","v1beta1"],"bundleVersion":"v1.4.0","channel":"standard"},` +
		`{"name":"tcproutes.gateway.networking.k8s.io","servedVersions":[],"clippedAnnotations":["gateway.networking.k8s.io/bundle-version"]}]}`
	b := payloadBundle(t, map[string]string{CRDsPath: body})
	c, ev, reason := DecodeCRDs(b)
	if reason != "" || !ev.Usable {
		t.Fatalf("DecodeCRDs: %+v, %q", ev, reason)
	}
	want := CRDs{CRDs: []CRD{
		{Name: "gateways.gateway.networking.k8s.io", ServedVersions: []string{"v1", "v1beta1"}, BundleVersion: "v1.4.0", Channel: "standard"},
		{Name: "tcproutes.gateway.networking.k8s.io", ServedVersions: []string{}, ClippedAnnotations: []string{BundleVersionAnnotation}},
	}}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("crds = %+v, want %+v", c, want)
	}
	if enc, _ := json.Marshal(c); string(enc) != body {
		t.Errorf("encoded %s, want %s", enc, body)
	}
}

// TestDecodeCheckProducer reads only the producer of the check report; a
// report without one is usable evidence with a nil producer.
func TestDecodeCheckProducer(t *testing.T) {
	with := `{"schemaVersion":"v","kind":"Check","item":{"context":"c","installs":[],"producer":{"kgwctl":"v0.2.0","snellius":"v0.9.0"}}}`
	without := `{"schemaVersion":"v","kind":"Check","item":{"context":"c","installs":[]}}`
	for _, tc := range []struct {
		name, body string
		want       *Producer
	}{
		{"producer", with, &Producer{Kgwctl: "v0.2.0", Snellius: "v0.9.0", Module: Unknown, Registry: Unknown}},
		{"no producer", without, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := payloadBundle(t, map[string]string{CheckPath: tc.body})
			p, ev, reason := DecodeCheckProducer(b)
			if reason != "" || !ev.Usable {
				t.Fatalf("DecodeCheckProducer: %+v, %q", ev, reason)
			}
			if !reflect.DeepEqual(p, tc.want) {
				t.Errorf("producer = %+v, want %+v", p, tc.want)
			}
		})
	}
}

// TestDecodeClusterFilesGaps checks that the helpers apply the evidence rule
// and the shared JSON limits: absent, undecodable or the wrong type is a
// reason, never a panic or a partial value.
func TestDecodeClusterFilesGaps(t *testing.T) {
	deep := strings.Repeat("[", 200) + strings.Repeat("]", 200)
	b := payloadBundle(t, map[string]string{ServedPath: `{"resources":` + deep + `}`, CRDsPath: `{"crds":"x"}`, CheckPath: `{"item":` + deep + `}`})
	if s, ev, reason := DecodeServed(b); reason != ReasonUndecodable || !errors.Is(ev.Err, ErrDepth) || s.Resources != nil {
		t.Errorf("deep served: %+v, %+v, %q", s, ev, reason)
	}
	if c, ev, reason := DecodeCRDs(b); reason != ReasonUndecodable || ev.Err == nil || c.CRDs != nil {
		t.Errorf("crds of the wrong type: %+v, %+v, %q", c, ev, reason)
	}
	if p, _, reason := DecodeCheckProducer(b); reason != ReasonUndecodable || p != nil {
		t.Errorf("deep check report: %+v, %q", p, reason)
	}
	empty := mustRead(t, tgz(t, metadata(t, Manifest{FormatVersion: 1})...))
	if _, _, reason := DecodeServed(empty); reason != ReasonNoRecord {
		t.Errorf("no served.json: %q", reason)
	}
	if _, _, reason := DecodeCRDs(empty); reason != ReasonNoRecord {
		t.Errorf("no crds.json: %q", reason)
	}
	if p, _, reason := DecodeCheckProducer(empty); reason != ReasonNoRecord || p != nil {
		t.Errorf("no check report: %+v, %q", p, reason)
	}
}

// TestDecodeClusterFilesShape checks that a payload that decodes but lacks the
// required shape is a gap, and that explicit empty lists and a report without
// a producer stay usable.
func TestDecodeClusterFilesShape(t *testing.T) {
	decoders := map[string]func(*Bundle) (Evidence, Reason){
		ServedPath: func(b *Bundle) (Evidence, Reason) { _, ev, r := DecodeServed(b); return ev, r },
		CRDsPath:   func(b *Bundle) (Evidence, Reason) { _, ev, r := DecodeCRDs(b); return ev, r },
		CheckPath:  func(b *Bundle) (Evidence, Reason) { _, ev, r := DecodeCheckProducer(b); return ev, r },
	}
	cases := []struct {
		name, path, body string
		usable           bool
	}{
		{"served empty lists", ServedPath, `{"resources":[],"failures":[]}`, true},
		{"served object", ServedPath, `{}`, false},
		{"served null", ServedPath, `null`, false},
		{"served null failures", ServedPath, `{"resources":[],"failures":null}`, false},
		{"served core resource", ServedPath, `{"resources":[{"group":"","version":"v1","resource":"pods","kind":"Pod","namespaced":false}],"failures":[]}`, true},
		{"served resource without kind", ServedPath, `{"resources":[{"group":"","version":"v1","resource":"pods","namespaced":true}],"failures":[]}`, false},
		{"served resource without namespaced", ServedPath, `{"resources":[{"group":"","version":"v1","resource":"pods","kind":"Pod"}],"failures":[]}`, false},
		{"served resource without group", ServedPath, `{"resources":[{"version":"v1","resource":"pods","kind":"Pod","namespaced":true}],"failures":[]}`, false},
		{"served failure without status", ServedPath, `{"resources":[],"failures":[{"group":"g","version":"v1","reason":"r"}]}`, false},
		{"crds empty list", CRDsPath, `{"crds":[]}`, true},
		{"crds object", CRDsPath, `{}`, false},
		{"crds null", CRDsPath, `null`, false},
		{"crd without name", CRDsPath, `{"crds":[{"servedVersions":[]}]}`, false},
		{"crd without served versions", CRDsPath, `{"crds":[{"name":"x"}]}`, false},
		{"legacy check report", CheckPath, `{"kind":"Check","item":{"installs":[]}}`, true},
		{"check object", CheckPath, `{}`, false},
		{"check empty item", CheckPath, `{"kind":"Check","item":{}}`, false},
		{"check null installs", CheckPath, `{"kind":"Check","item":{"installs":null}}`, false},
		{"check null", CheckPath, `null`, false},
		{"check wrong kind", CheckPath, `{"kind":"Other","item":{"installs":[],"producer":{"kgwctl":"v","snellius":"v"}}}`, false},
		{"check null item", CheckPath, `{"kind":"Check","item":null}`, false},
		{"check producer without fields", CheckPath, `{"kind":"Check","item":{"installs":[],"producer":{}}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev, reason := decoders[tc.path](payloadBundle(t, map[string]string{tc.path: tc.body}))
			if tc.usable {
				if reason != "" || !ev.Usable {
					t.Errorf("%+v, %q; want usable", ev, reason)
				}
				return
			}
			if reason != ReasonInvalidPayload || ev.Usable || ev.Data != nil || !errors.Is(ev.Err, ErrInvalidPayload) {
				t.Errorf("%+v, %q; want %q", ev, reason, ReasonInvalidPayload)
			}
		})
	}
}

// TestScopeOutsideBound decodes the scope's outside-bound list; a v0.1.1
// manifest has none.
func TestScopeOutsideBound(t *testing.T) {
	m := Manifest{FormatVersion: 1, Scope: Scope{Namespace: "team-a", OutsideBound: []string{"team-c"}, OutsideBoundOmitted: 2}}
	b := mustRead(t, tgz(t, metadata(t, m)...))
	if s := b.Manifest().Scope; !reflect.DeepEqual(s.OutsideBound, []string{"team-c"}) || s.OutsideBoundOmitted != 2 {
		t.Errorf("scope = %+v", s)
	}
	// A cut of the list is a manifest cut; the list alone is not.
	if st := b.Metadata(ManifestFile); !st.Clipped {
		t.Errorf("outsideBoundOmitted 2: manifest %+v, want clipped", st)
	}
	if raw := string(manifestJSON(t, m)); !strings.Contains(raw, `"outsideBound": [`) || !strings.Contains(raw, `"outsideBoundOmitted": 2`) {
		t.Errorf("manifest JSON lacks the outside-bound keys:\n%s", raw)
	}
	m.Scope.OutsideBoundOmitted = 0
	if st := mustRead(t, tgz(t, metadata(t, m)...)).Metadata(ManifestFile); st.Clipped {
		t.Errorf("outsideBound without omission: manifest %+v, want whole", st)
	}
	raw, err := os.ReadFile("testdata/manifest-v0.1.1.json")
	if err != nil {
		t.Fatal(err)
	}
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		t.Fatal(err)
	}
	if s := e.Item.Scope; s.OutsideBound != nil || s.OutsideBoundOmitted != 0 {
		t.Errorf("v0.1.1 scope = %+v", s)
	}
}
