package kgwbundle

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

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

func TestDecodeYAML(t *testing.T) {
	var v struct {
		Kind  string   `yaml:"kind"`
		Items []string `yaml:"items"`
	}
	in := "kind: Pod\nbase: &b [x, y]\nitems: *b\n"
	if err := DecodeYAML([]byte(in), &v, DefaultYAMLLimits); err != nil || v.Kind != "Pod" || len(v.Items) != 2 {
		t.Fatalf("DecodeYAML: %v %+v", err, v)
	}
	var x any
	// The classic alias bomb: nine levels of nine aliases, 9^9 nodes expanded.
	var bomb strings.Builder
	bomb.WriteString("a0: &a0 [x]\n")
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&bomb, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d,", i-1), 9), ","))
	}
	wantErr(t, DecodeYAML([]byte(bomb.String()), &x, DefaultYAMLLimits), ErrTooManyNodes)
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

// TestYAMLEstimate checks that the pre-parse estimate is at least the parsed
// node count, for the shapes where it is tightest.
func TestYAMLEstimate(t *testing.T) {
	for _, in := range []string{
		"[a, b]", "{a, b}", "{a}", "[{a},{b}]", "[a: b, c: d]", "- a\n- b\n", "k:\n  a: b\n  c:\n",
		"? a\n? b\n", "a: [x, {y: z}]\nb: - c\n", "kind: Pod\nmetadata:\n  name: p\n  labels: {a: b}\n",
	} {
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
