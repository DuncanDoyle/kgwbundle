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
// returns, with fn's result still alive.
func peakHeap(fn func() any) uint64 {
	runtime.GC()
	base := heapNow()
	var stop atomic.Bool
	started := make(chan struct{})
	var sampled uint64 // written by the sampler only, read after it joins
	var wg sync.WaitGroup
	wg.Go(func() {
		sampled = heapNow()
		close(started)
		// A short sleep, not a spin: a spinning sampler takes idle time from the GC and inflates the heap.
		for !stop.Load() {
			sampled = max(sampled, heapNow())
			time.Sleep(20 * time.Microsecond)
		}
	})
	<-started
	result := fn()
	end := heapNow()
	runtime.KeepAlive(result)
	stop.Store(true)
	wg.Wait()
	return max(sampled, end, base) - base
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

// peakBudget guards the JSON shapes at the 1.5Mi node budget against
// regressions; it is not a target (measured up to 261Mi on linux/amd64).
const peakBudget = 320 << 20

// yamlPeakBudget guards the YAML shapes at the 1Mi node budget against
// regressions; it is not a target (measured up to 321Mi on the wide mappings).
const yamlPeakBudget = 384 << 20

// TestDecodeMemory decodes into an any each shape of yamlShapes and
// jsonShapes, with only that input resident, and logs its sampled peak heap
// above the pre-decode baseline. JSON shapes must stay within peakBudget,
// YAML shapes within yamlPeakBudget: a measurement of these shapes, not a
// proof for every input. It also logs, without a bound, writer-shaped Pod
// and Event lists at 11Mi, about the most the YAML budget admits, and at 16Mi.
func TestDecodeMemory(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("measures heap at the node budgets; the race detector inflates it")
	}
	measure := func(name string, data []byte, yaml bool, l DecodeLimits) uint64 {
		t.Helper()
		var err error
		peak := peakHeap(func() any {
			var v any
			if yaml {
				err = DecodeYAML(data, &v, l)
			} else {
				err = DecodeJSON(data, &v, l)
			}
			return v
		})
		var nodes int64
		if yaml {
			nodes = yamlEstimate(data)
		} else {
			nodes = jsonNodes(data)
		}
		t.Logf("%-36s %9d bytes %8d nodes (%.1f/KiB)  peak %4d MiB", name, len(data), nodes, float64(nodes)*1024/float64(len(data)), peak>>20)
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
	// Writer-shaped rows, logged only; each input is built when measured.
	eventArgs := func(i int) []any { return []any{i, i} }
	pods := func(size int) []byte {
		return fill("apiVersion: v1\nitems:\n", podYAML, "kind: List\nmetadata: {}\n", size, podArgs)
	}
	events := func(size int) []byte {
		return fill("apiVersion: v1\nitems:\n", eventYAML, "kind: List\nmetadata: {}\n", size, eventArgs)
	}
	unbounded := DefaultYAMLLimits
	unbounded.MaxNodes = 1 << 40
	measure("yaml pods 16Mi (over the budget)", pods(16<<20), true, unbounded)
	measure("yaml events 16Mi (over the budget)", events(16<<20), true, unbounded)
	measure("json certs 16Mi", fill(`{"certificates":[`, certJSON+",", `{}]}`, 16<<20, eventArgs), false, DefaultJSONLimits)
	measure("yaml pods 11Mi", pods(11<<20), true, DefaultYAMLLimits) // about the largest the YAML budget admits
	measure("yaml events 11Mi", events(11<<20), true, DefaultYAMLLimits)
}

// podArgs are the fill arguments of podYAML for Pod i.
func podArgs(i int) []any {
	return []any{i, i % 1000, i % 250, i / 250 % 250, i % 250, i / 250 % 250, i % 250}
}
