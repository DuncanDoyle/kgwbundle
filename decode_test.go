package kgwbundle

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestYAMLMappingWidth refuses a mapping wider than MaxMappingKeys, and
// duplicate keys before the decoder compares every pair of keys.
func TestYAMLMappingWidth(t *testing.T) {
	keys := func(n int, dup bool) []byte {
		var b strings.Builder
		for i := range n {
			if dup {
				i = 0
			}
			fmt.Fprintf(&b, "k%d: v\n", i)
		}
		return []byte(b.String())
	}
	w := DefaultYAMLLimits.MaxMappingKeys
	var x any
	if err := DecodeYAML(keys(w, false), &x, DefaultYAMLLimits); err != nil {
		t.Errorf("%d keys: %v", w, err)
	}
	wantErr(t, DecodeYAML(keys(w+1, false), &x, DefaultYAMLLimits), ErrMappingWidth)
	// The decoder records one error per duplicate pair: quadratic memory.
	var err error
	if a := allocated(func() { err = DecodeYAML(keys(w, true), &x, DefaultYAMLLimits) }); a > 4<<20 {
		t.Errorf("allocated %d bytes for %d duplicate keys", a, w)
	}
	if err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Errorf("duplicate keys: %v", err)
	}
}

// allocated returns the bytes fn allocates.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestDecodeJSON(t *testing.T) {
	var v struct {
		A []int `json:"a"`
	}
	if err := DecodeJSON([]byte(`{"a":[1,2],"s":"[[[{{{\"]]"}`), &v, DefaultJSONLimits); err != nil || len(v.A) != 2 {
		t.Fatalf("DecodeJSON: %v %+v", err, v)
	}
	deep := func(n int) []byte { return []byte(strings.Repeat("[", n) + strings.Repeat("]", n)) }
	var x any
	if err := DecodeJSON(deep(DefaultJSONLimits.MaxDepth), &x, DefaultJSONLimits); err != nil {
		t.Errorf("depth at the limit: %v", err)
	}
	wantErr(t, DecodeJSON(deep(DefaultJSONLimits.MaxDepth+1), &x, DefaultJSONLimits), ErrDepth)
	wantErr(t, DecodeJSON(deep(10000), &x, DefaultJSONLimits), ErrDepth)
	// Scalars count: four containers and six scalars (three keys, three values).
	small := DecodeLimits{MaxDepth: 8, MaxNodes: 10}
	if err := DecodeJSON([]byte(`[{"a":1},{"b":true},{"c":"x"}]`), &x, small); err != nil {
		t.Errorf("10 nodes: %v", err)
	}
	wantErr(t, DecodeJSON([]byte(`[{"a":1},{"b":true},{"c":"x"},-1.5e3]`), &x, small), ErrTooManyNodes)
	wantErr(t, DecodeJSON([]byte(`[1,2]`), &x, DecodeLimits{MaxDepth: 8, MaxNodes: 9, MaxBytes: 4}), ErrMemberTooLarge)
	if err := DecodeJSON([]byte(`{"a":`), &x, DefaultJSONLimits); err == nil {
		t.Error("invalid JSON decoded")
	}
}

// TestDecodeJSONMemory refuses a flat array of one more scalar than the
// default limit before decoding it.
func TestDecodeJSONMemory(t *testing.T) {
	n := int(DefaultJSONLimits.MaxNodes)
	data := []byte("[" + strings.Repeat("1,", n) + "1]")
	var x any
	var err error
	if a := allocated(func() { err = DecodeJSON(data, &x, DefaultJSONLimits) }); a > 1<<20 {
		t.Errorf("allocated %d bytes before refusing", a)
	}
	wantErr(t, err, ErrTooManyNodes)
}

// TestDecodeJSONInvalidUTF8 refuses a near-64Mi string of invalid UTF-8
// before decoding it: the decoder would grow each byte to a three-byte rune.
func TestDecodeJSONInvalidUTF8(t *testing.T) {
	data := make([]byte, MaxPayloadSize)
	for i := range data {
		data[i] = 0xff
	}
	data[0], data[len(data)-1] = '"', '"'
	var x any
	var err error
	if a := allocated(func() { err = DecodeJSON(data, &x, DefaultJSONLimits) }); a > 1<<20 {
		t.Errorf("allocated %d bytes before refusing", a)
	}
	wantErr(t, err, ErrNotUTF8)
	wantErr(t, ScanJSON([]byte(`{"a":"x`+"\xc3"+`"}`), DefaultDumpLimits), ErrNotUTF8)
	if err := DecodeJSON([]byte(`{"a":"é\ud800"}`), &x, DefaultJSONLimits); err != nil {
		t.Errorf("valid UTF-8 with an escaped surrogate: %v", err)
	}
}

func TestDecodeYAML(t *testing.T) {
	var v struct {
		Kind  string   `yaml:"kind"`
		Items []string `yaml:"items"`
	}
	in := "kind: Pod\nbase: &b [x, y]\nitems: *b\n"
	if err := DecodeYAML([]byte(in), &v, DecodeLimits{MaxDepth: 8, MaxNodes: 100, MaxAliases: 1}); err != nil || v.Kind != "Pod" || len(v.Items) != 2 {
		t.Fatalf("DecodeYAML: %v %+v", err, v)
	}
	var x any
	// Kubernetes objects need no anchors or aliases, so the default refuses both.
	wantErr(t, DecodeYAML([]byte(in), &x, DefaultYAMLLimits), ErrAliases)
	wantErr(t, DecodeYAML([]byte("kind: Pod\nbase: &b [x, y]\n"), &x, DefaultYAMLLimits), ErrAliases)
	wantErr(t, CheckYAML([]byte("a: &a !!binary aGVsbG8=\nb: [*a, *a]\n"), DefaultYAMLLimits), ErrAliases)
	// The classic alias bomb: nine levels of nine aliases, 9^9 nodes expanded.
	var bomb strings.Builder
	bomb.WriteString("a0: &a0 [x]\n")
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&bomb, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d,", i-1), 9), ","))
	}
	wantErr(t, DecodeYAML([]byte(bomb.String()), &x, DefaultYAMLLimits), ErrAliases)
	wantErr(t, DecodeYAML([]byte(bomb.String()), &x, DecodeLimits{MaxDepth: 64, MaxNodes: 2 << 20, MaxAliases: 100}), ErrTooManyNodes)
	wantErr(t, DecodeYAML([]byte(bomb.String()), &x, DecodeLimits{MaxDepth: 64, MaxNodes: 1 << 30, MaxAliases: 10}), ErrAliases)
	// An alias that expands below the depth limit at its own place still counts its target's depth.
	nested := "a: &a [[[[x]]]]\nb: [[[[*a]]]]\n"
	wantErr(t, DecodeYAML([]byte(nested), &x, DecodeLimits{MaxDepth: 6, MaxNodes: 100, MaxAliases: 10}), ErrDepth)
	if err := DecodeYAML([]byte(nested), &x, DecodeLimits{MaxDepth: 9, MaxNodes: 100, MaxAliases: 10}); err != nil {
		t.Errorf("nested alias at depth 9: %v", err)
	}
	wantErr(t, DecodeYAML([]byte(strings.Repeat("[", 1000)+strings.Repeat("]", 1000)), &x, DefaultYAMLLimits), ErrDepth)
	wantErr(t, DecodeYAML([]byte(strings.Repeat("- ", 300)+"x\n"), &x, DefaultYAMLLimits), ErrDepth)
	wantErr(t, DecodeYAML([]byte("[a, b, c, d]"), &x, DecodeLimits{MaxDepth: 8, MaxNodes: 4, MaxAliases: 1}), ErrTooManyNodes)
	wantErr(t, DecodeYAML([]byte("a: b\n"), &x, DecodeLimits{MaxDepth: 8, MaxNodes: 100, MaxBytes: 4}), ErrMemberTooLarge)
	if err := DecodeYAML([]byte("a: [\n"), &x, DefaultYAMLLimits); err == nil {
		t.Error("invalid YAML decoded")
	}
}

// estimateSeeds are the shapes where the YAML estimate is tightest: no final
// line break, each line break the parser knows, and a block mapping that
// starts where its first key does.
var estimateSeeds = []string{
	"[a, b]", "{a, b}", "{a}", "[{a},{b}]", "[a: b, c: d]", "- a\n- b\n", "k:\n  a: b\n  c:\n",
	"? a\n? b\n", "a: [x, {y: z}]\nb: - c\n", "kind: Pod\nmetadata:\n  name: p\n  labels: {a: b}\n",
	"a: b", "- a: b", "- - - a: b", "a:\n  b:\n    c: d", "? a", "--- a", "[a: ]", "{: b}", "[? a]",
	"a: b\rc: d\re: f", "a: b\u0085c: d\u0085e: f", "a: b\u2028c: d\u2028e: f", "a: b\u2029c: d\u2029e: f",
	"- a\r- b\r- c: d", "k:\u0085- a: b\u0085- c: d", "x: -1\ny: a-b\nz: [-, -]\n", "[a]: b\n{c: d}: e",
	"k:\n  &x\n  a: b", "? a: b", "- ? a: b", "-\n  a: b", "k:\n- a\n- b", "{? a}", "[? a: b]", "a: |\n  x\nb:\n  c: d",
	"k: &x\n  a: b\nj: *x", "k:\n          # c\n    a: b", "? - a\n: - b", "{a: {b: [c, {d}]}}",
}

// parsedNodes counts the nodes of data's parse tree, or -1 if it is no YAML.
func parsedNodes(data []byte) int64 {
	var root yaml.Node
	if yaml.Unmarshal(data, &root) != nil {
		return -1
	}
	var count func(n *yaml.Node) int64
	count = func(n *yaml.Node) int64 {
		c := int64(1)
		for _, k := range n.Content {
			c += count(k)
		}
		return c
	}
	return count(&root)
}

// FuzzYAMLEstimate checks that the pre-parse estimate is at least the parsed
// node count.
func FuzzYAMLEstimate(f *testing.F) {
	for _, s := range estimateSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		if utf16BOM([]byte(in)) {
			return
		}
		if n, est := parsedNodes([]byte(in)), yamlEstimate([]byte(in)); est < n {
			t.Errorf("%q: estimate %d, parsed %d", in, est, n)
		}
	})
}

// TestYAMLUTF16 refuses a UTF-16 document, whose line breaks the estimate
// does not count.
func TestYAMLUTF16(t *testing.T) {
	var x any
	for _, in := range []string{"\xff\xfea\x00:\x00 \x00b\x00", "\xfe\xff\x00a\x00:\x00 \x00b"} {
		if err := DecodeYAML([]byte(in), &x, DefaultYAMLLimits); err == nil || x != nil {
			t.Errorf("%q: decoded %v, %v", in, x, err)
		}
	}
}

// TestYAMLEstimate checks that a decode with MaxNodes at the estimate passes.
func TestYAMLEstimate(t *testing.T) {
	for _, in := range estimateSeeds {
		if strings.Contains(in, "*") {
			continue // the walk counts an alias expanded, past the parse tree
		}
		var x any
		// MaxNodes equal to the estimate less one is refused before parsing, so
		// a passing parse with MaxNodes = estimate proves estimate >= parsed.
		est := yamlEstimate([]byte(in))
		lim := DecodeLimits{MaxDepth: 16, MaxNodes: est, MaxAliases: 1}
		if err := DecodeYAML([]byte(in), &x, lim); err != nil && !strings.Contains(err.Error(), "yaml:") {
			t.Errorf("%q: estimate %d: %v", in, est, err)
		}
	}
}

// TestDecodeYAMLMemory refuses the 8Mi flow sequence of 4M scalars before
// parsing it.
func TestDecodeYAMLMemory(t *testing.T) {
	data := []byte("[" + strings.Repeat("a,", 4<<20) + "a]")
	var x any
	var err error
	if a := allocated(func() { err = DecodeYAML(data, &x, DefaultYAMLLimits) }); a > 1<<20 {
		t.Errorf("allocated %d bytes before refusing", a)
	}
	wantErr(t, err, ErrTooManyNodes)
}
