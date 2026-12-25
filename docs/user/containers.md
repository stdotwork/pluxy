# Run pluxy in a container

The repository's `Dockerfile` builds an image that runs core as user and group 65532 and keeps
everything (config, credentials, packages, usage and logs) in `/config`.

## Start it with Docker Compose

In the repository root, copy [compose.example.yaml](../../compose.example.yaml) to `compose.yaml`.
Until an image is published, replace the `image:` line in your copy with `build: .` at the same
indentation. Then start core and wait for its health check:

```bash
docker compose up -d --wait
docker compose exec core pluxy status
```

Make a management key to sign in to the panel, and save it when it appears. Running this again
replaces the key.

```bash
docker compose exec core pluxy key rotate-management --yes --show-key
```

Open `http://127.0.0.1:8400/panel/` and sign in with that key. Run other commands with
`docker compose exec core pluxy <command>`.

## How the image is set up

- It starts `pluxy -config /config/config.json` and sets `PLUXY_HOME=/config`, so `pluxy` commands
  inside the container find the same config from any folder.
- On a first start with an empty `/config`, core writes a config that listens on `0.0.0.0:8400` with
  `management_allow_remote` on, because requests from the host arrive through Docker's network. It
  serves extension pages on `0.0.0.0:8401`. The image sets this with `PLUXY_INIT_LISTEN` and
  `PLUXY_INIT_PAGES_LISTEN`; once `/config/config.json` exists, the saved config wins.
- Extension sockets and scratch files go to `/tmp`.
- The health check fetches `http://127.0.0.1:8400/healthz` every 30 seconds. Override it if you
  change the port or turn on `tls.enable`.
- pluxy does not update itself in a container: pull or build a newer image.

## Ports

The example publishes ports 8400 (the API and panel) and 8401 (extension pages) on this computer
only. A panel opened at `127.0.0.1` or `localhost` loads extension pages from port 8401 of the same
host, so publish 8401 on the same port. To open the panel by another name, or publish the pages on
another port, set [`extension_pages.url`](../reference/config.md#extension_pages). To serve other
computers, drop `127.0.0.1:` from the port lines, and put TLS in front of core or turn on
[`tls.enable`](../reference/config.md#tls) first.

## Volumes

The example keeps `/config` in the named volume `pluxy-config`; reuse it when you recreate the
container. With rootless Docker, a new named volume takes its ownership from the image.

For a bind mount, make the host folder writable by UID and GID 65532, or by the host IDs rootless
Docker maps them to, and keep `credentials/` and `state/` private to that user.

## Version build arguments

An image built without the `VERSION` build argument reports the core version the desktop app packs
(`desktop/core-release.json`) and the build time. The `VERSION`, `COMMIT` and `DATE` arguments set
what `pluxy --version` reports, and `MODULE_VERSION` (with its leading `v`) sets the Go module
version `pluxy ext new` uses.
