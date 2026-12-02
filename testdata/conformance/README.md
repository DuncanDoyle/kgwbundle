# Conformance fixtures

Bundles that every reader of the format must decode the same way. Each archive has a JSON summary next to it with what this module decides for it. Another reader passes when it reaches the same result.

## `writer/`

Archives written by the real kgwctl writer, with fake clients: a Kubernetes API server from envtest, and fakes for the Envoy admin port, Pod logs and metrics scrapes. The envtest Gateway API CRDs carry one bundle version and channel, as a real cluster does. `v0.1.1.tar.gz` comes from the kgwctl `v0.1.1` writer (format 0). Every other archive comes from the current writer (format 1).

Each `<name>.json` holds:

- `intent`: what the archive shows.
- `bundle`: the reader's result. It has the format, the missing inputs (`Missing`), the metadata state, the omission counters and the collectors. It has every record of the manifest, in manifest order. Each committed record has `UnreliableMessages` (`unreliableMessages`) and its evidence reason (`evidence`, `usable` when it is evidence): from `DecodeEvidence` with the recorded content type for objects and JSON items, else from `ItemEvidence`. A summary lists at most 100 records and counts the rest in `recordsNotListed`. `replicas` has `DumpEvidence` for each proxy replica.
- `bundle.check`: the recorded check report's `incomplete` inputs and each install's state and finding counts. No fixture is meant to carry a recorded finding, so none can mask a listener finding or a gap. `TestConformanceWriter` fails on any error or warning.
- `bundle.listeners`: the listener section facts that an Envoy parser must report for the first proxy replica's dump, and what `ListenerEvidence` decides from them: `eligible` (the valid entries of the used section count as evidence) and `complete` (no gap). Indexes are positions in the dump's `configs` list. The module does not parse Envoy configuration, so a consumer checks its own parser against these facts.
- `bundle.api`: what `DecodeServed`, `DecodeCRDs` and `DecodeCheckProducer` decide: the evidence reason, the served resource count and discovery failures, the Gateway API CRDs and the producer. Every format 1 fixture has all three; `v0.1.1` has the check report without a producer and neither cluster file (`no record`).
- `bundle.scope`: the manifest's scope, `outsideBound` included.
- `bundle.proxyInventory`: the manifest's proxy inventory outcome, `null` when absent (`v0.1.1` and the synthetic archives).
- `bundle.redactionsPartial`: what `Bundle.RedactionsPartial` decides.

`cut-manifest` and `bounded-manifest` have items left out of the manifest: the first because a collector failed more items than the writer lists, the second because the manifest passes its cap and the writer cuts the items list. `partial-discovery` has `batch/v1` marked stale in discovery: `served.json` is usable and lists the failure, and the `api` collector is `partial`. `outside-bound` is a `-n default` run whose route has a backend in namespace `backend`: the scope's `outsideBound` names it, no item records it, and the manifest is not clipped. No writer fixture has a minimal manifest (`truncated`) or refused members: the writer caps every field the minimal manifest keeps, and refusing members takes about 200 000 of them. `reader/` covers refused members instead.

The listener fixtures have crafted config dumps inside writer-produced bundles: a listener with `error_state`, a rejected listener, an empty, missing or undecodable listeners section, `null` entries, two sections where the last fails, an earlier malformed section before a valid last one, and a malformed entry next to a listener with `error_state`. `dump-too-deep` has a config dump nested past `DefaultDumpLimits`, so `DumpEvidence` finds it unusable. The fake admin port adds an EDS section only when the writer asks for endpoints, so `no-endpoints` has none.

## `hostile/`

Archives that `Read` must refuse, built by `hostileCases` in `limits_test.go`. Each `<name>.json` names the case (`intent`), the rule error text (`error`) and the total cap to read with (`maxTotal`, zero for the default). `TestConformanceHostile` checks that the archives are exactly the cases that fit 64Ki, each with its rule. The archive with too many members is too large to keep, so only `TestMemberCount` builds it.

## `payload/`

Archives that `Read` accepts, built by `payloadCases` in `conformance_test.go`. Each holds an item whose payload fails the shared bounded decode (a JSON item nested too deep, a YAML object with an anchor and an alias) next to a valid object. Each `<name>.json` lists every item with its content type, the reason `DecodeEvidence` gives (`evidence`) and the rule its decode error wraps (`error`). The failing item is unusable, a coverage gap; the archive stays readable.

## `reader/`

Synthetic archives, built by `readerCases` in `conformance_test.go`, for manifest states that no small writer fixture reaches. `refused-members` has `memberLimit.refused: 2` with two items dropped for the member limit and one item cut from the manifest. `outside-bound-cut` has `outsideBoundOmitted: 3`, which clips the manifest. Each `<name>.json` has the same `bundle` summary as a writer fixture.

## Regenerate

The summaries are reviewed in the diff, not just regenerated.

1. Write the current writer's archives from a kgwctl checkout, with envtest installed as for `make test`:

   ```sh
   KGWBUNDLE_CONFORMANCE_DIR=<this module>/testdata/conformance/writer \
   KUBEBUILDER_ASSETS=<envtest assets> \
     go test ./internal/app -run TestConformanceFixtures -count=1
   ```

2. Rewrite the summaries and the hostile, payload and reader archives in this module:

   ```sh
   go test -run TestConformance -update ./...
   ```

3. Review the diff of every `.json` file.

`v0.1.1.tar.gz` is kept as it is. It was written once by a test at the kgwctl `v0.1.1` tag that ran `kgwctl bundle` against envtest with the same fakes and an active listener in the config dump.
