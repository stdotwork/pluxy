# syntax=docker/dockerfile:1

# The pluxy core image. Build it with this folder (next/) as the context:
#
#   docker build -t pluxy .
#
# It holds a static pluxy with the web panel built in, and every extension packed by
# pluxy-pack as the bundled packages, which core installs only when asked.

ARG BUN_VERSION=1.4.3
ARG GO_VERSION=1.26.12
ARG RUST_VERSION=1.97.0
ARG ALPINE_VERSION=3.23

# The web panel core embeds. It does not depend on the platform, so it is built once, on the
# platform that runs the build.
FROM --platform=$BUILDPLATFORM oven/bun:${BUN_VERSION}-alpine AS panel
WORKDIR /src/ui
COPY ui/package.json ui/bun.lock ./
RUN bun install --frozen-lockfile
COPY ui ./
# build.ts writes to ../internal/panel/dist.
RUN bun run build

FROM --platform=$BUILDPLATFORM rust:${RUST_VERSION}-alpine AS clients
ARG TARGETARCH
RUN apk add --no-cache jq
WORKDIR /src/app-tools
COPY app-tools ./
COPY extensions/codex/client_models.json /src/extensions/codex/client_models.json
RUN case "$TARGETARCH" in \
      amd64) target=x86_64-unknown-linux-musl ;; \
      arm64) target=aarch64-unknown-linux-musl ;; \
      *) echo "unsupported TARGETARCH: $TARGETARCH" >&2; exit 1 ;; \
    esac && \
    rustup target add "$target" && \
    bins="$(jq -r --arg p "linux/$TARGETARCH" 'select(.kind == "client") | .app.programs[$p] // empty | split("/") | last' ./*/pluxy-extension.json)" && \
    test -n "$bins" && \
    args="" && \
    for b in $bins; do args="$args --bin $b"; done && \
    host="$(rustc -vV | sed -n 's/^host: //p')" && \
    if [ "$target" != "$host" ]; then \
      export "CARGO_TARGET_$(echo "$target" | tr 'a-z-' 'A-Z_')_LINKER=rust-lld"; \
    fi && \
    RUSTFLAGS="-C target-feature=+crt-static" \
    cargo build --release --locked --target "$target" $args && \
    mkdir -p "/out/linux-$TARGETARCH" && \
    for b in $bins; do cp "target/$target/release/$b" "/out/linux-$TARGETARCH/$b"; done

# pluxy and the packed extensions, cross-compiled for the image's platform.
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG TARGETARCH
ARG VERSION=
ARG COMMIT=
ARG DATE=
# Never fetch another Go toolchain than go.mod asks for: the image has it or the build fails.
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=panel /src/internal/panel/dist internal/panel/dist
COPY --from=clients /out /client-programs
RUN version="${VERSION:-$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' app/core-release.json)}" && \
    date="${DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}" && \
    test -n "$version" && \
    go run ./cmd/pluxy-pack -out /out -platforms "linux/${TARGETARCH}" -clients /client-programs -core \
    -core-ldflags "-X github.com/stdotwork/pluxy/next/internal/buildinfo.Version=${version} -X github.com/stdotwork/pluxy/next/internal/buildinfo.Commit=${COMMIT} -X github.com/stdotwork/pluxy/next/internal/buildinfo.Date=${date}"
RUN mkdir /out/config

FROM alpine:${ALPINE_VERSION}
LABEL org.opencontainers.image.title="pluxy" \
      org.opencontainers.image.description="pluxy core: a proxy that serves OpenAI-, Gemini-, Claude- and Codex-compatible APIs through provider extensions" \
      org.opencontainers.image.source="https://github.com/stdotwork/pluxy"
# pluxy finds bundled/index.json beside itself. Nothing here is written to while it runs.
COPY --from=build /out/pluxy /opt/pluxy/pluxy
COPY --from=build /out/bundled /opt/pluxy/bundled
# The config folder is the one place pluxy writes to: config.json, and beside it the
# credentials, packages and logs folders. It is owned by the user the image runs as, so a new
# named volume starts out writable.
COPY --from=build --chown=65532:65532 /out/config /config
VOLUME /config
WORKDIR /config
USER 65532:65532
ENV PLUXY_HOME=/config \
    PLUXY_INIT_LISTEN=0.0.0.0:8400 \
    PLUXY_INIT_PAGES_LISTEN=0.0.0.0:8401 \
    container=oci \
    PATH=/opt/pluxy:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
EXPOSE 8400 8401
HEALTHCHECK --interval=30s --timeout=3s --start-period=30s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8400/healthz || exit 1
ENTRYPOINT ["/opt/pluxy/pluxy"]
CMD ["-config", "/config/config.json"]
