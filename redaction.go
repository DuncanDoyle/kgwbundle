package kgwbundle

import (
	"encoding/json"
	"strings"
)

// The redaction rule (design §5.5). Redaction rewrites values into
// placeholders, so a check that parses messages must know when a message may
// have been rewritten. redactions.json lists, per file, each rule and
// location that hit, without values; it aggregates array elements and map
// keys, can omit findings of a file and can omit whole files.

// rulePattern is the redaction rule for a secret-shaped match in free text,
// the only rule that rewrites part of a message.
const rulePattern = "pattern"

// contentPrometheus is the Item.ContentType of Prometheus text.
const contentPrometheus = "prometheus"

// finding is one entry of a file's findings in redactions.json.
type finding struct {
	Rule     string `json:"rule"`
	Location string `json:"location"`
}

// UnreliableMessages reports whether the messages of the file at path may have
// been rewritten by redaction, so a check that parses them must treat them as
// unknown. A file whose committed record has no redactions is reliable.
// Otherwise it is unreliable when redactions.json is missing, invalid or
// clipped, has no entry for the file or omitted some of its findings, or
// has a pattern hit at a condition message, a label value or a Prometheus
// sample. A file without a committed record is unreliable.
func UnreliableMessages(b *Bundle, path string) bool {
	r, _, ok := b.Committed(path)
	if !ok {
		return true
	}
	if r.Redactions == 0 {
		return false
	}
	if st := b.Metadata(RedactionsFile); !st.Valid || st.Clipped {
		return true
	}
	f, ok := b.Redacted(path)
	if !ok || f.FindingsOmitted > 0 {
		return true
	}
	for _, raw := range f.Findings {
		var fd finding
		if json.Unmarshal(raw, &fd) != nil {
			return true
		}
		if fd.Rule == rulePattern && messageLocation(fd.Location, r.ContentType) {
			return true
		}
	}
	return false
}

// messageLocation reports whether loc is a message a check parses: a
// condition message, a label value, or a line of Prometheus text. Locations
// keep their tail when the writer shortens them.
func messageLocation(loc, contentType string) bool {
	switch {
	case strings.HasSuffix(loc, "conditions[].message"):
		return true
	case loc == "labels[key]" || strings.HasSuffix(loc, ".labels[key]"):
		return true
	}
	return contentType == contentPrometheus && strings.HasPrefix(loc, "line:")
}
