package kgwbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// shapeKind is the JSON type a Check field must have.
type shapeKind int

const (
	shapeObject shapeKind = iota
	shapeList
	shapeString
	shapeBool
	shapeInt
	shapeTime
	// shapeAnyObject is any JSON object, such as a finding's evidence.
	shapeAnyObject
	// shapeLenient is any value, read by its own lenient decoder (compare).
	shapeLenient
)

// shapeKindNames are the kind names CheckReportShape reports.
var shapeKindNames = map[shapeKind]string{shapeString: "string", shapeBool: "boolean", shapeInt: "integer", shapeTime: "time",
	shapeAnyObject: "any object", shapeList: "list", shapeObject: "object", shapeLenient: "lenient"}

// shape is the expected JSON of one value of kgwctl's Check report.
type shape struct {
	kind   shapeKind
	fields map[string]shapeField // shapeObject, keyed by jsonFoldKey
	elem   *shape                // shapeList
}

// shapeField is one known field; only a field Go writes as a pointer may be null.
type shapeField struct {
	name     string
	shape    *shape
	nullable bool
}

func obj(fields ...shapeField) *shape {
	m := make(map[string]shapeField, len(fields))
	for _, f := range fields {
		m[jsonFoldKey(f.name)] = f
	}
	return &shape{kind: shapeObject, fields: m}
}

func list(elem *shape) *shape { return &shape{kind: shapeList, elem: elem} }

func field(name string, s *shape) shapeField { return shapeField{name: name, shape: s} }
func nullable(name string, s *shape) shapeField {
	return shapeField{name: name, shape: s, nullable: true}
}

var (
	shString    = &shape{kind: shapeString}
	shBool      = &shape{kind: shapeBool}
	shInt       = &shape{kind: shapeInt}
	shTime      = &shape{kind: shapeTime}
	shAnyObject = &shape{kind: shapeAnyObject}
	shLenient   = &shape{kind: shapeLenient}
)

// checkShape is the JSON of kgwctl's Check report. kgwctl pins it to the
// Check it writes through CheckReportShape.
var checkShape = func() *shape {
	ref := obj(field("group", shString), field("kind", shString), field("namespace", shString), field("name", shString))
	nextSteps := list(obj(field("description", shString), field("command", shString), field("note", shString)))
	fix := obj(field("title", shString), field("target", ref), field("create", shBool), field("path", shString),
		field("yaml", shString), field("basis", shString))
	finding := obj(field("id", shString), field("code", shString), field("slug", shString), field("severity", shString),
		nullable("resource", ref), field("message", shString), field("detail", shString), nullable("since", shTime),
		field("group", shString), field("evidence", shAnyObject), field("nextSteps", nextSteps), nullable("fix", fix),
		field("compare", shLenient))
	check := obj(field("name", shString), field("ok", shBool), field("pending", shBool), field("unavailable", shString),
		field("error", shString), field("detail", shString),
		nullable("hold", obj(field("until", shTime), field("count", shInt), field("reason", shString))))
	install := obj(
		field("install", obj(field("id", shString), field("namespace", shString), field("name", shString), field("version", shString),
			field("uid", shLenient))),
		field("state", shString),
		field("counts", obj(field("error", shInt), field("warning", shInt), field("info", shInt))),
		field("findings", list(finding)),
		field("groups", list(obj(field("id", shString), nullable("cause", ref), field("findings", list(shString))))),
		field("checks", list(check)))
	observed := obj(field("id", shString), field("install", shString), field("code", shString), field("severity", shString),
		nullable("resource", ref), field("message", shString), field("detail", shString), field("firstSeen", shTime),
		nullable("clearedAt", shTime), nullable("lostAt", shTime),
		field("severities", list(obj(field("severity", shString), field("at", shTime)))),
		field("evidence", shAnyObject), field("nextSteps", nextSteps), nullable("fix", fix))
	return obj(
		field("context", shString),
		field("generatedAt", shTime),
		field("installs", list(install)),
		field("incomplete", list(obj(field("input", shString), field("state", shString), field("reason", shString)))),
		nullable("observation", obj(field("startedAt", shTime), field("endedAt", shTime), field("stopReason", shString),
			field("observed", list(observed)))),
		nullable("producer", producerShape),
	)
}()

// CheckReportShape returns the item shape DecodeCheck requires, flattened:
// each JSON path ("" for the item, ".installs[]" for a list element,
// ".installs[].state" for a field) maps to its kind, one of "object",
// "list", "string", "boolean", "integer", "time" (RFC 3339), "any object"
// (contents unchecked) and "lenient" (any value, read leniently), with a "?"
// suffix where null is allowed. A writer can pin its report type to it.
func CheckReportShape() map[string]string {
	out := map[string]string{}
	flattenShape(checkShape, "", "", out)
	return out
}

func flattenShape(s *shape, prefix, nullable string, out map[string]string) {
	out[prefix] = shapeKindNames[s.kind] + nullable
	switch s.kind {
	case shapeList:
		flattenShape(s.elem, prefix+"[]", "", out)
	case shapeObject:
		for _, f := range s.fields {
			n := ""
			if f.nullable {
				n = "?"
			}
			flattenShape(f.shape, prefix+"."+f.name, n, out)
		}
	}
}

// jsonFoldKey folds a field name as encoding/json matches it, case-insensitively.
func jsonFoldKey(s string) string { return strings.ToLower(strings.ToUpper(s)) }

// validateShape checks data against s as a token stream, so it builds no
// decoded tree: a known field has its JSON type, null only where Go writes a
// pointer, and is not named twice in any case, since encoding/json lets the
// last one win. In each object the schema defines, no name repeats exactly,
// known or not. Unknown fields and evidence are skipped, contents unchecked.
// A lenient field is unchecked too, and a repeat of it is no error: the
// returned set holds the path of each object where it repeats.
func validateShape(data []byte, s *shape) (map[string]bool, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	w := shapeWalker{d: d}
	err = w.value(tok, s, "item")
	return w.ambiguous, err
}

// shapeWalker walks one item; ambiguous collects objects with a repeated lenient field.
type shapeWalker struct {
	d         *json.Decoder
	ambiguous map[string]bool
}

func (w *shapeWalker) value(tok json.Token, s *shape, path string) error {
	d := w.d
	wrong := func(want string) error { return fmt.Errorf("%s: want %s, got %s", path, want, tokenKind(tok)) }
	switch s.kind {
	case shapeObject:
		if tok != json.Delim('{') {
			return wrong("an object")
		}
		// exact holds every name; bound holds the known fields names bind to, in any case.
		exact, bound := map[string]bool{}, map[string]bool{}
		for d.More() {
			kt, err := d.Token()
			if err != nil {
				return err
			}
			name := kt.(string)
			key := jsonFoldKey(name)
			f, known := s.fields[key]
			lenient := known && f.shape.kind == shapeLenient
			switch {
			case lenient && bound[key]:
				if w.ambiguous == nil {
					w.ambiguous = map[string]bool{}
				}
				w.ambiguous[path] = true
			case exact[name] || known && bound[key]:
				return fmt.Errorf("%s: field %q repeats", path, name)
			}
			exact[name], bound[key] = true, known
			vt, err := d.Token()
			if err != nil {
				return err
			}
			switch {
			case !known || lenient:
				err = skipValue(d, vt)
			case vt == nil && f.nullable:
			default:
				err = w.value(vt, f.shape, path+"."+f.name)
			}
			if err != nil {
				return err
			}
		}
		_, err := d.Token()
		return err
	case shapeList:
		if tok != json.Delim('[') {
			return wrong("a list")
		}
		for i := 0; d.More(); i++ {
			vt, err := d.Token()
			if err != nil {
				return err
			}
			if err := w.value(vt, s.elem, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		_, err := d.Token()
		return err
	case shapeAnyObject:
		if tok != json.Delim('{') {
			return wrong("an object")
		}
		return skipValue(d, tok)
	case shapeString:
		if _, ok := tok.(string); !ok {
			return wrong("a string")
		}
	case shapeBool:
		if _, ok := tok.(bool); !ok {
			return wrong("a boolean")
		}
	case shapeInt:
		if n, ok := tok.(json.Number); !ok || !isInt(n) {
			return wrong("an integer")
		}
	case shapeTime:
		str, ok := tok.(string)
		if !ok {
			return wrong("an RFC 3339 time")
		}
		if _, err := time.Parse(time.RFC3339, str); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func isInt(n json.Number) bool {
	_, err := n.Int64()
	return err == nil
}

// skipValue reads the rest of the value that starts with tok.
func skipValue(d *json.Decoder, tok json.Token) error {
	for depth := 0; ; {
		switch tok {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
		var err error
		if tok, err = d.Token(); err != nil {
			return err
		}
	}
}

// tokenKind names the JSON type of tok for an error.
func tokenKind(tok json.Token) string {
	switch t := tok.(type) {
	case nil:
		return "null"
	case json.Delim:
		if t == '{' {
			return "an object"
		}
		return "a list"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case json.Number:
		return "a number"
	}
	return "an unknown token"
}

// producerShape is the JSON of the check report's producer; module and
// registry are read leniently by wireProducer.
var producerShape = obj(field("kgwctl", shString), field("snellius", shString),
	field("module", shLenient), field("registry", shLenient))
