# syntax=docker/dockerfile:1
# Builds an image that holds nothing but IBRAMENU: no shell, no package
# manager, and no root user.

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=3.0.0-dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY web/web.go web/
COPY --from=web /src/web/dist web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /ibramenu ./cmd/ibramenu
# A new volume takes over the owner of this folder.
RUN mkdir -m 700 /data

FROM scratch
# Needed to check a Proxmox server that has a certificate from a public authority.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /ibramenu /ibramenu
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
# Inside a container, other computers are kept out by how the port is
# published, so the program listens on every address.
ENV IBRAMENU_LISTEN=0.0.0.0:8090 \
    IBRAMENU_DATA_DIR=/data
VOLUME /data
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/ibramenu", "healthcheck"]
ENTRYPOINT ["/ibramenu"]
