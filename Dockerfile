# syntax=docker/dockerfile:1
# mdart is pure Go (modernc.org/sqlite, no cgo): the binary is static and
# ships in a distroless image — no shell, no package manager, no runtime.
# Base images are digest-pinned; Renovate keeps them current (pinDigests).
FROM golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN mkdir -p /data && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/mdart ./cmd/mdart

FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL maintainer="Seth For Privacy <seth@sethforprivacy.com>"
COPY --from=build /out/mdart /mdart
COPY --from=build --chown=65532:65532 /data /data
ENV MDART_DB=/data/mdart.db
VOLUME ["/data"]
EXPOSE 8080
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/mdart", "health", "-ready"]
ENTRYPOINT ["/mdart"]
CMD ["serve"]
