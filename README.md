# kgwbundle

The wire format of [kgwctl](https://github.com/DuncanDoyle/kgwctl) support bundles: the `manifest.json` types, the format metadata paths, the format version and the member limits. kgwctl writes bundles with it, and any reader can decode them without kgwctl's dependencies. The module depends on the Go standard library only.

```go
import "github.com/DuncanDoyle/kgwbundle"
```

Changes are additive within a major version, and readers ignore unknown fields. A manifest without `formatVersion` is format 0 (kgwctl `v0.1.x`).

## License

Apache-2.0, see [LICENSE](LICENSE).
