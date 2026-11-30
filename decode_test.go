package kgwbundle

import (
	"fmt"
	"strings"
	"testing"
)

func TestDecodeJSON(t *testing.T) {
	var v struct {
		A []int `json:"a"`
	}
	if err := DecodeJSON([]byte(`{"a":[1,2],"s":"[[[{{{\"]]"}`), &v, DefaultDecodeLimits); err != nil || len(v.A) != 2 {
		t.Fatalf("DecodeJSON: %v %+v", err, v)
	}
	deep := func(n int) []byte { return []byte(strings.Repeat("[", n) + strings.Repeat("]", n)) }
	var x any
	if err := DecodeJSON(deep(DefaultDecodeLimits.MaxDepth), &x, DefaultDecodeLimits); err != nil {
		t.Errorf("depth at the limit: %v", err)
	}
	wantErr(t, DecodeJSON(deep(DefaultDecodeLimits.MaxDepth+1), &x, DefaultDecodeLimits), ErrDepth)
	wantErr(t, DecodeJSON(deep(10000), &x, DefaultDecodeLimits), ErrDepth)
	wantErr(t, DecodeJSON([]byte(`[{},{},{}]`), &x, DecodeLimits{MaxDepth: 8, MaxNodes: 3}), ErrTooManyNodes)
	if err := DecodeJSON([]byte(`{"a":`), &x, DefaultDecodeLimits); err == nil {
		t.Error("invalid JSON decoded")
	}
}

func TestDecodeYAML(t *testing.T) {
	var v struct {
		Kind  string   `yaml:"kind"`
		Items []string `yaml:"items"`
	}
	in := "kind: Pod\nbase: &b [x, y]\nitems: *b\n"
	if err := DecodeYAML([]byte(in), &v, DefaultDecodeLimits); err != nil || v.Kind != "Pod" || len(v.Items) != 2 {
		t.Fatalf("DecodeYAML: %v %+v", err, v)
	}
	var x any
	// The classic alias bomb: nine levels of nine aliases, 9^9 nodes expanded.
	var bomb strings.Builder
	bomb.WriteString("a0: &a0 [x]\n")
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&bomb, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d,", i-1), 9), ","))
	}
	wantErr(t, DecodeYAML([]byte(bomb.String()), &x, DefaultDecodeLimits), ErrTooManyNodes)
	wantErr(t, DecodeYAML([]byte(bomb.String()), &x, DecodeLimits{MaxDepth: 64, MaxNodes: 1 << 30, MaxAliases: 10}), ErrAliases)
	// An alias that expands below the depth limit at its own place still counts its target's depth.
	nested := "a: &a [[[[x]]]]\nb: [[[[*a]]]]\n"
	wantErr(t, DecodeYAML([]byte(nested), &x, DecodeLimits{MaxDepth: 6, MaxNodes: 100, MaxAliases: 10}), ErrDepth)
	if err := DecodeYAML([]byte(nested), &x, DecodeLimits{MaxDepth: 9, MaxNodes: 100, MaxAliases: 10}); err != nil {
		t.Errorf("nested alias at depth 9: %v", err)
	}
	wantErr(t, DecodeYAML([]byte(strings.Repeat("[", 1000)+strings.Repeat("]", 1000)), &x, DefaultDecodeLimits), ErrDepth)
	wantErr(t, DecodeYAML([]byte(strings.Repeat("- ", 300)+"x\n"), &x, DefaultDecodeLimits), ErrDepth)
	wantErr(t, DecodeYAML([]byte("[a, b, c, d]"), &x, DecodeLimits{MaxDepth: 8, MaxNodes: 4, MaxAliases: 1}), ErrTooManyNodes)
	if err := DecodeYAML([]byte("a: [\n"), &x, DefaultDecodeLimits); err == nil {
		t.Error("invalid YAML decoded")
	}
}
