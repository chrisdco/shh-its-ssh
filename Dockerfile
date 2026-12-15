FROM golang:1.24-alpine AS builder
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
# Every Go source plus the embedded portrait (go:embed fails without it).
COPY *.go ./
COPY assets ./assets
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o portfolio .

# Pinned so a base-image release can't change production underneath us;
# Dependabot proposes bumps.
FROM alpine:3.24
# Run as a non-root user. wish generates the SSH host key at startup (or reads
# it from $SSH_HOST_KEY), so no openssh tooling is needed in the image. Timezone
# data is embedded in the binary (time/tzdata), and the GitHub fetch needs CA
# certificates.
RUN apk add --no-cache ca-certificates && adduser -D -h /app app
WORKDIR /app
COPY --from=builder /build/portfolio .
RUN mkdir -p .ssh && chown -R app:app /app
USER app
EXPOSE 23234
CMD ["./portfolio"]
