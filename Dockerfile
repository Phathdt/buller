# Build stage
FROM golang:1.26-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -o /app/buller cmd/buller/main.go

# Runtime stage
# node:22-alpine satisfies both control plane and runner requirements
FROM node:22-alpine

RUN apk --no-cache add ca-certificates bash git curl

RUN corepack enable && corepack prepare pnpm@latest --activate

WORKDIR /root/

COPY --from=builder /app/buller .

EXPOSE 8080

ENTRYPOINT ["./buller"]
