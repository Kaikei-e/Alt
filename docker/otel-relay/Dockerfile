FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS builder
WORKDIR /app
COPY go.mod .
COPY main.go .
COPY internal/ ./internal/
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-w -s" -o otel-relay .

FROM scratch
USER 65532:65532
COPY --from=builder /app/otel-relay /otel-relay
ENTRYPOINT ["/otel-relay"]
HEALTHCHECK --interval=15s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/otel-relay", "healthcheck"]
