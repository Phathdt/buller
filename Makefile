.PHONY: build run-control run-runner run-edge test migrate migrate-up migrate-down migrate-status clean docker-build docker-up docker-down docker-logs setup-s3 setup-env lefthook-install lefthook-uninstall

# Load .env if it exists
ifneq (,$(wildcard .env))
  include .env
  export
endif

# Build binary
build:
	go build -o bin/buller .

# Run control plane locally
run-control:
	go run . control

# Run runner locally
run-runner:
	go run . runner

# Run edge gateway locally
run-edge:
	go run . edge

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
	go run . openapi-export -o openapi.yaml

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
	@if command -v lefthook >/dev/null 2>&1; then \
		echo "📦 Installing lefthook hooks..."; \
		lefthook install; \
		echo "✅ Lefthook hooks installed"; \
	else \
		echo "⚠️  Lefthook not found. Install it with:"; \
		echo "   - brew install lefthook (macOS)"; \
		echo "   - go install github.com/evilmartians/lefthook@latest (Go)"; \
		echo "   - npm install -g lefthook (npm)"; \
	fi

fmt:
	go fmt ./...

lint:
	golangci-lint run

# Git hooks with lefthook
lefthook-install:
	@if command -v lefthook >/dev/null 2>&1; then \
		lefthook install; \
		echo "✅ Lefthook hooks installed"; \
	else \
		echo "❌ Lefthook not found. Install it first:"; \
		echo "   - brew install lefthook (macOS)"; \
		echo "   - go install github.com/evilmartians/lefthook@latest (Go)"; \
		echo "   - npm install -g lefthook (npm)"; \
		exit 1; \
	fi

lefthook-uninstall:
	lefthook uninstall

# Web development
web-install:
	cd web && pnpm install

web-dev:
	cd web && pnpm run dev

web-build:
	cd web && pnpm run build

# S3 / Artifact Storage Setup
setup-env:
	@if [ ! -f .env ]; then \
		echo "📝 Creating .env from .env.example..."; \
		cp .env.example .env; \
		echo "✅ .env created. Please update with your credentials."; \
	else \
		echo "ℹ️  .env already exists"; \
	fi

setup-s3:
	@echo "🚀 Setting up S3 artifact storage..."
	@chmod +x scripts/setup-floci-s3.sh
	@./scripts/setup-floci-s3.sh

update-env-example:
	@echo "📝 Updating .env.example..."
	@chmod +x scripts/update-env-example.sh
	@./scripts/update-env-example.sh

# Combined setup for new developers
setup: install setup-env
	@echo ""
	@echo "✅ Initial setup complete!"
	@echo ""
	@echo "Next steps:"
	@echo "  1. Update .env with your database and S3 credentials"
	@echo "  2. Run 'make dev-postgres' to start PostgreSQL"
	@echo "  3. Run 'make migrate' to apply database migrations"
	@echo "  4. Run 'make setup-s3' to configure S3 storage"
	@echo "  5. Run 'make run-control' to start the control plane"
	@echo ""
	@echo "Git hooks are installed via lefthook - they will run automatically on commit."
	@echo ""
