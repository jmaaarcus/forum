FROM golang:1.26-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates git
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY pkg ./pkg
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/forum-api ./cmd/app

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata \
  && addgroup -S app \
  && adduser -S -D -H -G app app
WORKDIR /app
COPY --from=build --chown=app:app /out/forum-api /app/forum-api
USER app
EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8000/health >/dev/null || exit 1
ENTRYPOINT ["/app/forum-api"]
