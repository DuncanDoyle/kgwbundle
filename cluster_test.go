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
		`{"name":"tcproutes.gateway.networking.k8s.io","servedVersions":[]}]}`
	b := payloadBundle(t, map[string]string{CRDsPath: body})
	c, ev, reason := DecodeCRDs(b)
	if reason != "" || !ev.Usable {
		t.Fatalf("DecodeCRDs: %+v, %q", ev, reason)
	}
	want := CRDs{CRDs: []CRD{
		{Name: "gateways.gateway.networking.k8s.io", ServedVersions: []string{"v1", "v1beta1"}, BundleVersion: "v1.4.0", Channel: "standard"},
		{Name: "tcproutes.gateway.networking.k8s.io", ServedVersions: []string{}},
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
		{"producer", with, &Producer{Kgwctl: "v0.2.0", Snellius: "v0.9.0"}},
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

// TestScopeOutsideBound decodes the scope's outside-bound list; a v0.1.1
// manifest has none.
func TestScopeOutsideBound(t *testing.T) {
	m := Manifest{FormatVersion: 1, Scope: Scope{Namespace: "team-a", OutsideBound: []string{"team-c"}, OutsideBoundOmitted: 2}}
	b := mustRead(t, tgz(t, metadata(t, m)...))
	if s := b.Manifest().Scope; !reflect.DeepEqual(s.OutsideBound, []string{"team-c"}) || s.OutsideBoundOmitted != 2 {
		t.Errorf("scope = %+v", s)
	}
	if raw := string(manifestJSON(t, m)); !strings.Contains(raw, `"outsideBound": [`) || !strings.Contains(raw, `"outsideBoundOmitted": 2`) {
		t.Errorf("manifest JSON lacks the outside-bound keys:\n%s", raw)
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
