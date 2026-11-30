# kgwbundle

The wire format of [kgwctl](https://github.com/DuncanDoyle/kgwctl) support bundles: the `manifest.json` types, the format metadata paths, the format version, the member limits and a reader for untrusted bundles. kgwctl writes bundles with it, and any reader can decode them without kgwctl's dependencies. The module depends on the Go standard library and `go.yaml.in/yaml/v3` only.

```go
import "github.com/DuncanDoyle/kgwbundle"

// Read checks the archive in memory; it writes nothing to disk.
b, err := kgwbundle.Read(os.Stdin, kgwbundle.ReadOptions{MaxTotal: 512 << 20})
if err != nil {
	// Match the rule with errors.Is: kgwbundle.ErrFormatTooNew, kgwbundle.ErrDuplicate, ...
}
// DecodeEvidence applies the evidence rule and the shared payload limits.
var route map[string]any
ev, reason := kgwbundle.DecodeEvidence(b, "resources/gateway.networking.k8s.io/HTTPRoute/default/r.yaml", &route)
```

`ItemEvidence`, `DecodeEvidence`, `DumpEvidence`, `ListenerEvidence` and `UnreliableMessages` hold the evidence and redaction rules, so every reader decides the same way. [`testdata/conformance`](testdata/conformance) has bundles that every reader must decode alike.

A rule violation in the archive makes it unreadable. A payload is different: decode YAML objects and JSON items through `DecodePayload` or `DecodeEvidence`, and one that fails the shared limits is an unusable item, a coverage gap, never an unreadable archive. A config dump is not decoded by this module. `DumpEvidence` hands its bytes, at most `MaxPayloadSize`, to your Envoy parser, and `ListenerEvidence` turns what that parser could not read into a gap.

Member names are compared ignoring case by Unicode simple case folding, as `strings.EqualFold` does. They are not Unicode-normalized.

Changes are additive within a major version, and readers ignore unknown fields. A manifest without `formatVersion` is format 0 (kgwctl `v0.1.x`).

## License

Apache-2.0, see [LICENSE](LICENSE).
