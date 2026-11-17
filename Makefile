.PHONY: build run-control run-runner test migrate migrate-up migrate-down migrate-status clean docker-build docker-up docker-down docker-logs

# Build binaries
build:
	go build -o bin/control-plane cmd/control-plane/main.go
	go build -o bin/runner cmd/runner/main.go

# Run control plane locally
run-control:
	go run cmd/control-plane/main.go

# Run runner locally
run-runner:
	go run cmd/runner/main.go

# Run tests
test:
	go test -v ./...

# Database migrations with goose
migrate-up:
	goose -dir internal/database/migrations postgres "$(DATABASE_URL)" up

migrate-down:
	goose -dir internal/database/migrations postgres "$(DATABASE_URL)" down

migrate-status:
	goose -dir internal/database/migrations postgres "$(DATABASE_URL)" status

migrate: migrate-up

# Generate sqlc code
sqlc-generate:
	sqlc generate

# Generate OpenAPI spec
openapi-generate:
	go run cmd/control-plane/main.go openapi-export openapi.yaml

# Generate all (sqlc + openapi)
generate-all: sqlc-generate openapi-generate

# Clean build artifacts
clean:
	rm -rf bin/
	docker compose down -v

# Docker commands
docker-build:
	docker compose build

docker-up:
	docker compose up -d

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f

# Development helpers
dev-postgres:
	docker compose up -d postgres

install:
	go mod download
	go install github.com/pressly/goose/v3/cmd/goose@latest
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@latest

fmt:
	go fmt ./...

lint:
	golangci-lint run

# Web development
web-install:
	cd web && npm install

web-dev:
	cd web && npm run dev

web-build:
	cd web && npm run build
