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

If you want to use the panel, make a management key and save it when it appears. Running this again
replaces the key.

```bash
docker compose exec core pluxy key rotate-management --yes --show-key
```

Open `http://127.0.0.1:8400/panel/` and sign in with that key. Run other commands with
`docker compose exec core pluxy <command>`.

## Get an answer on a server without a screen

Run the commands below on the server, in the folder with `compose.yaml`. For a service that accepts
OpenAI requests, replace the example address with the one your service gave you. Inside the
container, `localhost` means the container itself. For another Compose service on the same network,
use its service name and the port it listens on inside its container.

```bash
docker compose exec core pluxy ext install pluxy/openai-compatible
docker compose exec core pluxy account add pluxy/openai-compatible --id first --input base_url=https://api.example.com/v1
docker compose exec core pluxy model list
```

Enter the service's API key when asked. Leave it blank if your server needs none. The commands
above name the account `first`. Test it with one short message. Your service may charge for it.

```bash
docker compose exec core pluxy account test first
```

The test prints the reply and how long it took. To send a message as a client, follow
[Send a first request](first-request.md#choose-a-model). Run the pluxy commands with
`docker compose exec -T core` in front of them and run curl on the server at `127.0.0.1:8400`.

To use the panel from your laptop, open a separate terminal there. Replace `user@server` with the
address you use to sign in to the server.

```bash
ssh -N -L 127.0.0.1:8400:127.0.0.1:8400 -L 127.0.0.1:8401:127.0.0.1:8401 user@server
```

Keep the terminal open and visit `http://127.0.0.1:8400/panel/` on the laptop. Use the management
key from the server. Close the connection with Ctrl-C. For a coding tool on the laptop, follow
[Set up a tool by hand](coding-tools.md#set-up-a-tool-by-hand) while the connection is open.

## Back up and update

Use the same Compose folder and project name so Docker reuses the same volume. Stop core while
copying it. The backup includes sign-ins and keys. Store it privately, outside the checkout.
Use a new filename for each backup.

```bash
docker compose stop core
(
  umask 077
  set -C
  docker compose run --rm --no-deps -T --entrypoint tar core -czf - -C /config . > "$HOME/pluxy-backup.tar.gz"
)
docker compose up -d --wait
tar -tzf "$HOME/pluxy-backup.tar.gz"
```

Check that the archive contains `config.json`, `credentials/` and `packages/` before updating.
For a source build, get the new source and run `docker compose build core`. For a published
image, run `docker compose pull core`. Recreate the container and check the version and accounts.

```bash
docker compose up -d --wait
docker compose exec core pluxy --version
docker compose exec core pluxy account list
```

Repeat the test request. Avoid `docker compose down -v` because it deletes the data volume.

## Restore on another server

Use a fresh Compose project with an empty volume, the same image version and the same processor
architecture. Copy the backup privately to the new server's home folder. Keep the old core stopped
so the two copies cannot renew the same sign-in. Build or pull the image first, then restore
before starting core.

```bash
docker compose run --rm --no-deps -T --entrypoint tar core -xzf - -C /config < "$HOME/pluxy-backup.tar.gz"
docker compose up -d --wait
docker compose exec core pluxy status
docker compose exec core pluxy account list
```

Check that your accounts are listed and repeat the test request. If it fails, stop the new core
before starting the old one again.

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
