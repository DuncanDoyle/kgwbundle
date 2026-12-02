package kgwbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"
)

// ManifestKind is the envelope kind of manifest.json.
const ManifestKind = "BundleManifest"

// TruncationPrefix starts the line the writer appends to a text member or
// text footer it cut: "[kgwctl: truncated: <reason>]".
const TruncationPrefix = "[kgwctl: truncated: "

// truncatedReason starts the item reason of a cut text item, "truncated: <reason>".
const truncatedReason = "truncated: "

// MetaState is what the reader found for one format metadata file.
type MetaState struct {
	// Present means the archive has the file at its root.
	Present bool
	// Valid means the file decodes: JSON for manifest.json, JSON of the
	// footer's structure for redactions.json, UTF-8 text for errors.txt and
	// run.log.
	Valid bool
	// Clipped means the writer cut the file to its cap: a truncated manifest
	// or one with omitted entries, redactions.json with omitted files,
	// errors.txt with a truncation line anywhere (the writer appends its
	// grant lines after it), or run.log ending with the truncation line.
	Clipped bool
}

// manifestEnvelope is the JSON envelope of manifest.json. The item stays raw
// until its format version is known.
type manifestEnvelope struct {
	SchemaVersion string          `json:"schemaVersion"`
	Kind          string          `json:"kind"`
	Item          json.RawMessage `json:"item"`
}

// formatProbe reads only the format version of a manifest item.
type formatProbe struct {
	FormatVersion int `json:"formatVersion"`
}

// Finding is one rule and location that hit in a file, from redactions.json.
type Finding struct {
	Rule     string `json:"rule"`
	Location string `json:"location"`
	Count    int    `json:"count"`
}

// RedactedFile is one file's entry in redactions.json.
type RedactedFile struct {
	Path     string    `json:"path"`
	Findings []Finding `json:"findings"`
	// FindingsOmitted counts findings the writer left out for this file.
	FindingsOmitted int `json:"findingsOmitted,omitempty"`
}

// decodeManifest decodes manifest.json and checks its kind and format. It
// reads the format version before the other fields, so a newer format whose
// fields changed still reports its version.
func decodeManifest(data []byte, ok bool) (Manifest, MetaState, error) {
	if !ok {
		return Manifest{}, MetaState{}, ruleError(ErrMissingManifest, "no %s at the root", ManifestFile)
	}
	var env manifestEnvelope
	if err := decodeMeta(ManifestFile, data, &env); err != nil {
		// A decode limit error keeps its own rule as well.
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "%w", err)
	}
	if env.Kind != ManifestKind {
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "kind %q, want %s", env.Kind, ManifestKind)
	}
	if len(env.Item) == 0 || bytes.Equal(env.Item, []byte("null")) {
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "no item")
	}
	// The whole file passed the limits above, so these decodes are bounded.
	var p formatProbe
	if err := json.Unmarshal(env.Item, &p); err != nil {
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "formatVersion: %v", err)
	}
	switch {
	case p.FormatVersion < 0:
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "format %d", p.FormatVersion)
	case p.FormatVersion > FormatVersion:
		return Manifest{}, MetaState{}, &FormatTooNewError{Version: p.FormatVersion}
	}
	var m Manifest
	if err := json.Unmarshal(env.Item, &m); err != nil {
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "%s: %v", ManifestFile, err)
	}
	if err := nonNegativeCounters(m); err != nil {
		return Manifest{}, MetaState{}, err
	}
	s := m.Scope
	clipped := m.Truncated || m.ItemsOmitted > 0 || m.ReplicasOmitted > 0 || m.CollectorsOmitted > 0 ||
		s.InstallsOmitted > 0 || s.WorkloadNamespacesOmitted > 0 || s.OutsideBoundOmitted > 0
	for _, in := range s.Installs {
		clipped = clipped || in.Discovery.SelectorsOmitted > 0 || in.Discovery.UnwatchedOmitted > 0
	}
	return m, MetaState{Present: true, Valid: true, Clipped: clipped}, nil
}

// nonNegativeCounters refuses a manifest with a negative omission counter or
// member limit: a reader that checks a counter for zero would take it as no cut.
func nonNegativeCounters(m Manifest) error {
	s := m.Scope
	counters := map[string]int{
		"replicasOmitted": m.ReplicasOmitted, "collectorsOmitted": m.CollectorsOmitted, "itemsOmitted": m.ItemsOmitted,
		"scope.installsOmitted": s.InstallsOmitted, "scope.workloadNamespacesOmitted": s.WorkloadNamespacesOmitted,
		"scope.outsideBoundOmitted": s.OutsideBoundOmitted,
		"memberLimit.limit":         m.MemberLimit.Limit, "memberLimit.refused": m.MemberLimit.Refused,
	}
	for i, in := range s.Installs {
		counters[fmt.Sprintf("scope.installs[%d].discovery.selectorsOmitted", i)] = in.Discovery.SelectorsOmitted
		counters[fmt.Sprintf("scope.installs[%d].discovery.unwatchedOmitted", i)] = in.Discovery.UnwatchedOmitted
	}
	for _, name := range slices.Sorted(maps.Keys(counters)) {
		if counters[name] < 0 {
			return ruleError(ErrInvalidManifest, "%s is %d", name, counters[name])
		}
	}
	return nil
}

// rawFinding and rawFile decode one redactions.json entry with every
// required field checked for presence.
type rawFinding struct {
	Rule     *string `json:"rule"`
	Location *string `json:"location"`
	Count    *int    `json:"count"`
}

type rawFile struct {
	Path            *string            `json:"path"`
	Findings        *[]json.RawMessage `json:"findings"`
	FindingsOmitted *int               `json:"findingsOmitted"`
}

// redactionsState checks redactions.json and returns its well-formed file
// entries by path, and the paths whose entry is malformed or listed twice.
// It is invalid when it does not decode, it or an entry repeats a field, or
// an entry names no path, since such an entry could be any file's. It is
// clipped when the writer cut whole files; a file's own findingsOmitted
// stays with that file.
func redactionsState(data []byte, ok bool) (MetaState, map[string]RedactedFile, map[string]bool) {
	if !ok {
		return MetaState{}, nil, nil
	}
	var r struct {
		Files        *[]json.RawMessage `json:"files"`
		FilesOmitted *int               `json:"filesOmitted"`
	}
	if decodeMeta(RedactionsFile, data, &r) != nil || !uniqueFields(data) || r.Files == nil || r.FilesOmitted == nil || *r.FilesOmitted < 0 {
		return MetaState{Present: true}, nil, nil
	}
	files := make(map[string]RedactedFile, len(*r.Files))
	bad := map[string]bool{}
	for _, raw := range *r.Files {
		var p struct {
			Path *string `json:"path"`
		}
		if json.Unmarshal(raw, &p) != nil || !uniqueFields(raw) || p.Path == nil || *p.Path == "" {
			return MetaState{Present: true}, nil, nil
		}
		path := *p.Path
		f, valid := decodeRedactedFile(raw)
		if _, dup := files[path]; dup || bad[path] || !valid {
			bad[path] = true
			delete(files, path)
			continue
		}
		files[path] = f
	}
	return MetaState{Present: true, Valid: true, Clipped: *r.FilesOmitted > 0}, files, bad
}

// decodeRedactedFile decodes one entry, and false when a required field is
// missing, null, out of range or repeated in a finding.
func decodeRedactedFile(raw []byte) (RedactedFile, bool) {
	var e rawFile
	if json.Unmarshal(raw, &e) != nil || e.Findings == nil || (e.FindingsOmitted != nil && *e.FindingsOmitted < 0) {
		return RedactedFile{}, false
	}
	f := RedactedFile{Path: *e.Path, Findings: make([]Finding, 0, len(*e.Findings))}
	if e.FindingsOmitted != nil {
		f.FindingsOmitted = *e.FindingsOmitted
	}
	for _, rf := range *e.Findings {
		var fd *rawFinding
		if json.Unmarshal(rf, &fd) != nil || !uniqueFields(rf) {
			return RedactedFile{}, false
		}
		if fd == nil || fd.Rule == nil || *fd.Rule == "" || fd.Location == nil || fd.Count == nil || *fd.Count < 1 {
			return RedactedFile{}, false
		}
		f.Findings = append(f.Findings, Finding{Rule: *fd.Rule, Location: *fd.Location, Count: *fd.Count})
	}
	return f, true
}

// uniqueFields reports whether data is a JSON object whose keys are all
// different once folded as encoding/json matches field names (foldKey), so
// no later field can replace an earlier one. Values are not inspected.
func uniqueFields(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || seen[foldKey(k)] {
			return false
		}
		seen[foldKey(k)] = true
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			return false
		}
	}
	return true
}

// textState checks errors.txt or run.log.
func textState(name string, data []byte, ok bool) MetaState {
	if !ok {
		return MetaState{}
	}
	clipped := endsTruncated(data)
	if name == ErrorsFile {
		clipped = hasTruncationLine(data)
	}
	return MetaState{Present: true, Valid: utf8.Valid(data), Clipped: clipped}
}

// endsTruncated reports whether data ends with the writer's truncation line.
func endsTruncated(data []byte) bool {
	body, ok := bytes.CutSuffix(data, []byte("]\n"))
	if !ok {
		return false
	}
	last := body[bytes.LastIndexByte(body, '\n')+1:]
	return bytes.HasPrefix(last, []byte(TruncationPrefix))
}

// hasTruncationLine reports whether any line of data is the writer's
// truncation line.
func hasTruncationLine(data []byte) bool {
	for line := range bytes.Lines(data) {
		line = bytes.TrimSuffix(line, []byte("\n"))
		if bytes.HasPrefix(line, []byte(TruncationPrefix)) && bytes.HasSuffix(line, []byte("]")) {
			return true
		}
	}
	return false
}
