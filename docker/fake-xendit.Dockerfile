FROM golang:1.26-alpine AS builder

WORKDIR /app

RUN apk add --no-cache git

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -o /app/fake-xendit ./cmd/fake-xendit

FROM alpine:latest

WORKDIR /app

LABEL org.opencontainers.image.source="https://github.com/unedtamps/ticketbus"

RUN apk add --no-cache ca-certificates

COPY --from=builder /app/fake-xendit /app/fake-xendit

EXPOSE 8090

CMD ["/app/fake-xendit"]
