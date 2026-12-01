package kgwbundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// DecodeLimits bound a decode of untrusted JSON or YAML.
type DecodeLimits struct {
	// MaxDepth caps the nesting of objects and arrays (JSON) or of mappings
	// and sequences (YAML), counting the outermost as 1.
	MaxDepth int
	// MaxNodes caps the nodes of a document: JSON objects, arrays, keys and
	// values, or YAML nodes. Both helpers check it before they allocate. The
	// README lists the sampled peak heap per tested shape.
	MaxNodes int64
	// MaxAliases caps the alias nodes of a YAML document; zero refuses
	// anchors too. JSON ignores it.
	MaxAliases int
	// MaxMappingKeys caps the keys of one YAML mapping, since the YAML
	// decoder compares every pair of keys. Zero means the default, 1024.
	// JSON ignores it.
	MaxMappingKeys int
	// MaxBytes caps the input; zero means MaxPayloadSize.
	MaxBytes int64
}

// defaultMappingKeys is MaxMappingKeys when a DecodeLimits leaves it zero.
const defaultMappingKeys = 1024

var (
	// DefaultJSONLimits are the payload limits of JSON items (content type
	// "json"), up to MaxPayloadSize. The tested shapes peak at up to 261Mi of
	// heap at this node budget (README); the memory test guards at 320Mi.
	// Config dumps are not decoded with them: see DumpEvidence.
	DefaultJSONLimits = DecodeLimits{MaxDepth: 128, MaxNodes: 1536 << 10, MaxBytes: MaxPayloadSize}
	// DefaultYAMLLimits are the payload limits of YAML objects (content type
	// "object"), which the writer caps at 16Mi and checks with CheckYAML
	// before it commits one. Kubernetes objects need no anchors or aliases.
	// At the 1Mi node budget the tested wide-mapping shapes peak at up to
	// 321Mi of heap, varying with GC timing and growing with other live
	// memory; the memory test guards at 384Mi. Writer Pod lists up to about
	// 11.7Mi fit (README).
	DefaultYAMLLimits = DecodeLimits{MaxDepth: 128, MaxNodes: 1 << 20, MaxMappingKeys: defaultMappingKeys, MaxBytes: 16 << 20}
	// DefaultDumpLimits are the structural limits DumpEvidence checks on a
	// config dump before any parser sees it.
	DefaultDumpLimits = DecodeLimits{MaxDepth: 128, MaxNodes: 8 << 20, MaxBytes: MaxPayloadSize}
)

// ErrMappingWidth means a YAML mapping has more keys than its limit.
var ErrMappingWidth = errors.New("YAML mapping too wide")

// Content types of Item.ContentType.
const (
	// ContentObject is a Kubernetes object or list in YAML.
	ContentObject = "object"
	// ContentJSON is a JSON document other than a config dump.
	ContentJSON = "json"
	// ContentConfigDump is an Envoy config dump, for an Envoy parser.
	ContentConfigDump = "config-dump"
	// ContentPrometheus is Prometheus text.
	ContentPrometheus = "prometheus"
	// ContentText is plain text, such as a log.
	ContentText = "text"
)

// DecodePayload decodes data, the member of an item of contentType, into v
// under the payload limits every reader shares: DecodeYAML with
// DefaultYAMLLimits for ContentObject, DecodeJSON with DefaultJSONLimits for
// ContentJSON. It reports whether it decoded: for any other content type it
// leaves v untouched and returns false. A config dump goes to an Envoy
// parser as bytes (DumpEvidence); text and Prometheus members are read as
// text.
func DecodePayload(contentType string, data []byte, v any) (bool, error) {
	switch contentType {
	case ContentObject:
		return true, DecodeYAML(data, v, DefaultYAMLLimits)
	case ContentJSON:
		return true, DecodeJSON(data, v, DefaultJSONLimits)
	}
	return false, nil
}

// metaLimits bound the format metadata, whose shapes are shallow.
var metaLimits = DecodeLimits{MaxDepth: 32, MaxNodes: 2 << 20}

// checkBytes applies l.MaxBytes.
func checkBytes(data []byte, l DecodeLimits) error {
	limit := l.MaxBytes
	if limit <= 0 {
		limit = MaxPayloadSize
	}
	if int64(len(data)) > limit {
		return ruleError(ErrMemberTooLarge, "document is %d bytes, cap %d", len(data), limit)
	}
	return nil
}

// DecodeJSON decodes data into v, like json.Unmarshal, after checking its
// size, UTF-8 validity, depth and node count against l.
func DecodeJSON(data []byte, v any, l DecodeLimits) error {
	if err := checkBytes(data, l); err != nil {
		return err
	}
	if err := scanJSON(data, l); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// ScanJSON checks the size, UTF-8 validity, depth and node count of data
// against l without decoding it or allocating, as DecodeJSON does before it
// decodes. It does not check the syntax.
func ScanJSON(data []byte, l DecodeLimits) error {
	if err := checkBytes(data, l); err != nil {
		return err
	}
	return scanJSON(data, l)
}

// scanJSON checks the UTF-8 validity, depth and node count of data without
// allocating: it counts containers, strings and the first byte of each other
// scalar. Syntax is left to json.Unmarshal.
func scanJSON(data []byte, l DecodeLimits) error {
	// The decoder grows each invalid byte to a three-byte rune; writers emit valid UTF-8.
	if !utf8.Valid(data) {
		return ruleError(ErrNotUTF8, "invalid UTF-8")
	}
	var depth int
	var nodes int64
	inStr, esc, inLit := false, false, false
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
		node := false
		switch c {
		case '"':
			inStr, inLit, node = true, false, true
		case '{', '[':
			if depth++; depth > l.MaxDepth {
				return ruleError(ErrDepth, "JSON deeper than %d", l.MaxDepth)
			}
			inLit, node = false, true
		case '}', ']':
			depth--
			inLit = false
		case ',', ':', ' ', '\t', '\n', '\r':
			inLit = false
		default:
			// A number, true, false or null: one node per run of such bytes.
			node, inLit = !inLit, true
		}
		if node {
			if nodes++; nodes > l.MaxNodes {
				return ruleError(ErrTooManyNodes, "more than %d JSON nodes", l.MaxNodes)
			}
		}
	}
	return nil
}

// utf16BOM reports whether data starts with a UTF-16 byte order mark, which
// makes the YAML parser decode it as UTF-16.
func utf16BOM(data []byte) bool {
	return len(data) >= 2 && (data[0] == 0xff && data[1] == 0xfe || data[0] == 0xfe && data[1] == 0xff)
}

// yamlBlank reports whether c may start the blank or line break that makes
// a preceding '-' a sequence entry indicator: the first byte of NEL, LS and
// PS counts, which can only over-count.
func yamlBlank(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', 0, 0xc2, 0xe2:
		return true
	}
	return false
}

// yamlEstimate over-estimates the nodes of a UTF-8 YAML document without
// parsing it, by charging each node to the place it starts:
//   - the document and its root node: two;
//   - a line start, after the first line and each line break the parser
//     knows (LF, CR, NEL, LS, PS): its first token, one;
//   - ':': the value, whatever its kind or line, or its implied null: one;
//   - '-' before a blank: the entry, plus the first key of a block mapping
//     that starts there: two;
//   - '[', '{' and ',': the flow entry, plus a single-pair mapping or an
//     implied null value: two;
//   - '?': the key, a block mapping in it and its implied null value: three;
//   - '*': one more, for safety.
//
// It counts these bytes inside scalars and comments too, which only
// over-counts.
func yamlEstimate(data []byte) int64 {
	n := int64(3)
	for i, c := range data {
		switch c {
		case '\n', '\r', ':', '*':
			n++
		case ',', '[', '{':
			n += 2
		case '?':
			n += 3
		case '-':
			if i+1 == len(data) || yamlBlank(data[i+1]) {
				n += 2
			}
		case 0xc2: // NEL is C2 85
			if i+1 < len(data) && data[i+1] == 0x85 {
				n++
			}
		case 0xe2: // LS and PS are E2 80 A8 and E2 80 A9
			if i+2 < len(data) && data[i+1] == 0x80 && (data[i+2] == 0xa8 || data[i+2] == 0xa9) {
				n++
			}
		}
	}
	return n
}

// DecodeYAML decodes the first document of data into v after checking its
// size, depth, aliases, mapping width and expanded node count against l. A
// cheap estimate that over-counts nodes is checked before parsing, so memory
// stays bounded by MaxNodes. A UTF-16 document is refused, and a mapping
// with a duplicate key fails before the decoder compares its keys in pairs.
func DecodeYAML(data []byte, v any, l DecodeLimits) error {
	root, err := parseYAML(data, l)
	if err != nil || root.Kind == 0 {
		return err // or an empty document
	}
	return root.Decode(v)
}

// CheckYAML reports whether DecodeYAML would accept data under l, without
// decoding it: the same size, estimate, parse and structure checks. A
// writer calls it with DefaultYAMLLimits before it commits an object, so it
// never writes one that readers refuse.
func CheckYAML(data []byte, l DecodeLimits) error {
	_, err := parseYAML(data, l)
	return err
}

// parseYAML applies the checks of DecodeYAML and returns the parse tree.
func parseYAML(data []byte, l DecodeLimits) (*yaml.Node, error) {
	if err := checkBytes(data, l); err != nil {
		return nil, err
	}
	if utf16BOM(data) {
		return nil, errors.New("yaml: UTF-16 input is not supported")
	}
	if n := yamlEstimate(data); n > l.MaxNodes {
		return nil, ruleError(ErrTooManyNodes, "about %d YAML nodes, more than %d", n, l.MaxNodes)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if l.MaxMappingKeys <= 0 {
		l.MaxMappingKeys = defaultMappingKeys
	}
	w := yamlWalk{l: l, done: map[*yaml.Node]yamlSize{}, open: map[*yaml.Node]bool{}}
	if _, err := w.visit(&root, 0); err != nil {
		return nil, err
	}
	return &root, nil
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
	if n.Anchor != "" && w.l.MaxAliases <= 0 {
		return yamlSize{}, ruleError(ErrAliases, "anchor %q where no aliases are allowed", n.Anchor)
	}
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
	if n.Kind == yaml.MappingNode {
		if err := w.checkKeys(n); err != nil {
			return yamlSize{}, err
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

// yamlKey is what the YAML decoder compares to find a duplicate key.
type yamlKey struct {
	kind  yaml.Kind
	value string
}

// checkKeys applies MaxMappingKeys to mapping n and refuses a duplicate key
// as the decoder would, in linear time and without its per-pair errors.
func (w *yamlWalk) checkKeys(n *yaml.Node) error {
	if k := len(n.Content) / 2; k > w.l.MaxMappingKeys {
		return ruleError(ErrMappingWidth, "line %d: %d keys, more than %d", n.Line, k, w.l.MaxMappingKeys)
	}
	seen := make(map[yamlKey]int, len(n.Content)/2)
	for i := 0; i < len(n.Content); i += 2 {
		k := n.Content[i]
		if line, dup := seen[yamlKey{k.Kind, k.Value}]; dup {
			return fmt.Errorf("yaml: line %d: mapping key %q already defined at line %d", k.Line, k.Value, line)
		}
		seen[yamlKey{k.Kind, k.Value}] = k.Line
	}
	return nil
}

// decodeMeta decodes format metadata JSON under metaLimits.
func decodeMeta(name string, data []byte, v any) error {
	if err := DecodeJSON(data, v, metaLimits); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
