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

Three JSON items have wire types: `Served` (`cluster/served.json`, the API server's served kinds and discovery failures), `CRDs` (`cluster/crds.json`, Gateway API CRD names, served versions, bundle version and channel) and the check report's `Producer` (`check/check.json`). `DecodeServed`, `DecodeCRDs` and `DecodeCheckProducer` read them through `DecodeEvidence`, then check the required shape. `{}`, `null`, a missing list or field, or a check report of another kind is a gap (`ReasonInvalidPayload`). Explicit empty lists are usable. kgwctl `v0.1.x` bundles have neither cluster file, and their check report has no producer. The producer's `module` and `registry` (`stock` or `custom`) and each install's controller `uid` are read leniently: missing or malformed is `Unknown` and never makes the report a gap. A CRD's `clippedAnnotations` names the bundle annotations whose value was too long to keep: that value is unknown, not absent.

`DecodeCheck` validates the whole check report: a known schema version, the item shape (`CheckReportShape`), known severities, and stored counts equal to the findings. `DecodeCheckFindings` returns its findings with their install, ID, code, severity and resource. A finding's `CompareState` is `present` (a usable key and reason), `absent` (a report written before kgwctl recorded `compare`) or `unusable`. A bad `compare` (null, no key, a value of the wrong type, or a key or reason holding the redaction marker) is `unusable` and never makes the report or the finding invalid.

```go
served, _, reason := kgwbundle.DecodeServed(b)
if reason != "" {
	// A coverage gap: no record, not committed, over the shared JSON limits, or the wrong shape.
}
```

The manifest scope's `outsideBound` lists the backend namespaces a `-n` run leaves out. It is a scope exclusion, shown but not a gap; no item records them. `outsideBoundOmitted` above zero marks the manifest clipped, like the other omission counters. A negative omission counter or member limit makes the manifest invalid, so a reader never reads it as "nothing cut".

`redactions.json` can be cut in two ways. `filesOmitted` above zero drops whole files and marks it clipped. An entry with `findingsOmitted` above zero, or a malformed or repeated entry, lists a file only in part: `Bundle.RedactionsPartial` reports it, and `UnreliableMessages` treats that file alone as unreliable.

The manifest's `proxyInventory` records the outcome of the run's proxy Pod list: `status` (`ok`, or the failed list's `denied`, `failed` or `timeout`) and `replicas`, the proxy replicas it kept. A failed list is also an item at `proxies` (`proxies/<namespace>` under `-n`), as before. Recording the success too lets a reader tell a successful empty list (`ok`, `0`) from a manifest that has no outcome at all, which is a gap. `ProxyInventory.Valid` requires one of those statuses and an explicit `replicas` of at least zero: an absent, null or negative count proves nothing, so the outcome is invalid. It survives bounding. Writers before module `v0.2.1` and format 0 don't record it.

`ItemEvidence`, `DecodeEvidence`, `DumpEvidence`, `ListenerEvidence` and `UnreliableMessages` hold the evidence and redaction rules, so every reader decides the same way. [`testdata/conformance`](testdata/conformance) has bundles that every reader must decode alike.

A rule violation in the archive makes it unreadable. A payload is different: decode YAML objects and JSON items through `DecodePayload` or `DecodeEvidence`, and one that fails the shared limits is an unusable item, a coverage gap, never an unreadable archive. A config dump is not decoded by this module. `DumpEvidence` checks its depth and node count (`DefaultDumpLimits`) and then hands its bytes to your Envoy parser, and `ListenerEvidence` turns what that parser could not read into a gap.

Member names are compared ignoring case by Unicode simple case folding, as `strings.EqualFold` does. They are not Unicode-normalized.

Changes are additive within a major version, and readers ignore unknown fields. A manifest without `formatVersion` is format 0 (kgwctl `v0.1.x`).

## Writer facts

From module `v0.3.0` a writer records facts that offline analysis needs, each behind a guarantee in `Manifest.Guarantees`. `Bundle.Guaranteed` reports one. A fact without its guarantee is unknown, so a reader tells an older writer from a writer that found nothing. Writers before `v0.3.0` and format 0 record none of them. A malformed new field makes its fact unknown and leaves the manifest readable; `listsOmitted` or `foundOmitted` above zero clips the manifest, like the other omission counters.

- `lists` covers list outcomes and read windows. `Bundle.Lists` returns the valid outcomes, each with its committed members, and whether the bundle has usable list facts at all. `ProveList` decides whether one list proves its population: a `complete` or `filtered` outcome whose committed members and decoded entries match the writer's counts and the identity check of its shape. An empty list proves its domain empty only for the built-in kinds `EmptyListProvable` names, never for a custom resource. `List.Fallback` says whether a failed list allows another read of the same objects. `Record.Membership` tells a list member from an independent read; an item with neither is unknown. `ReadWindow` returns an item's own window or its list's, on the writer's clock; `capturedAt` is never a read time.
- `install-detection` covers what install detection saw. `InstallDetection` returns it with an empty reason only when detection is complete, no candidate was rejected and the found installs are present and not cut. These conditions are necessary, not sufficient: whether they rule out a competing install is the consumer's rule.
- `labels-marked` means every rewritten `metadata.labels` value holds `RedactionMarker`, so `LabelRewritten` tells the API server's values from rewritten ones. `SelectorsWhole` reports whether a discovery scope is recorded whole enough to use for assignment.

```go
if lists, ok := b.Lists(); ok {
	for _, l := range lists {
		if _, reason := b.ProveList(l.Outcome.ID); reason != "" {
			// Not proven: the list holds what it holds, and says nothing about what is absent.
		}
	}
}
w, ok := b.ReadWindow("controller/kgateway-system/kgateway-abc/metrics.txt")
_, found, reason := b.InstallDetection()
```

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

JSON must be valid UTF-8: the decoder would grow each invalid byte to a three-byte rune.

The node budgets were chosen from the sampled heap of one decode into an `any` for the shapes `TestDecodeMemory` generates: the most nodes in dense shapes, one string or scalar at the byte cap, and the node budget with the rest of the byte cap in strings. Each figure is the increase of `/memory/classes/heap/objects:bytes` above the heap before the decode, with only that input resident (Apple M-series, Go 1.26; the CI runner, linux/amd64, peaks higher and is listed where it differs). These are measurements of the named shapes, not a bound proven for every input. Peaks vary with GC timing between runs, and grow when the process holds other memory, since the garbage collector lets garbage accumulate in proportion to the live heap. For the generated shapes the test fails when a JSON shape passes 320Mi or a YAML shape passes 384Mi; both are regression guards, not targets. The writer-shaped rows are logged only, with no bound.

| Shape | Bytes | Nodes | Peak above baseline |
|---|---|---|---|
| JSON, one-key objects at 1.5Mi nodes | 4.0Mi | 1 572 862 | 204Mi (CI 187Mi) |
| JSON, one-key objects with long values, at 1.5Mi nodes and 64Mi | 64Mi | 1 572 862 | 206Mi (CI 261Mi) |
| JSON, one string of `\"` escapes, 64Mi | 64Mi | 1 | 96Mi |
| YAML, mappings of 1 024 keys at 1Mi nodes | 5.0Mi | 1 047 553 | 281–321Mi |
| YAML, mappings of 1 024 keys with long values, at 1Mi nodes and 16Mi | 16Mi | 1 047 553 | 300–305Mi (CI 329Mi) |
| YAML, one-key mappings with long values, at 1Mi nodes and 16Mi | 16Mi | 1 048 575 | 238–242Mi |
| YAML, one `!!binary` scalar, 16Mi | 16Mi | 4 | 59Mi |
| `certs.json`, 16Mi, writer-shaped (88 nodes/KiB), logged only | 16Mi | 1 444 888 | 87Mi |
| `pods.yaml`, 11Mi, writer-shaped (87.6 nodes/KiB), logged only | 11Mi | 986 133 | 216Mi |
| `events.yaml`, 11Mi, writer-shaped (90.7 nodes/KiB), logged only | 11Mi | 1 021 587 | 229–230Mi |

At the 1Mi YAML node budget the two wide-mapping shapes are the highest YAML peaks measured: up to 321Mi, most runs 281–305Mi (329Mi on the CI runner). A process that holds an archive or other data in memory can peak higher.

The YAML budget of 1Mi nodes admits writer Pod lists up to about 11.7Mi and Event lists up to about 11.3Mi. A larger list (a 16Mi Pod list needs about 1.43M nodes and peaks at about 317Mi) is over the budget: the writer drops it with reason `structural limit`, and readers treat it as a coverage gap (D-039).

## License

Apache-2.0, see [LICENSE](LICENSE).
