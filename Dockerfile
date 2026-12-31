# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# Base images are Docker Hardened Images from dhi.io, pinned by digest. Pulling
# them requires `docker login dhi.io` with a Docker Hub account and personal
# access token, including on the free Community tier.
#
# Each carries its tag beside the digest. The digest is what resolves — the tag
# changes nothing about which image this builds on — but it names the stream the
# digest was taken from, which is what lets the updater offer the next digest of
# that stream rather than of `latest`.
#
# The tag names the exact patch, not the major or major.minor line it belongs
# to, so that it states the same version `.mise.toml` pins rather than the
# nearest floating alias of it. A digest refresh then only ever brings a rebuild
# of that patch, and reaching the next one is a tag change — which is what puts
# it in the toolchain group with the pins it has to match.

# The -dev variant carries corepack and a shell. Corepack installs the pnpm
# version pinned by `packageManager` in package.json, so the build resolves the
# same pnpm the repository does without pinning it a second time here.
FROM --platform=$BUILDPLATFORM dhi.io/node:26.15.1-dev@sha256:556eb9e431a38e749fe1a7110883bcd1eede3346f9b707e6d8aa11e2b97df6f6 AS webui

USER root
WORKDIR /app

RUN corepack enable pnpm

# The lockfile is copied first so a source-only change reuses the install layer.
COPY internal/webui/app/package.json internal/webui/app/pnpm-lock.yaml internal/webui/app/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile

COPY internal/webui/app/ ./
RUN pnpm run build

# The -dev variant carries the toolchain and coreutils.
FROM --platform=$BUILDPLATFORM dhi.io/golang:1.27.5-dev@sha256:0086fc9b82bbd5bc909684fbda23dbdbd7240afbd31ad81a64f6ed8d325968ed AS build

ARG TARGETARCH
ARG TARGETOS

# The commit the image is built from, passed in by CI. It cannot be derived
# here: .dockerignore excludes .git, and a build context is not a checkout. Left
# unset — as it is for any local `docker build` — the service reports no
# revision rather than one it guessed.
ARG SOURCE_REVISION=

USER root
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# The browser UI is compiled into the binary, so it must be in place before the
# Go build resolves its embed directive. The build context never carries dist:
# .dockerignore excludes it so a stale local bundle cannot leak into the image.
COPY --from=webui /app/dist ./internal/webui/app/dist

RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=true \
      -ldflags="-s -w ${SOURCE_REVISION:+-X=github.com/nobbs/domestique/internal/build.revision=${SOURCE_REVISION}}" \
      -o /out/domestique ./cmd/domestique \
    && install -d -m 0755 /out/etc/domestique /out/var/lib/domestique \
    && touch /out/etc/domestique/.keep /out/var/lib/domestique/.keep \
    && chown -R 65532:65532 /out/etc /out/var

# The native claude build the ride analysis runs, at a pinned version, checked
# against the checksum that version's manifest publishes. It links against musl
# and the C++ runtime, which the static image lacks, so those are taken too.
FROM dhi.io/alpine-base:3.24-dev@sha256:7ca419b2638d89cc4951e344911059fd667adf185f34bb2a88b9ec4f54e63268 AS claude

# renovate: datasource=npm depName=@anthropic-ai/claude-code
ARG CLAUDE_VERSION=2.1.358

USER root
ADD https://downloads.claude.ai/claude-code-releases/${CLAUDE_VERSION}/manifest.json /tmp/manifest.json
ADD https://downloads.claude.ai/claude-code-releases/${CLAUDE_VERSION}/linux-x64-musl/claude /out/usr/local/bin/claude

RUN apk add --no-cache libgcc libstdc++ \
    && expected="$(tr -d ' \n' < /tmp/manifest.json \
      | sed -nE 's/.*"linux-x64-musl":\{[^{}]*"checksum":"([a-f0-9]{64})".*/\1/p')" \
    && test -n "$expected" \
    && echo "$expected  /out/usr/local/bin/claude" | sha256sum -c - \
    && chmod 0755 /out/usr/local/bin/claude \
    && install -d /out/lib /out/usr/lib \
    && cp -L /lib/ld-musl-x86_64.so.1 /out/lib/ \
    && cp -L /usr/lib/libstdc++.so.6 /usr/lib/libgcc_s.so.1 /out/usr/lib/

# Minimal runtime for a static binary. Its nonroot user is UID 65532,
# matching the ownership set above.
FROM dhi.io/static:20261020-alpine@sha256:b239334b4c832c40d9eb0bd2510584fdebcf1a2aa62671953d803213a6fffe2b

LABEL org.opencontainers.image.source="https://github.com/nobbs/domestique"

COPY --from=build --chown=65532:65532 /out/domestique /usr/local/bin/domestique
COPY --from=claude /out/ /
COPY --from=build --chown=65532:65532 /out/etc/domestique /etc/domestique
COPY --from=build --chown=65532:65532 /out/var/lib/domestique /var/lib/domestique

USER 65532:65532
WORKDIR /var/lib/domestique
VOLUME ["/var/lib/domestique"]
# The served port, and the readiness probe's own port. The host publishes both
# to its loopback address only; the readiness one is deliberately never fronted
# by Tailscale Serve, which is what keeps the probe off the authenticated public
# surface.
EXPOSE 8080 8081

ENTRYPOINT ["/usr/local/bin/domestique"]
