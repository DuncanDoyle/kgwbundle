// Package kgwbundle is the wire format of kgwctl support bundles: the types of
// manifest.json, the format metadata paths, the format version, the member
// limits, and a reader for untrusted bundles.
//
// The types use plain fields (strings, numbers, times), so any reader can
// decode a bundle without the writer's Kubernetes dependencies. The writer
// converts its own types to these when it writes the manifest.
//
// Read checks an archive in memory against the reader limits and reconciles
// the manifest with the members. A rule violation makes the archive
// unreadable. Read decodes only the format metadata; payload members stay
// bytes.
//
// # Payloads
//
// Every reader decodes payloads through this package, so all decide alike.
// A payload that fails its decode makes its item unusable as evidence, a
// coverage gap; it never makes the archive unreadable.
//
//   - YAML objects (content type "object") and JSON items (content type
//     "json") go through DecodePayload, which applies DecodeYAML with
//     DefaultYAMLLimits or DecodeJSON with DefaultJSONLimits. DecodeEvidence
//     applies the evidence rule and this decode in one call, for the content
//     type the caller expects. A writer checks an object with CheckYAML
//     before it commits it. DecodeServed, DecodeCRDs and DecodeCheckProducer
//     do this for the JSON items with wire types: Served, CRDs and Producer.
//   - A config dump (content type "config-dump") is not decoded here.
//     DumpEvidence checks its depth and node count with DefaultDumpLimits,
//     then hands a usable dump's bytes to the consumer's Envoy parser as
//     they are. What that parser could not read shows in ListenerSections,
//     and ListenerEvidence makes it a gap.
//   - Text and Prometheus members are read as text.
//
// # Evidence
//
// ItemEvidence applies the evidence rule to any item: committed, not
// truncated, and for an item from a Pod, a source that joins an inventoried
// replica by namespace, Pod and UID with identity "verified". DumpEvidence
// builds on it for a proxy replica's config dump, ListenerEvidence applies
// the listener section rule, and UnreliableMessages the redaction rule.
// Bundle.Committed stays the raw reconciliation, for coverage.
// Bundle.Missing lists the inputs format 0 lacks.
//
// Changes are additive within a major version, and readers ignore unknown
// fields. A manifest without formatVersion is format 0 (kgwctl v0.1.x).
package kgwbundle
