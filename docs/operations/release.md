# Releasing

How a pluxy release is built, signed and published, and how to look after the release key.

## Versions and tags

A tag such as `v0.1.0` or `v0.1.0-rc.1` names both a pluxy release and a version of the Go module at
the repository root, so extension authors can pin the SDK to it. Use a
[semantic version](https://semver.org/spec/v2.0.0.html) without build metadata; numeric parts and
numeric prerelease identifiers have no leading zeros. The installer, archive names and container
tags use the version without the leading `v`. A v2 of the Go module would need a
[major version suffix](https://go.dev/ref/mod#major-version-suffixes) on its module path and imports.

Before tagging, check the versions:

- the tag sets the core and container versions;
- a build from a branch takes the core version from [core-release.json](../../desktop/core-release.json);
- the Linux desktop packages always take theirs from
  [tauri.conf.json](../../desktop/src-tauri/tauri.conf.json).

Once a tag is public, keep it on the same commit even if packaging fails, because Go may already
have recorded the module's checksum. Retry the same commit, or
[publish a new version](https://go.dev/doc/modules/publishing) for a code fix.

## What the release workflow does

`release.yml` runs on a `vX.Y.Z` or `vX.Y.Z-suffix` tag, on a manual run, and on pull requests that
touch its packaging files. Every run builds and tests the same targets:

- **Core.** `build-clients` compiles the coding-tool add-ons, `pack` checks the bundled registry
  and its archives, and `core-archive` builds the panel and packs core for Linux (amd64 and arm64)
  and Windows (amd64), and macOS (amd64 and arm64) while [macOS CI](ci.md#macos-ci) is on.
- **Installer.** `install-check` installs, starts, updates and removes core in a temporary home, and
  checks that the installer refuses altered or unsigned downloads, another signing key and a wrong
  version.
- **Desktop app.** `app-linux` builds the AppImage, `.deb` and `.rpm` for amd64 and arm64 and runs
  the [release checks](../../desktop/README.md#packages) on them.
- **Container.** `image-check` builds and runs the amd64 image and checks health, the panel, the
  bundled packages, the version and a first start on a fresh volume, then builds the arm64 image.

Only a tag push publishes. Once all four checks pass, `release` writes `SHA256SUMS` for the
downloads, signs it, creates the GitHub release if there is none, and uploads the downloads, the
package archives, `registry.json` and `install.sh`. Releases are never marked **Latest**, and a tag
with a suffix makes a prerelease. After the upload, `image` pushes the container to
`ghcr.io/stdotwork/pluxy` with the version as its tag, and also as `latest` for a tag without a
suffix.

To check the packages without tagging, run **Release** from the Actions tab on your branch. Manual
runs and pull requests use a temporary key for the installer test and publish nothing.

## The release key

`release` signs `SHA256SUMS` with the key in the repository secret `PLUXY_RELEASE_SIGNING_KEY`. A
tag push fails at the first job, `readiness`, when the secret is not set, and `release` stops before
uploading anything when the secret is not the key whose public half `install.sh` holds. Two places
check a release with the public key, and they must hold the same value:

- `release_public_key` in [install.sh](../../install.sh), for new installs;
- `ReleaseKey` in [the updater](../../internal/selfupdate/release.go), for `pluxy update`.

While they are empty, a tag push publishes nothing and `pluxy update` refuses every update.

To make a key:

1. Run `go run ./cmd/pluxy-pack -keygen <path>` from the repository root, with a path outside the
   checkout.
2. Put both lines of `<path>.key` in the repository secret.
3. Copy **only the second line of `<path>.pub`** into both places above.
4. Check that the two match:

   ```bash
   go test -count=1 -run '^TestReleaseKeyIsTheInstallers$' ./internal/selfupdate
   ```

   The test also passes when both are empty.

## Test the installer locally

On Linux or macOS, with Go, Bun, Rust, Bash, Python 3, `jq`, `curl`, `tar`, `script`, `shasum` and
either minisign or OpenSSL 3, from the repository root:

```bash
out=$(mktemp -d)
go generate ./internal/panel
go run ./cmd/pluxy-pack -out "$out" -core -core-archive "$(jq -r .version desktop/core-release.json)"
./.github/scripts/install-check.sh "$out"
```

The script serves the archive on loopback, signs it with a disposable key and tries the commands in
the [install guide](../user/install.md) against a local stand-in for GitHub. The refusal messages it
prints are expected. A successful run ends by confirming that `pluxy uninstall` removed everything
it installed. The build stays in `$out` for inspection.
