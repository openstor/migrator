# syntax=docker/dockerfile:1
ARG GO_VERSION=1.27.5-alpine3.24
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS builder

# Compile the supplied build context, including local edits, never remote main.
WORKDIR /src
ENV CGO_ENABLED=0 GO111MODULE=on GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=devel
RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build \
      -trimpath -buildvcs=false \
      -ldflags "-s -w -X github.com/openstor/migrator/cmd.Version=${VERSION}" \
      -o /out/migrator .

FROM registry.access.redhat.com/ubi8/ubi-minimal:8.10
ARG VCS_REF=unknown
ARG VERSION=devel
LABEL org.opencontainers.image.source="https://github.com/openstor/migrator" \
      org.opencontainers.image.title="OpenStor Migrator" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="AGPL-3.0-only"

COPY --from=builder /out/migrator /usr/bin/migrator
COPY LICENSE /licenses/LICENSE
COPY NOTICE /licenses/NOTICE

RUN microdnf update --nodocs && \
    microdnf install ca-certificates --nodocs && \
    microdnf clean all && \
    chmod +x /usr/bin/migrator

ENTRYPOINT ["/usr/bin/migrator"]
