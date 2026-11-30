// Package kgwbundle is the wire format of kgwctl support bundles: the types of
// manifest.json, the format metadata paths, the format version and the member
// limits.
//
// The types use plain fields (strings, numbers, times) and depend on the
// standard library only, so any reader can decode a bundle without the
// writer's Kubernetes dependencies. The writer converts its own types to these
// when it writes the manifest.
//
// Changes are additive within a major version, and readers ignore unknown
// fields. A manifest without formatVersion is format 0 (kgwctl v0.1.x).
package kgwbundle
