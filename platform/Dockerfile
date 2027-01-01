# syntax=docker/dockerfile:1
# Builds an image that holds nothing but IBRAMENU: no shell, no package
# manager, and no root user.

FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# The same version of Go as go.mod names, so that the agents come out exactly
# as they do on the computer where a release is signed.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH
ARG VERSION=3.0.0-dev
# "yes" for an image that is published: the build then stops unless the
# agents carry the signatures of the project's release key.
ARG RELEASE=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY catalogue catalogue
COPY release release
COPY web/web.go web/
COPY --from=web /src/web/dist web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$VERSION" -o /ibramenu ./cmd/ibramenu
# The agent that Linux servers download from IBRAMENU, for each kind of
# processor. The signatures are made beforehand, away from here, with a key
# that this build never sees (release/README.md). They are only put beside
# the agents when they fit the programs that were just built.
RUN release/build-agents.sh "$VERSION" /agents && \
    if [ -n "$RELEASE" ] || [ -d "release/signatures/$VERSION" ]; then \
        go run ./cmd/ibramenu-release attach release/public-key release/signatures "$VERSION" /agents; \
    fi
# A new volume takes over the owner of this folder.
RUN mkdir -m 700 /data
# The demo (ibramenu demo) keeps its throwaway files in /tmp. Open like any
# /tmp, because a tmpfs that is mounted over it takes over these permissions.
# It is copied as part of a folder, which keeps its permissions.
RUN mkdir -p /demo-root/tmp && chmod 1777 /demo-root/tmp

FROM scratch
ARG VERSION=3.0.0-dev
LABEL org.opencontainers.image.title="IBRAMENU" \
      org.opencontainers.image.description="One web interface for your homelab: Proxmox VE, Linux servers, Docker and apps." \
      org.opencontainers.image.source="https://github.com/ibracorp/ibramenu" \
      org.opencontainers.image.licenses="GPL-3.0-or-later" \
      org.opencontainers.image.version="$VERSION" \
      com.centurylinklabs.watchtower.enable="false"
# The last label tells Watchtower and tools like it to leave IBRAMENU alone,
# also for people whose compose.yaml is older than that label. An update
# changes the database, so people choose when it happens. The same label set
# to "true" in a compose.yaml wins over this one.
# Needed to check a Proxmox server that has a certificate from a public authority.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /ibramenu /ibramenu
COPY --from=build /agents /agents
COPY --from=build --chown=65532:65532 /data /data
COPY --from=build /demo-root/ /
USER 65532:65532
# Inside a container, other computers are kept out by how the port is
# published, so the program listens on every address.
ENV IBRAMENU_LISTEN=0.0.0.0:8090 \
    IBRAMENU_DATA_DIR=/data
VOLUME /data
# 8090 is the web interface. 8443 is where the agents of Linux servers call.
EXPOSE 8090 8443
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/ibramenu", "healthcheck"]
ENTRYPOINT ["/ibramenu"]
