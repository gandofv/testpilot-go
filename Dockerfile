FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY main.go ./
COPY internal ./internal
COPY web ./web
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /testpilot .

FROM alpine:3.21
RUN apk --no-cache add ca-certificates && addgroup -S testpilot && adduser -S -G testpilot testpilot
WORKDIR /app
COPY --from=build /testpilot /usr/local/bin/testpilot
RUN mkdir -p /app/data/reports && chown -R testpilot:testpilot /app/data
USER testpilot
ENV APP_ADDR=0.0.0.0:8080 STATE_FILE=/app/data/state.json REPORT_DIR=/app/data/reports TEST_TARGET_ALLOWLIST=http://localhost:8080
EXPOSE 8080
VOLUME ["/app/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/testpilot"]
