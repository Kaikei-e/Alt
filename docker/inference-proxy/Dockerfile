FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS builder
WORKDIR /app
COPY go.mod .
COPY main.go .
COPY internal/ ./internal/
RUN CGO_ENABLED=0 GOOS=linux go build -o inference-proxy .

FROM gcr.io/distroless/static-debian12:nonroot
USER nonroot:nonroot
COPY --from=builder /app/inference-proxy /inference-proxy
ENTRYPOINT ["/inference-proxy"]
