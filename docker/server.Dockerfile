# Go server build
FROM golang:1.22-alpine AS builder

WORKDIR /src

# Cache dependencies
COPY go.mod go.sum ./
RUN go mod download

# Build
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /vsearch ./cmd/vsearch

# Runtime
FROM alpine:3.19

RUN apk add --no-cache ca-certificates

COPY --from=builder /vsearch /usr/local/bin/vsearch
COPY config/vsearch.toml /etc/vsearch/vsearch.toml

EXPOSE 8080

ENTRYPOINT ["/usr/local/bin/vsearch"]
CMD ["-config", "/etc/vsearch/vsearch.toml"]
