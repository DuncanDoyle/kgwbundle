package kgwbundle

import (
	"fmt"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// heapObjects is the runtime metric for the bytes of live and unswept heap objects.
const heapObjects = "/memory/classes/heap/objects:bytes"

// peakHeap runs fn and returns the highest heap object bytes sampled while it
// ran, less the heap before it, so data fn reads counts as already resident.
func peakHeap(fn func()) uint64 {
	runtime.GC()
	s := []metrics.Sample{{Name: heapObjects}}
	metrics.Read(s)
	base := s[0].Value.Uint64()
	var peak atomic.Uint64
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s := []metrics.Sample{{Name: heapObjects}}
		for !stop.Load() {
			metrics.Read(s)
			if v := s[0].Value.Uint64(); v > peak.Load() {
				peak.Store(v)
			}
			time.Sleep(20 * time.Microsecond)
		}
	}()
	fn()
	stop.Store(true)
	wg.Wait()
	if p := peak.Load(); p > base {
		return p - base
	}
	return 0
}

// yamlShapes return a document of at most about n estimated YAML nodes, in
// the shapes that cost the most heap per estimated node.
var yamlShapes = map[string]func(n int64) []byte{
	// Mappings of MaxMappingKeys short keys each.
	"wide mappings": func(n int64) []byte {
		var b strings.Builder
		w := DefaultYAMLLimits.MaxMappingKeys
		for m := 0; int64((m+1)*(w*2+2)) < n-8; m++ {
			fmt.Fprintf(&b, "m%d:\n", m)
			for k := range w {
				fmt.Fprintf(&b, "  k%d: v\n", k)
			}
		}
		return []byte(b.String())
	},
	// A sequence of one-key mappings: four estimated nodes each.
	"one-key mappings": func(n int64) []byte { return []byte(strings.Repeat("- a: b\n", int(n/4-1))) },
	"empty mappings":   func(n int64) []byte { return []byte(strings.Repeat("- {}\n", int(n/5-1))) },
	"scalars":          func(n int64) []byte { return []byte(strings.Repeat("- a\n", int(n/3-1))) },
}

// jsonShapes return a document of at most n scanJSON nodes.
var jsonShapes = map[string]func(n int64) []byte{
	"scalars":         func(n int64) []byte { return []byte("[" + strings.Repeat("1,", int(n-2)) + "1]") },
	"empty objects":   func(n int64) []byte { return []byte("[" + strings.Repeat("{},", int(n-2)) + "{}]") },
	"empty arrays":    func(n int64) []byte { return []byte("[" + strings.Repeat("[],", int(n-2)) + "[]]") },
	"one-key objects": func(n int64) []byte { return []byte("[" + strings.Repeat(`{"a":1},`, int((n-1)/3-1)) + `{"a":1}]`) },
	"wide objects": func(n int64) []byte {
		var b strings.Builder
		b.WriteString("[")
		for range n/2049 - 1 {
			b.WriteString("{")
			for k := range 1024 {
				fmt.Fprintf(&b, `"k%d":1,`, k)
			}
			b.WriteString(`"z":1},`)
		}
		b.WriteString("{}]")
		return []byte(b.String())
	},
	"long string": func(int64) []byte { return []byte(`"` + strings.Repeat("a", MaxPayloadSize-2) + `"`) },
}

// peakBudget is the peak heap one payload decode may take (D-039).
const peakBudget = 256 << 20

// TestDecodeMemory decodes into an any the largest document of each shape
// that the default limits admit, and logs the measured peak heap with the
// input resident. JSON must stay within peakBudget. The YAML numbers are
// logged for the YAML budget decision (R12), with writer-shaped 16Mi Pod and
// Event lists.
func TestDecodeMemory(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures heap at the node budgets; the race detector inflates it")
	}
	measure := func(name string, data []byte, yaml bool, l DecodeLimits) uint64 {
		t.Helper()
		var v any
		var err error
		peak := peakHeap(func() {
			if yaml {
				err = DecodeYAML(data, &v, l)
			} else {
				err = DecodeJSON(data, &v, l)
			}
			runtime.KeepAlive(v)
		})
		var nodes int64
		if yaml {
			nodes = yamlEstimate(data)
		} else {
			nodes = jsonNodes(data)
		}
		t.Logf("%-24s %9d bytes %8d nodes  peak %4d MiB", name, len(data), nodes, peak>>20)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		return peak
	}
	for name, shape := range jsonShapes {
		if peak := measure("json "+name, shape(DefaultJSONLimits.MaxNodes), false, DefaultJSONLimits); peak > peakBudget {
			t.Errorf("json %s: peak heap %d MiB, budget %d MiB", name, peak>>20, peakBudget>>20)
		}
	}
	for name, shape := range yamlShapes {
		measure("yaml "+name, shape(DefaultYAMLLimits.MaxNodes), true, DefaultYAMLLimits)
	}
	const size = 16 << 20
	pods := fill("apiVersion: v1\nitems:\n", podYAML, "kind: List\nmetadata: {}\n", size, podArgs)
	events := fill("apiVersion: v1\nitems:\n", eventYAML, "kind: List\nmetadata: {}\n", size, func(i int) []any { return []any{i, i} })
	certs := fill(`{"certificates":[`, certJSON+",", `{}]}`, size, func(i int) []any { return []any{i, i} })
	unbounded := DefaultYAMLLimits
	unbounded.MaxNodes = 1 << 40
	measure("yaml pods 16Mi", pods, true, unbounded)
	measure("yaml events 16Mi", events, true, unbounded)
	measure("json certs 16Mi", certs, false, DefaultJSONLimits)
	t.Logf("nodes per KiB: pods %.1f, events %.1f, certs %.1f",
		float64(yamlEstimate(pods))*1024/float64(len(pods)), float64(yamlEstimate(events))*1024/float64(len(events)),
		float64(jsonNodes(certs))*1024/float64(len(certs)))
}

// TestYAMLBudgetCandidates logs the peak heap of the YAML shapes at lower
// node budgets, for the YAML budget decision (R12).
func TestYAMLBudgetCandidates(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures heap at candidate budgets")
	}
	for _, n := range []int64{768 << 10, 896 << 10, 1 << 20, 1434 << 10} {
		l := DefaultYAMLLimits
		l.MaxNodes = n
		for name, shape := range yamlShapes {
			var v any
			var err error
			data := shape(n)
			peak := peakHeap(func() { err = DecodeYAML(data, &v, l); runtime.KeepAlive(v) })
			t.Logf("budget %8d  %-17s %9d bytes  peak %4d MiB  %v", n, name, len(data), peak>>20, err)
		}
	}
}

// podArgs are the fill arguments of podYAML for Pod i.
func podArgs(i int) []any {
	return []any{i, i % 1000, i % 250, i / 250 % 250, i % 250, i / 250 % 250, i % 250}
}
