FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY bench/go.mod ./
COPY bench/runner ./runner
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bench-runner ./runner

FROM alpine:3.21
RUN adduser -D -H -u 10001 appuser
USER appuser
COPY --from=builder /out/bench-runner /usr/local/bin/bench-runner
ENTRYPOINT ["/usr/local/bin/bench-runner"]
