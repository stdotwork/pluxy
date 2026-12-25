# Shared manifest cases

`cases.json` lists package-root manifests that both core's installer tests (Go) and the desktop
app's tests (Rust) check.

| Field | Meaning |
| --- | --- |
| `manifest_valid` | Whether the manifest is valid. |
| `core_error` | A substring of the error core's install gives, or empty when core installs it as a provider. Core refuses valid app-only manifests. |
| `provider_index` | When `true`, the case is checked with a registry index that lists the package as a provider of protocol 0. |

Fixtures use `linux/amd64` keys; tests on other platforms replace only those keys. No fixture holds a
private key or a signed archive.
