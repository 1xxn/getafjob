# syntax=docker/dockerfile:1.29.0@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# One Dockerfile, four images and one for development:
#   app:    serve, worker, migrate, admin (distroless, non-root; with the embedding model for matching)
#   runner: browser runner on headless-shell (Chromium with sandbox, non-root)
#   egress: smokescreen egress proxy (blocks private networks and cloud metadata)
#   backup: the tools of Postgres and restic, driven by the program (role backup), and restores
#   partners: stand-ins for Stripe and Google in the development stack (deploy/compose.partners.yaml)

FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=""
ARG DATE=""
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /src
COPY go.mod go.sum ./
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
      -ldflags="-s -w -X github.com/1xxn/getafjob/internal/platform/buildinfo.Version=${VERSION} -X github.com/1xxn/getafjob/internal/platform/buildinfo.Commit=${COMMIT} -X github.com/1xxn/getafjob/internal/platform/buildinfo.Date=${DATE}" \
      -o /out/getafjob ./cmd/getafjob
# Empty blob directory, owned by the non-root user in the app image (named volumes copy its ownership).
RUN mkdir -p /out/blobs

# Static embedding model for matching (ADR 0029): a pinned revision checked against its SHA-256, cut to 256
# columns as float16 (about 54 MB). Nothing is downloaded at run time.
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS embed
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
ARG EMBED_MODEL=https://huggingface.co/sentence-transformers/static-similarity-mrl-multilingual-v1/resolve/b68f4122911bcffcd6e1f695f2d99cd6788972d8/0_StaticEmbedding
ADD --checksum=sha256:8245ab78ee71dded845a82d2270fcb9e785b29dad0e1619f69d5390c47d9ba00 ${EMBED_MODEL}/model.safetensors /upstream/model.safetensors
ADD --checksum=sha256:11aaf894a4ccf3d95e8830e27c0f8152791fbbff2b988e29a265580b86edd216 ${EMBED_MODEL}/tokenizer.json /upstream/tokenizer.json
WORKDIR /src
COPY go.mod go.sum ./
COPY internal/matching/embed internal/matching/embed
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go run ./internal/matching/embed/pack -from /upstream -to /out/embed -dims 256
COPY deploy/embed/LICENSE deploy/embed/NOTICE /out/embed/

# smokescreen comes from the build module in deploy/egress: a pinned release with dependencies raised to
# versions without known vulnerabilities (go.sum verified, Renovate-managed).
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS smokescreen
ARG TARGETOS
ARG TARGETARCH
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /egress
COPY deploy/egress/go.mod deploy/egress/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/smokescreen github.com/stripe/smokescreen

# restic comes from the build module in deploy/restic for the same reason.
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS restic
ARG TARGETOS
ARG TARGETARCH
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-trimpath
WORKDIR /restic
COPY deploy/restic/go.mod deploy/restic/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/restic github.com/restic/restic/cmd/restic

# The same image as the database (deploy/compose.yaml): copies of a cluster only fit its own major. It runs as the user
# of the app, who owns the files; restoring the cluster runs as postgres (70).
FROM postgres:19.0-alpine@sha256:6b82e2d3451fb17269ec8993e3aaad8e02f8d729c8c207a0a3cb83a3e938b6b8 AS backup
RUN apk upgrade --no-cache && apk add --no-cache openssh-client-default && rm -f /usr/local/bin/gosu && \
    echo 'getafjob:x:65532:65532::/tmp:/sbin/nologin' >> /etc/passwd && echo 'getafjob:x:65532:' >> /etc/group && \
    install -d -o 65532 -g 65532 -m 0700 /var/lib/getafjob /var/lib/getafjob/backup /var/lib/getafjob/blobs /backups && \
    chmod 0755 /var/lib/getafjob
COPY --from=restic /out/restic /usr/local/bin/restic
COPY --from=build /out/getafjob /usr/local/bin/getafjob
ENV GETAFJOB_HEALTH_ADDR=:8081
USER 65532:65532
EXPOSE 8081
ENTRYPOINT ["/usr/local/bin/getafjob"]
CMD ["backup"]

FROM gcr.io/distroless/static-debian13:nonroot@sha256:25ac8f0c3b2334a9eb05452266bd4697864a8c8ef0ef71e5e6480d7f92868329 AS app
COPY --from=build /out/getafjob /usr/local/bin/getafjob
COPY --from=build --chown=65532:65532 /out/blobs /var/lib/getafjob/blobs
COPY --from=embed /out/embed /usr/share/getafjob/embed
USER 65532:65532
EXPOSE 8080 8081
ENTRYPOINT ["/usr/local/bin/getafjob"]
CMD ["serve"]

FROM build AS buildpartners
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -ldflags="-s -w" -o /out/devpartners ./internal/devpartners

FROM gcr.io/distroless/static-debian13:nonroot@sha256:25ac8f0c3b2334a9eb05452266bd4697864a8c8ef0ef71e5e6480d7f92868329 AS partners
COPY --from=buildpartners /out/devpartners /usr/local/bin/devpartners
USER 65532:65532
EXPOSE 8070 8071
ENTRYPOINT ["/usr/local/bin/devpartners"]

FROM gcr.io/distroless/static-debian13:nonroot@sha256:25ac8f0c3b2334a9eb05452266bd4697864a8c8ef0ef71e5e6480d7f92868329 AS egress
COPY --from=smokescreen /out/smokescreen /usr/local/bin/smokescreen
# getafjob only serves as the health check client (no shell, no curl in distroless).
COPY --from=build /out/getafjob /usr/local/bin/getafjob
USER 65532:65532
EXPOSE 4750
ENTRYPOINT ["/usr/local/bin/smokescreen"]
# Private, loopback, link-local (incl. 169.254.169.254) and other special ranges are denied by default;
# the extra ranges below close the rest (CGNAT, benchmarking, multicast, reserved).
CMD ["--listen-ip=0.0.0.0", "--listen-port=4750", "--timeout=15s", \
     "--deny-range=0.0.0.0/8", "--deny-range=100.64.0.0/10", "--deny-range=192.0.0.0/24", \
     "--deny-range=198.18.0.0/15", "--deny-range=224.0.0.0/4", "--deny-range=240.0.0.0/4", \
     "--deny-range=fc00::/7", "--deny-range=fe80::/10", "--deny-range=ff00::/8", \
     "--additional-error-message-on-deny=blocked by the getafjob egress policy"]

# Chrome stable (159.0.8154.59 on 2026-12-04): dev and beta builds get no security backports. Renovate takes new
# digests at once, without the cooldown (#735).
FROM chromedp/headless-shell:stable@sha256:4e0b5aa7371da0f37d5aec4287254ee074753ad220a25206332a11459ae2e0b0 AS runner
USER root
# CI sets this to the day, so a cached build still takes the latest Debian security updates (#734).
ARG OS_UPDATES=
# The upstream image ships locales readable by root only; the runner user needs them. Upgrade any packages with
# Debian security updates before removing apt, so the runner needs no package manager at run time and has no
# unpatched OS libraries or apt advisories in the image scan.
RUN chmod -R a+rX /headless-shell && \
    apt-get update && DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confold upgrade && \
    rm -rf /var/lib/apt/lists/* && \
    dpkg --purge --force-depends apt libapt-pkg7.0 && \
    groupadd --gid 10001 runner && \
    useradd --uid 10001 --gid 10001 --no-create-home --home-dir /tmp --shell /usr/sbin/nologin runner
COPY --from=build /out/getafjob /usr/local/bin/getafjob
ENV GETAFJOB_BROWSER_BIN=/headless-shell/headless-shell HOME=/tmp GETAFJOB_HEALTH_ADDR=:8081
USER 10001:10001
EXPOSE 8081
ENTRYPOINT ["/usr/local/bin/getafjob"]
CMD ["runner"]
