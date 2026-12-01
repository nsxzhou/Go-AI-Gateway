FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY bench/go.mod ./
COPY bench/mock-upstream ./mock-upstream
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mock-upstream ./mock-upstream

FROM alpine:3.21
RUN adduser -D -H -u 10001 appuser
USER appuser
COPY --from=builder /out/mock-upstream /usr/local/bin/mock-upstream
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/mock-upstream"]
