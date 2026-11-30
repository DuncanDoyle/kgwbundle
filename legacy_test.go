package kgwbundle

import (
	"os"
	"slices"
	"testing"
)

// TestMissing lists the format 1 inputs for a v0.1.1 manifest and none for
// format 1, also for a placeholder manifest.
func TestMissing(t *testing.T) {
	raw, err := os.ReadFile("testdata/manifest-v0.1.1.json")
	if err != nil {
		t.Fatal(err)
	}
	b := mustRead(t, tgz(t, file(ManifestFile, raw)))
	want := []string{InputNamespaces, InputEndpointSlices, InputBackendServices, InputServedKinds, InputGatewayAPICRDs, InputCheckProducer}
	if got := b.Missing(); !slices.Equal(got, want) {
		t.Errorf("format 0: Missing() = %v, want %v", got, want)
	}
	for _, m := range []Manifest{{FormatVersion: 1}, {FormatVersion: 1, Truncated: true}} {
		if got := mustRead(t, tgz(t, metadata(t, m)...)).Missing(); got != nil {
			t.Errorf("format 1 %+v: Missing() = %v", m, got)
		}
	}
}
