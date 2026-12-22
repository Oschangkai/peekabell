FROM golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go schema.sql config.example.yaml ./
COPY spec/data/ spec/data/
RUN --mount=type=cache,target=/root/.cache/go-build go generate . && CGO_ENABLED=0 go build -trimpath -o /peekabell .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /peekabell /peekabell
WORKDIR /data
USER 65532:65532
ENTRYPOINT ["/peekabell"]
