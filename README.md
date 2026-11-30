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
ev, reason := kgwbundle.DecodeEvidence(b, "resources/gateway.networking.k8s.io/HTTPRoute/default/r.yaml", kgwbundle.ContentObject, &route)
```

`ItemEvidence`, `DecodeEvidence`, `DumpEvidence`, `ListenerEvidence` and `UnreliableMessages` hold the evidence and redaction rules, so every reader decides the same way. [`testdata/conformance`](testdata/conformance) has bundles that every reader must decode alike.

A rule violation in the archive makes it unreadable. A payload is different: decode YAML objects and JSON items through `DecodePayload` or `DecodeEvidence`, and one that fails the shared limits is an unusable item, a coverage gap, never an unreadable archive. A config dump is not decoded by this module. `DumpEvidence` checks its depth and node count (`DefaultDumpLimits`) and then hands its bytes to your Envoy parser, and `ListenerEvidence` turns what that parser could not read into a gap.

Member names are compared ignoring case by Unicode simple case folding, as `strings.EqualFold` does. They are not Unicode-normalized.

Changes are additive within a major version, and readers ignore unknown fields. A manifest without `formatVersion` is format 0 (kgwctl `v0.1.x`).

## Limits

The limits are part of the format version.

| Limit | Value |
|---|---|
| Payload member | 64Mi (`MaxPayloadSize`) |
| Members | 200 000 logical entries (`MaxMembers`) |
| Total uncompressed | caller-set, default 512Mi |
| YAML object (`DefaultYAMLLimits`) | 16Mi, depth 128, 1Mi estimated nodes, 1 024 keys per mapping, no anchors or aliases |
| JSON item (`DefaultJSONLimits`) | 64Mi, depth 128, 1.5Mi nodes |
| Config dump pre-check (`DefaultDumpLimits`) | 64Mi, depth 128, 8Mi nodes |

The node budgets are set against the peak heap of one decode into an `any`, sampled from `/memory/classes/heap/objects:bytes` with the input resident (`TestDecodeMemory`, Apple M-series, Go 1.26). The bound is 256Mi per JSON decode and 300Mi per YAML decode; the test fails above either.

| Input | Bytes | Nodes | Peak heap |
|---|---|---|---|
| JSON at 1.5Mi nodes, worst shape (one-key objects) | 4.0Mi | 1 572 862 | 204Mi |
| JSON, 64Mi string | 64Mi | 1 | 64Mi |
| `certs.json`, 16Mi, writer-shaped (88 nodes/KiB) | 16Mi | 1 444 888 | 96Mi |
| YAML at 1Mi nodes, worst shape (mappings of 1 024 keys) | 5.0Mi | 1 047 553 | 279Mi |
| YAML at 1Mi nodes, one-key mappings | 1.8Mi | 1 048 575 | 223Mi |
| `pods.yaml`, 11Mi, writer-shaped (87.6 nodes/KiB) | 11Mi | 986 133 | 235Mi |
| `events.yaml`, 11Mi, writer-shaped (90.7 nodes/KiB) | 11Mi | 1 021 587 | 242Mi |

The YAML budget of 1Mi nodes admits writer Pod lists up to about 11.7Mi and Event lists up to about 11.3Mi. A larger list (a 16Mi Pod list needs about 1.43M nodes and peaks at 333Mi) is over the budget: the writer drops it with reason `structural limit`, and readers treat it as a coverage gap (D-039).

## License

Apache-2.0, see [LICENSE](LICENSE).
