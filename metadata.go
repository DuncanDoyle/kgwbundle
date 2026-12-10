package kgwbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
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
		s.InstallsOmitted > 0 || s.WorkloadNamespacesOmitted > 0 || s.OutsideBoundOmitted > 0 ||
		m.ListsOmitted > 0 || s.FoundOmitted > 0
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

// The fields that format 1 added in module v0.3.0 decode leniently: a
// malformed one makes only its fact unknown, never the manifest unreadable.
// The UnmarshalJSON methods below take them out of the strict decode and
// mark the ones that fail.

// isNull reports whether raw is the JSON null.
func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// counter decodes a non-negative count; absent is zero, and false means
// malformed.
func counter(raw json.RawMessage) (int, bool) {
	var n int
	if raw == nil {
		return 0, true
	}
	if isNull(raw) || json.Unmarshal(raw, &n) != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// UnmarshalJSON decodes a manifest item. Malformed guarantees read as none;
// malformed lists or listsOmitted make the list facts unknown.
func (m *Manifest) UnmarshalJSON(data []byte) error {
	type plain Manifest
	aux := struct {
		*plain
		Guarantees   json.RawMessage `json:"guarantees"`
		Lists        json.RawMessage `json:"lists"`
		ListsOmitted json.RawMessage `json:"listsOmitted"`
	}{plain: (*plain)(m)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	m.Guarantees, m.Lists, m.listsBad = nil, nil, false
	if aux.Guarantees != nil && json.Unmarshal(aux.Guarantees, &m.Guarantees) != nil {
		m.Guarantees = nil
	}
	if aux.Lists != nil && (isNull(aux.Lists) || json.Unmarshal(aux.Lists, &m.Lists) != nil) {
		m.Lists, m.listsBad = nil, true
	}
	var ok bool
	if m.ListsOmitted, ok = counter(aux.ListsOmitted); !ok {
		m.listsBad = true
	}
	return nil
}

// UnmarshalJSON decodes an item. A malformed or empty list, or a malformed,
// incomplete or reversed observed window, is marked; Record.Membership and
// Bundle.ReadWindow then read unknown.
func (it *Item) UnmarshalJSON(data []byte) error {
	type plain Item
	aux := struct {
		*plain
		List     json.RawMessage `json:"list"`
		Observed json.RawMessage `json:"observed"`
	}{plain: (*plain)(it)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	it.List, it.Observed, it.listBad, it.observedBad = "", Observed{}, false, false
	if aux.List != nil && (isNull(aux.List) || json.Unmarshal(aux.List, &it.List) != nil || it.List == "") {
		it.List, it.listBad = "", true
	}
	if aux.Observed != nil && (isNull(aux.Observed) || json.Unmarshal(aux.Observed, &it.Observed) != nil || !it.Observed.valid()) {
		it.Observed, it.observedBad = Observed{}, true
	}
	return nil
}

// UnmarshalJSON decodes a scope. A malformed detection, found or
// foundOmitted field is marked; Bundle.InstallDetection then reads unknown.
func (s *Scope) UnmarshalJSON(data []byte) error {
	type plain Scope
	aux := struct {
		*plain
		Detection    json.RawMessage `json:"detection"`
		Found        json.RawMessage `json:"found"`
		FoundOmitted json.RawMessage `json:"foundOmitted"`
	}{plain: (*plain)(s)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	s.Detection, s.Found, s.detectionBad, s.foundBad = nil, nil, false, false
	if aux.Detection != nil && (isNull(aux.Detection) || json.Unmarshal(aux.Detection, &s.Detection) != nil) {
		s.Detection, s.detectionBad = nil, true
	}
	if aux.Found != nil && (isNull(aux.Found) || json.Unmarshal(aux.Found, &s.Found) != nil) {
		s.Found, s.foundBad = nil, true
	}
	var ok bool
	if s.FoundOmitted, ok = counter(aux.FoundOmitted); !ok {
		s.foundBad = true
	}
	return nil
}

// UnmarshalJSON decodes a discovery scope. A malformed selectorsClipped is
// marked; Bundle.SelectorsWhole then reports false.
func (d *DiscoveryScope) UnmarshalJSON(data []byte) error {
	type plain DiscoveryScope
	aux := struct {
		*plain
		SelectorsClipped json.RawMessage `json:"selectorsClipped"`
	}{plain: (*plain)(d)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	var ok bool
	d.SelectorsClipped, ok = counter(aux.SelectorsClipped)
	d.clippedBad = !ok
	return nil
}

// Guaranteed reports whether the manifest carries guarantee g, such as
// GuaranteeLists.
func (b *Bundle) Guaranteed(g string) bool { return slices.Contains(b.manifest.Guarantees, g) }

// RedactionMarker is the text every redaction rule that can rewrite a
// metadata.labels value leaves in it.
const RedactionMarker = "[redacted]"

// LabelRewritten reports whether redaction rewrote a metadata.labels value.
// Under GuaranteeLabelsMarked every rewritten value holds RedactionMarker,
// and since "[" and "]" are not valid in a label value, any other value is
// exactly the API server's.
func LabelRewritten(value string) bool { return strings.Contains(value, RedactionMarker) }

// Rendered selectors with a fixed meaning.
const (
	// SelectorMatchAll is an empty selector, which matches everything.
	SelectorMatchAll = "<none>"
	// SelectorError is a selector that could not be rendered.
	SelectorError = "<error>"
)

// SelectorsWhole reports whether d is recorded whole, which a discovery
// scope needs before a consumer uses it for assignment. The bundle must
// carry GuaranteeLabelsMarked, with a well-formed clipped count, and d's
// mode must be "all", or "selectors" with at least one selector, none
// omitted or clipped, and none holding RedactionMarker or being
// SelectorError. Any other mode, such as "unknown" or
// "namespaces-unreadable", reports false. It does not parse the selectors;
// one that does not parse makes the scope unusable too, and
// SelectorMatchAll matches everything.
func (b *Bundle) SelectorsWhole(d DiscoveryScope) bool {
	if !b.Guaranteed(GuaranteeLabelsMarked) || d.clippedBad {
		return false
	}
	switch d.Mode {
	case "all":
		return true
	case "selectors":
	default:
		return false
	}
	if len(d.Selectors) == 0 || d.SelectorsOmitted != 0 || d.SelectorsClipped != 0 {
		return false
	}
	for _, sel := range d.Selectors {
		if sel == SelectorError || LabelRewritten(sel) {
			return false
		}
	}
	return true
}

// Reasons of InstallDetection. Each means no consumer may rule out a
// competing install.
const (
	// ReasonNotGuaranteed means the manifest does not carry the guarantee.
	ReasonNotGuaranteed Reason = "fact not guaranteed by the writer"
	// ReasonDetectionUnknown means the detection outcome is missing or
	// malformed.
	ReasonDetectionUnknown Reason = "install detection outcome unknown"
	// ReasonDetectionIncomplete means detection did not complete.
	ReasonDetectionIncomplete Reason = "install detection incomplete"
	// ReasonFoundUnknown means the found installs are missing, malformed or
	// cut.
	ReasonFoundUnknown Reason = "found installs missing or cut"
	// ReasonFoundAmbiguous means two found installs share an ID, so the ID
	// names neither for assignment or comparison.
	ReasonFoundAmbiguous Reason = "found install ID ambiguous"
	// ReasonFoundIDRedacted means a found install's ID holds RedactionMarker:
	// the writer's pattern pass rewrote it, as it rewrites the recorded check
	// report, so the ID cannot join check findings or name an install.
	ReasonFoundIDRedacted Reason = "found install ID redacted"
	// ReasonRejected means detection rejected candidates, which might be
	// competitors.
	ReasonRejected Reason = "install detection rejected candidates"
)

// InstallDetection returns the install detection outcome and the installs it
// found, and an empty Reason when the conditions hold without which no
// consumer may rule out a competing install: GuaranteeInstallDetection, a
// valid detection that is complete with no rejected candidate, and Found
// present, well-formed, not cut and with a distinct, unredacted ID per
// install. These are necessary, not sufficient;
// whether the facts suffice is the consumer's rule. A non-empty Reason still
// returns what decoded, for coverage.
func (b *Bundle) InstallDetection() (*Detection, []FoundInstall, Reason) {
	s := b.manifest.Scope
	switch {
	case !b.Guaranteed(GuaranteeInstallDetection):
		return s.Detection, s.Found, ReasonNotGuaranteed
	case s.detectionBad || !s.Detection.valid():
		return s.Detection, s.Found, ReasonDetectionUnknown
	case s.Detection.Status != DetectionComplete:
		return s.Detection, s.Found, ReasonDetectionIncomplete
	case s.foundBad || s.Found == nil || s.FoundOmitted > 0 || slices.ContainsFunc(s.Found, invalidFound):
		return s.Detection, s.Found, ReasonFoundUnknown
	case sharedID(s.Found):
		return s.Detection, s.Found, ReasonFoundAmbiguous
	case slices.ContainsFunc(s.Found, func(f FoundInstall) bool { return strings.Contains(f.ID, RedactionMarker) }):
		return s.Detection, s.Found, ReasonFoundIDRedacted
	case *s.Detection.Rejected != 0:
		return s.Detection, s.Found, ReasonRejected
	}
	return s.Detection, s.Found, ""
}

// sharedID reports whether two found installs have the same ID.
func sharedID(found []FoundInstall) bool {
	seen := map[string]bool{}
	for _, f := range found {
		if seen[f.ID] {
			return true
		}
		seen[f.ID] = true
	}
	return false
}

// valid checks a detection's status, reason, rejected count and window.
func (d *Detection) valid() bool {
	if d == nil || d.Rejected != nil && *d.Rejected < 0 || d.Observed != (Observed{}) && !d.Observed.valid() {
		return false
	}
	switch d.Status {
	case DetectionComplete:
		return d.Reason == "" && d.Rejected != nil && d.Observed.valid()
	case DetectionIncomplete:
		return d.Reason == DetectionLoading || d.Reason == DetectionDenied || d.Reason == DetectionFailed
	}
	return false
}

// invalidFound reports whether a found install lacks its ID, its
// Deployment's namespace, name, UID or generation, or a known scope source.
func invalidFound(f FoundInstall) bool { return !f.valid() }

// valid checks that a found install has an ID, names its Deployment and a
// known scope source, with the Pod of a pod-sourced scope among its Pods.
func (f FoundInstall) valid() bool {
	// A dropped generation must never read as a rolled-out Deployment.
	if f.ID == "" || f.Namespace == "" || f.Deployment == "" || f.UID == "" || f.Generation < 1 {
		return false
	}
	switch f.ScopeSource {
	case ScopeFromPod:
		return f.ScopePod != nil && f.ScopePod.Name != "" && f.ScopePod.UID != "" &&
			slices.ContainsFunc(f.Pods, func(p FoundPod) bool { return p.Name == f.ScopePod.Name && p.UID == f.ScopePod.UID })
	case ScopeFromTemplate, ScopeAssumed:
		return true
	case ScopeFromProvider:
		return f.ScopeProvider != ""
	}
	return false
}
