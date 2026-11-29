# Common manifest cases

`cases.json` lists package-root manifests shared by Go installer checks and the app's Rust checks.
`manifest_valid` says whether the manifest is valid; `core_error` is the expected substring of
core's install error, or empty for a successful provider install. Core refuses valid app-only
manifests; `provider_index: true` tests one when the registry advertises provider protocol 0.

Fixtures use `linux/amd64` keys; tests on other platforms replace only those keys. No fixture
contains a private key or signed artifact.
