package kgwbundle

import (
	"encoding/json"
	"fmt"

	"go.yaml.in/yaml/v3"
)

// DecodeLimits bound a decode of untrusted JSON or YAML.
type DecodeLimits struct {
	// MaxDepth caps the nesting of objects and arrays (JSON) or of mappings
	// and sequences (YAML), counting the outermost as 1.
	MaxDepth int
	// MaxNodes caps the objects and arrays of a JSON document, or every node
	// of a YAML document after its aliases are expanded.
	MaxNodes int64
	// MaxAliases caps the alias nodes of a YAML document. JSON ignores it.
	MaxAliases int
}

// DefaultDecodeLimits are limits for payload members up to MaxPayloadSize.
var DefaultDecodeLimits = DecodeLimits{MaxDepth: 128, MaxNodes: 4 << 20, MaxAliases: 100}

// metaLimits bound the format metadata, whose shapes are shallow.
var metaLimits = DecodeLimits{MaxDepth: 32, MaxNodes: 2 << 20}

// DecodeJSON decodes data into v, like json.Unmarshal, after checking its
// depth and container count against l.
func DecodeJSON(data []byte, v any, l DecodeLimits) error {
	if err := scanJSON(data, l); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// scanJSON checks the depth and container count of data, skipping strings.
// Syntax is left to json.Unmarshal.
func scanJSON(data []byte, l DecodeLimits) error {
	var depth int
	var nodes int64
	inStr, esc := false, false
	for _, c := range data {
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			if depth++; depth > l.MaxDepth {
				return ruleError(ErrDepth, "JSON deeper than %d", l.MaxDepth)
			}
			if nodes++; nodes > l.MaxNodes {
				return ruleError(ErrTooManyNodes, "more than %d JSON objects and arrays", l.MaxNodes)
			}
		case '}', ']':
			depth--
		}
	}
	return nil
}

// DecodeYAML decodes the first document of data into v after checking its
// depth, aliases and expanded node count against l. The document is parsed
// into a node tree first, so data should itself be size-bounded.
func DecodeYAML(data []byte, v any, l DecodeLimits) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return err
	}
	w := yamlWalk{l: l, done: map[*yaml.Node]yamlSize{}, open: map[*yaml.Node]bool{}}
	if _, err := w.visit(&root, 0); err != nil {
		return err
	}
	if root.Kind == 0 {
		return nil // empty document
	}
	return root.Decode(v)
}

// yamlSize is a subtree's expanded node count and its mapping and sequence height.
type yamlSize struct {
	nodes  int64
	height int
}

type yamlWalk struct {
	l       DecodeLimits
	aliases int
	done    map[*yaml.Node]yamlSize // anchored subtrees already measured
	open    map[*yaml.Node]bool     // subtrees being measured, to catch recursion
}

// visit measures n below outer enclosing mappings and sequences.
func (w *yamlWalk) visit(n *yaml.Node, outer int) (yamlSize, error) {
	if n.Kind == yaml.AliasNode {
		if w.aliases++; w.aliases > w.l.MaxAliases {
			return yamlSize{}, ruleError(ErrAliases, "more than %d", w.l.MaxAliases)
		}
		if n.Alias == nil || w.open[n.Alias] {
			return yamlSize{}, ruleError(ErrAliases, "recursive alias %q", n.Value)
		}
		s, ok := w.done[n.Alias]
		if !ok {
			var err error
			if s, err = w.visit(n.Alias, outer); err != nil {
				return s, err
			}
		}
		if outer+s.height > w.l.MaxDepth {
			return s, ruleError(ErrDepth, "YAML deeper than %d", w.l.MaxDepth)
		}
		return s, nil
	}
	if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
		if outer++; outer > w.l.MaxDepth {
			return yamlSize{}, ruleError(ErrDepth, "YAML deeper than %d", w.l.MaxDepth)
		}
	}
	w.open[n] = true
	s := yamlSize{nodes: 1}
	for _, c := range n.Content {
		cs, err := w.visit(c, outer)
		if err != nil {
			return s, err
		}
		s.nodes += cs.nodes
		s.height = max(s.height, cs.height)
		if s.nodes > w.l.MaxNodes {
			return s, ruleError(ErrTooManyNodes, "more than %d YAML nodes", w.l.MaxNodes)
		}
	}
	delete(w.open, n)
	if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
		s.height++
	}
	if n.Anchor != "" {
		w.done[n] = s
	}
	return s, nil
}

// decodeMeta decodes format metadata JSON under metaLimits.
func decodeMeta(name string, data []byte, v any) error {
	if err := DecodeJSON(data, v, metaLimits); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
