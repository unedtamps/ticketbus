FROM golang:1.26-alpine AS builder

WORKDIR /app

RUN apk add --no-cache git

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -o /app/fake-s3 ./cmd/fake-s3

FROM alpine:latest

WORKDIR /app

LABEL org.opencontainers.image.source="https://github.com/unedtamps/ticketbus"

RUN apk add --no-cache ca-certificates

COPY --from=builder /app/fake-s3 /app/fake-s3

EXPOSE 8091

CMD ["/app/fake-s3"]
