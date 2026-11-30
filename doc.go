// Package kgwbundle is the wire format of kgwctl support bundles: the types of
// manifest.json, the format metadata paths, the format version, the member
// limits, and a reader for untrusted bundles.
//
// The types use plain fields (strings, numbers, times), so any reader can
// decode a bundle without the writer's Kubernetes dependencies. The writer
// converts its own types to these when it writes the manifest.
//
// Read checks an archive in memory against the reader limits and reconciles
// the manifest with the members. DecodeJSON and DecodeYAML decode payload
// content with bounded depth, node count and aliases.
//
// DumpEvidence and ListenerEvidence apply the replica evidence rule, and
// UnreliableMessages the redaction rule, so every reader decides the same
// way. Bundle.Missing lists the inputs format 0 lacks.
//
// Changes are additive within a major version, and readers ignore unknown
// fields. A manifest without formatVersion is format 0 (kgwctl v0.1.x).
package kgwbundle
