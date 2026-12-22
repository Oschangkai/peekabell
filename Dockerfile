FROM --platform=$BUILDPLATFORM golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66 AS tools

FROM tools AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY internal/ internal/
COPY *.go schema.sql config.example.yaml ./
COPY spec/data/ spec/data/
RUN --mount=type=cache,target=/root/.cache/go-build go generate .
ARG TARGETOS TARGETARCH TARGETVARIANT
RUN --mount=type=cache,target=/root/.cache/go-build \
    if [ "$TARGETARCH" = arm ]; then export GOARM="${TARGETVARIANT#v}"; fi && \
    CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w" -o /peekabell .

FROM scratch AS runtime
COPY --from=tools /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
WORKDIR /data
USER 65532:65532
ENTRYPOINT ["/peekabell"]

# Release context contains only the three verified Linux executables.
FROM runtime AS release
ARG TARGETARCH
COPY --chmod=755 ${TARGETARCH}/peekabell /peekabell

FROM runtime AS local
COPY --from=build /peekabell /peekabell
