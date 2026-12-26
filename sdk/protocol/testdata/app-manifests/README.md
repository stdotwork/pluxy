# Shared manifest cases

`cases.json` lists package-root manifests that both core's installer tests (Go) and the desktop
app's tests (Rust) check.

| Field | Meaning |
| --- | --- |
| `manifest_valid` | Whether the manifest is valid. |
| `core_error` | A substring of the error core's install gives, or empty when core installs it as a provider. The valid app-only manifests here are refused; no case covers a native add-on of kind `client`, which core does install. |
| `provider_index` | When `true`, the case is checked with a registry index that lists the package as a provider of protocol 0. |

Fixtures use `linux/amd64` keys. Core's test (`tests/e2e/packages_test.go`) replaces them with the
platform it runs on and renames the programs to the ones it packs; the app's test reads the files as
they are. No fixture holds a private key or a signed archive.
