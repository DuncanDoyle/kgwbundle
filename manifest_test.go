package kgwbundle

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

type envelope struct {
	SchemaVersion string   `json:"schemaVersion"`
	Kind          string   `json:"kind"`
	Item          Manifest `json:"item"`
}

// TestDecodeLegacyManifest decodes a manifest written by kgwctl v0.1.1, which
// has no formatVersion and so reads as format 0.
func TestDecodeLegacyManifest(t *testing.T) {
	b, err := os.ReadFile("testdata/manifest-v0.1.1.json")
	if err != nil {
		t.Fatal(err)
	}
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	m := e.Item
	if e.Kind != "BundleManifest" {
		t.Errorf("kind = %q", e.Kind)
	}
	if m.FormatVersion != 0 {
		t.Errorf("FormatVersion = %d, want 0", m.FormatVersion)
	}
	if m.MemberLimit != (MemberLimit{}) {
		t.Errorf("MemberLimit = %+v, want zero", m.MemberLimit)
	}
	if m.Build.Version != "v0.1.1" || m.Finalization != "complete" || len(m.Flags) != 2 || *m.Flags[0].Value != "5m" || m.Flags[1].Value != nil {
		t.Errorf("header fields: %+v %q %+v", m.Build, m.Finalization, m.Flags)
	}
	if want := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC); !m.Start.Equal(want) || m.Window.Tail != 1000 {
		t.Errorf("start %v, window %+v", m.Start, m.Window)
	}
	in := m.Scope.Installs
	if len(in) != 1 || in[0].MetricsPort != 9092 || in[0].Discovery.Mode != "selectors" || in[0].Discovery.Unwatched[0] != "other" {
		t.Errorf("installs = %+v", in)
	}
	if len(m.Replicas) != 3 {
		t.Fatalf("replicas = %d", len(m.Replicas))
	}
	r := m.Replicas[0]
	if r.UID != "11111111-2222-3333-4444-555555555555" || r.Phase != "Running" || r.Role != "controller" ||
		r.Containers[0].Restarts != 1 || !r.MetricsPortDeclared || r.StartTime.IsZero() {
		t.Errorf("replica 0 = %+v", r)
	}
	if !m.Replicas[2].Terminating || m.Replicas[2].Phase != "Pending" {
		t.Errorf("replica 2 = %+v", m.Replicas[2])
	}
	if len(m.Collectors) != 4 || m.Collectors[0].Status != CollectorPartial || m.Collectors[3].Reason != "flag" {
		t.Errorf("collectors = %+v", m.Collectors)
	}
	if len(m.Items) != 5 {
		t.Fatalf("items = %d", len(m.Items))
	}
	log := m.Items[2]
	if log.Path != "proxies/gw/p-0/logs/envoy.log" || log.Status != ItemOK || log.Size != 18 ||
		log.Source != (Source{Namespace: "gw", Pod: "p-0", UID: "0b8a3c1e-5f1d-4b7a-9c2e-1d2f3a4b5c6d", Container: "envoy", Operation: "log", Identity: "verified"}) {
		t.Errorf("log item = %+v", log)
	}
	if m.Items[4].Status != ItemDisabled || m.Items[4].Reason != "no metrics port" {
		t.Errorf("omitted item = %+v", m.Items[4])
	}
	if len(m.Excluded) != 1 || m.Excluded[0] != (Exclusion{Kind: "gateway.networking.k8s.io/HTTPRoute", Reason: "scope", Count: 1}) {
		t.Errorf("excluded = %+v", m.Excluded)
	}
}

// TestLegacyManifestRoundTrip re-encodes the v0.1.1 manifest with the
// writer's encoder settings: the wire types keep every key, value and order.
func TestLegacyManifestRoundTrip(t *testing.T) {
	b, err := os.ReadFile("testdata/manifest-v0.1.1.json")
	if err != nil {
		t.Fatal(err)
	}
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(e); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), b) {
		t.Errorf("re-encoded manifest differs:\n%s", out.String())
	}
}

// TestMemberLimits pins the format 1 member limits.
func TestMemberLimits(t *testing.T) {
	if MaxMembers != 200000 || MaxPayloadMembers != 199996 || len(MetadataFiles) != 4 {
		t.Errorf("MaxMembers %d, MaxPayloadMembers %d, metadata %v", MaxMembers, MaxPayloadMembers, MetadataFiles)
	}
	if FormatVersion != 1 {
		t.Errorf("FormatVersion = %d", FormatVersion)
	}
}

// TestProxyInventory reads the proxy inventory outcome, and its absence, which
// tells a manifest without it from a successful empty list.
func TestProxyInventory(t *testing.T) {
	n := func(v int) *int { return &v }
	for _, tc := range []struct {
		pi    string
		want  *ProxyInventory
		valid bool
	}{
		{`{"status":"ok","replicas":0}`, &ProxyInventory{Status: ItemOK, Replicas: n(0)}, true},
		{`{"status":"denied","replicas":0}`, &ProxyInventory{Status: ItemDenied, Replicas: n(0)}, true},
		{`{"status":"ok","replicas":3}`, &ProxyInventory{Status: ItemOK, Replicas: n(3)}, true},
		{``, nil, false},
		// The success marker needs an explicit count: absent, null or negative is invalid.
		{`{"status":"ok"}`, &ProxyInventory{Status: ItemOK}, false},
		{`{"status":"ok","replicas":null}`, &ProxyInventory{Status: ItemOK}, false},
		{`{"status":"ok","replicas":-1}`, &ProxyInventory{Status: ItemOK, Replicas: n(-1)}, false},
		{`{"status":"","replicas":0}`, &ProxyInventory{Replicas: n(0)}, false},
		{`{"status":"skipped","replicas":0}`, &ProxyInventory{Status: ItemSkipped, Replicas: n(0)}, false},
		{`{"replicas":0}`, &ProxyInventory{Replicas: n(0)}, false},
	} {
		item := `{"formatVersion":1}`
		if tc.pi != "" {
			item = `{"formatVersion":1,"proxyInventory":` + tc.pi + `}`
		}
		b := mustRead(t, tgz(t, file(ManifestFile, []byte(`{"schemaVersion":"v1alpha1","kind":"BundleManifest","item":`+item+`}`))))
		got := b.Manifest().ProxyInventory
		if (got == nil) != (tc.want == nil) || got != nil && !reflect.DeepEqual(*got, *tc.want) {
			t.Errorf("%s: proxyInventory = %+v, want %+v", tc.pi, got, tc.want)
		}
		if got.Valid() != tc.valid {
			t.Errorf("%s: valid = %v, want %v", tc.pi, got.Valid(), tc.valid)
		}
	}
	// Written back, the outcome keeps a zero replica count.
	out, err := json.Marshal(Manifest{FormatVersion: 1, ProxyInventory: &ProxyInventory{Status: ItemOK, Replicas: n(0)}})
	if err != nil || !bytes.Contains(out, []byte(`"proxyInventory":{"status":"ok","replicas":0}`)) {
		t.Errorf("marshal = %s, %v", out, err)
	}
}
