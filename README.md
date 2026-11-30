# kgwbundle

The wire format of [kgwctl](https://github.com/DuncanDoyle/kgwctl) support bundles: the `manifest.json` types, the format metadata paths, the format version, the member limits and a reader for untrusted bundles. kgwctl writes bundles with it, and any reader can decode them without kgwctl's dependencies. The module depends on the Go standard library and `go.yaml.in/yaml/v3` only.

```go
import "github.com/DuncanDoyle/kgwbundle"

// Read checks the archive in memory; it writes nothing to disk.
b, err := kgwbundle.Read(os.Stdin, kgwbundle.ReadOptions{MaxTotal: 512 << 20})
if err != nil {
	// Match the rule with errors.Is: kgwbundle.ErrFormatTooNew, kgwbundle.ErrDuplicate, ...
}
rec, data, ok := b.Committed("proxies/gw/p-0/config_dump.json")
```

`DumpEvidence`, `ListenerEvidence` and `UnreliableMessages` hold the evidence and redaction rules, so every reader decides the same way. [`testdata/conformance`](testdata/conformance) has bundles that every reader must decode alike.

Changes are additive within a major version, and readers ignore unknown fields. A manifest without `formatVersion` is format 0 (kgwctl `v0.1.x`).

## License

Apache-2.0, see [LICENSE](LICENSE).
