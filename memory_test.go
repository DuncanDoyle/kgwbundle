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

// heapNow reads heapObjects.
func heapNow() uint64 {
	s := []metrics.Sample{{Name: heapObjects}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// peakHeap runs fn and returns the highest heap object bytes seen while it
// ran, less the heap before it, so data fn reads counts as already resident.
// fn starts only once the sampler runs, and a last reading is taken as fn
// returns, before the result can be collected.
func peakHeap(fn func()) uint64 {
	runtime.GC()
	base := heapNow()
	var peak atomic.Uint64
	var stop atomic.Bool
	started := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		note := func() {
			if v := heapNow(); v > peak.Load() {
				peak.Store(v)
			}
		}
		note()
		close(started)
		// A short sleep, not a spin: a spinning sampler takes idle time from the GC and inflates the heap.
		for !stop.Load() {
			note()
			time.Sleep(20 * time.Microsecond)
		}
	})
	<-started
	fn()
	if v := heapNow(); v > peak.Load() {
		peak.Store(v)
	}
	stop.Store(true)
	wg.Wait()
	return max(peak.Load(), base) - base
}

// padded returns build(p) with the largest p that keeps it within size bytes,
// for a build that repeats p in count places.
func padded(size, count int, build func(p string) string) []byte {
	n := max((size-len(build("")))/count, 0)
	return []byte(build(strings.Repeat("a", n)))
}

// wideMappings is mappings of MaxMappingKeys keys up to about n estimated
// nodes, each value v.
func wideMappings(n int64, v string) string {
	var b strings.Builder
	w := DefaultYAMLLimits.MaxMappingKeys
	for m := 0; int64((m+1)*(w*2+2)) < n-8; m++ {
		fmt.Fprintf(&b, "m%d:\n", m)
		for k := range w {
			fmt.Fprintf(&b, "  k%d: v%s\n", k, v)
		}
	}
	return b.String()
}

// wideCount is the number of values wideMappings writes for n.
func wideCount(n int64) int {
	w := DefaultYAMLLimits.MaxMappingKeys
	return int((n - 8 - 1) / int64(w*2+2) * int64(w))
}

// yamlShapes are documents the default YAML limits admit: the most nodes in
// the shapes that cost the most heap per estimated node, and the most bytes
// alone or spread over the most nodes.
// Each is built when measured, so only that input is resident.
func yamlShapes() map[string]func() []byte {
	n, size := DefaultYAMLLimits.MaxNodes, int(DefaultYAMLLimits.MaxBytes)
	return map[string]func() []byte{
		"wide mappings":    func() []byte { return []byte(wideMappings(n, "")) },
		"one-key mappings": func() []byte { return []byte(strings.Repeat("- a: b\n", int(n/4-1))) },
		"empty mappings":   func() []byte { return []byte(strings.Repeat("- {}\n", int(n/5-1))) },
		"scalars":          func() []byte { return []byte(strings.Repeat("- a\n", int(n/3-1))) },
		// Byte-heavy: one scalar up to the byte cap.
		"long scalar":  func() []byte { return padded(size, 1, func(p string) string { return "a: " + p + "\n" }) },
		"binary":       func() []byte { return []byte("a: !!binary " + strings.Repeat("QUFB", (size-12)/4)) },
		"dq escapes":   func() []byte { return []byte(`a: "` + strings.Repeat(`\u00e9`, (size-6)/6) + `"`) },
		"sq quotes":    func() []byte { return []byte(`a: '` + strings.Repeat(`''`, (size-6)/2) + `'`) },
		"block scalar": func() []byte { return padded(size, 1, func(p string) string { return "a: |\n  " + p + "\n" }) },
		// Mixed: the node budget with the rest of the byte cap in the values.
		"wide mappings, long values": func() []byte {
			return padded(size, wideCount(n), func(p string) string { return wideMappings(n, p) })
		},
		"one-key mappings, long values": func() []byte {
			return padded(size, int(n/4-1), func(p string) string { return strings.Repeat("- a: b"+p+"\n", int(n/4-1)) })
		},
		"one-key mappings, long keys": func() []byte {
			return padded(size, int(n/4-1), func(p string) string { return strings.Repeat("- a"+p+": b\n", int(n/4-1)) })
		},
		"scalars, long": func() []byte {
			return padded(size, int(n/3-1), func(p string) string { return strings.Repeat("- a"+p+"\n", int(n/3-1)) })
		},
	}
}

// jsonShapes are documents the default JSON limits admit, as yamlShapes.
func jsonShapes() map[string]func() []byte {
	n, size := DefaultJSONLimits.MaxNodes, int(DefaultJSONLimits.MaxBytes)
	objects := int((n-1)/3 - 1)
	return map[string]func() []byte{
		"scalars":         func() []byte { return []byte("[" + strings.Repeat("1,", int(n-2)) + "1]") },
		"empty objects":   func() []byte { return []byte("[" + strings.Repeat("{},", int(n-2)) + "{}]") },
		"empty arrays":    func() []byte { return []byte("[" + strings.Repeat("[],", int(n-2)) + "[]]") },
		"one-key objects": func() []byte { return []byte("[" + strings.Repeat(`{"a":1},`, objects) + `{"a":1}]`) },
		"wide objects": func() []byte {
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
		// Byte-heavy: one string up to the byte cap.
		"long string":    func() []byte { return padded(size, 1, func(p string) string { return `"` + p + `"` }) },
		"escaped string": func() []byte { return []byte(`"` + strings.Repeat(`\u00e9`, (size-2)/6) + `"`) },
		"escaped quotes": func() []byte { return []byte(`"` + strings.Repeat(`\"`, (size-2)/2) + `"`) },
		"multibyte":      func() []byte { return []byte(`"` + strings.Repeat("é", (size-2)/2) + `"`) },
		// Mixed: the node budget with the rest of the byte cap in the strings.
		"one-key objects, long values": func() []byte {
			return padded(size, objects+1, func(p string) string {
				return "[" + strings.Repeat(`{"a":"`+p+`"},`, objects) + `{"a":"` + p + `"}]`
			})
		},
		"one-key objects, long keys": func() []byte {
			return padded(size, objects+1, func(p string) string {
				return "[" + strings.Repeat(`{"a`+p+`":1},`, objects) + `{"a` + p + `":1}]`
			})
		},
		"strings, long": func() []byte {
			return padded(size, int(n-1), func(p string) string {
				return "[" + strings.Repeat(`"`+p+`",`, int(n-2)) + `"` + p + `"]`
			})
		},
	}
}

// peakBudget is the JSON peak bound the tested shapes must stay within (D-039).
const peakBudget = 256 << 20

// yamlPeakBudget guards the YAML shapes at the 1Mi node budget against
// regressions; it is not a target (measured up to 321Mi on the wide mappings).
const yamlPeakBudget = 384 << 20

// TestDecodeMemory decodes into an any each shape of yamlShapes and
// jsonShapes, and logs its sampled peak heap with the input resident. JSON
// shapes must stay within peakBudget, YAML shapes within yamlPeakBudget: a
// measurement of these shapes, not a proof for every input. It also logs
// writer-shaped Pod and Event lists at 11Mi, about the most the YAML budget
// admits, and at 16Mi.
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
		t.Logf("%-36s %9d bytes %8d nodes  peak %4d MiB", name, len(data), nodes, peak>>20)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		return peak
	}
	for name, data := range jsonShapes() {
		if peak := measure("json "+name, data(), false, DefaultJSONLimits); peak > peakBudget {
			t.Errorf("json %s: peak heap %d MiB, bound %d MiB", name, peak>>20, peakBudget>>20)
		}
	}
	for name, data := range yamlShapes() {
		if peak := measure("yaml "+name, data(), true, DefaultYAMLLimits); peak > yamlPeakBudget {
			t.Errorf("yaml %s: peak heap %d MiB, bound %d MiB", name, peak>>20, yamlPeakBudget>>20)
		}
	}
	const size = 16 << 20
	eventArgs := func(i int) []any { return []any{i, i} }
	pods := fill("apiVersion: v1\nitems:\n", podYAML, "kind: List\nmetadata: {}\n", size, podArgs)
	events := fill("apiVersion: v1\nitems:\n", eventYAML, "kind: List\nmetadata: {}\n", size, eventArgs)
	certs := fill(`{"certificates":[`, certJSON+",", `{}]}`, size, eventArgs)
	unbounded := DefaultYAMLLimits
	unbounded.MaxNodes = 1 << 40
	measure("yaml pods 16Mi (over the budget)", pods, true, unbounded)
	measure("yaml events 16Mi (over the budget)", events, true, unbounded)
	measure("json certs 16Mi", certs, false, DefaultJSONLimits)
	const admitted = 11 << 20 // about the largest writer lists the YAML budget admits
	measure("yaml pods 11Mi", fill("apiVersion: v1\nitems:\n", podYAML, "kind: List\nmetadata: {}\n", admitted, podArgs), true, DefaultYAMLLimits)
	measure("yaml events 11Mi", fill("apiVersion: v1\nitems:\n", eventYAML, "kind: List\nmetadata: {}\n", admitted, eventArgs), true, DefaultYAMLLimits)
	t.Logf("nodes per KiB: pods %.1f, events %.1f, certs %.1f",
		float64(yamlEstimate(pods))*1024/float64(len(pods)), float64(yamlEstimate(events))*1024/float64(len(events)),
		float64(jsonNodes(certs))*1024/float64(len(certs)))
}

// podArgs are the fill arguments of podYAML for Pod i.
func podArgs(i int) []any {
	return []any{i, i % 1000, i % 250, i / 250 % 250, i % 250, i / 250 % 250, i % 250}
}
