package kgwbundle

import (
	"bytes"
	"encoding/json"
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
	// Valid means the file decodes: JSON for manifest.json and
	// redactions.json, UTF-8 text for errors.txt and run.log.
	Valid bool
	// Clipped means the writer cut the file to its cap: a truncated manifest
	// or one with omitted entries, redactions.json with omitted files, or a
	// text file ending with the truncation line.
	Clipped bool
}

// manifestEnvelope is the JSON envelope of manifest.json.
type manifestEnvelope struct {
	SchemaVersion string    `json:"schemaVersion"`
	Kind          string    `json:"kind"`
	Item          *Manifest `json:"item"`
}

// RedactedFile is one file's entry in redactions.json.
type RedactedFile struct {
	Path string `json:"path"`
	// Findings are the file's findings, undecoded.
	Findings []json.RawMessage `json:"findings"`
	// FindingsOmitted counts findings the writer left out for this file.
	FindingsOmitted int `json:"findingsOmitted,omitempty"`
}

// redactionsFile is redactions.json.
type redactionsFile struct {
	Files        []RedactedFile `json:"files"`
	FilesOmitted int            `json:"filesOmitted"`
}

// decodeManifest decodes manifest.json and checks its kind and format.
func decodeManifest(data []byte, ok bool) (Manifest, MetaState, error) {
	if !ok {
		return Manifest{}, MetaState{}, ruleError(ErrMissingManifest, "no %s at the root", ManifestFile)
	}
	var env manifestEnvelope
	if err := decodeMeta(ManifestFile, data, &env); err != nil {
		// A decode limit error keeps its own rule as well.
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "%w", err)
	}
	switch {
	case env.Kind != ManifestKind:
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "kind %q, want %s", env.Kind, ManifestKind)
	case env.Item == nil:
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "no item")
	case env.Item.FormatVersion < 0:
		return Manifest{}, MetaState{}, ruleError(ErrInvalidManifest, "format %d", env.Item.FormatVersion)
	case env.Item.FormatVersion > FormatVersion:
		return Manifest{}, MetaState{}, &FormatTooNewError{Version: env.Item.FormatVersion}
	}
	m := *env.Item
	s := m.Scope
	clipped := m.Truncated || m.ItemsOmitted > 0 || m.ReplicasOmitted > 0 || m.CollectorsOmitted > 0 ||
		s.InstallsOmitted > 0 || s.WorkloadNamespacesOmitted > 0
	for _, in := range s.Installs {
		clipped = clipped || in.Discovery.SelectorsOmitted > 0 || in.Discovery.UnwatchedOmitted > 0
	}
	return m, MetaState{Present: true, Valid: true, Clipped: clipped}, nil
}

// redactionsState checks redactions.json and returns its files by path. It is
// clipped when the writer cut whole files; a file's own findingsOmitted stays
// with that file.
func redactionsState(data []byte, ok bool) (MetaState, map[string]RedactedFile) {
	if !ok {
		return MetaState{}, nil
	}
	var r redactionsFile
	if decodeMeta(RedactionsFile, data, &r) != nil {
		return MetaState{Present: true}, nil
	}
	files := make(map[string]RedactedFile, len(r.Files))
	for _, f := range r.Files {
		files[f.Path] = f
	}
	return MetaState{Present: true, Valid: true, Clipped: r.FilesOmitted > 0}, files
}

// textState checks errors.txt or run.log.
func textState(data []byte, ok bool) MetaState {
	if !ok {
		return MetaState{}
	}
	return MetaState{Present: true, Valid: utf8.Valid(data), Clipped: endsTruncated(data)}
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
