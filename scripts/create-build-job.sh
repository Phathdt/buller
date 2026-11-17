#!/bin/bash
set -e

API_URL="${API_URL:-http://localhost:8080}"
BASE_URL="$API_URL/api/jobs"

# Workflow to build a real project
workflow='name: build-vyrak-demo
jobs:
  main:
    steps:
      - name: setup
        run: |
          echo "=== Build Job: vyrak-demo-admin ==="
          echo "Starting at: $(date)"
          echo ""

      - name: clone
        run: |
          echo "Step 1: Cloning repository..."
          cd /tmp
          rm -rf vyrak-demo-admin
          git clone https://github.com/Phathdt/vyrak-demo-admin
          cd vyrak-demo-admin
          echo "✓ Repository cloned successfully"
          echo "Current directory: $(pwd)"
          echo ""

      - name: install
        run: |
          echo "Step 2: Installing dependencies..."
          cd /tmp/vyrak-demo-admin

          # Check if pnpm is available
          if ! command -v pnpm &> /dev/null; then
            echo "pnpm not found, installing..."
            npm install -g pnpm
          fi

          echo "Running pnpm install..."
          pnpm install --frozen-lockfile || pnpm install
          echo "✓ Dependencies installed successfully"
          echo ""

      - name: build
        run: |
          echo "Step 3: Building project..."
          cd /tmp/vyrak-demo-admin

          pnpm build
          echo "✓ Build completed successfully"
          echo ""

      - name: summary
        run: |
          echo "=== Build Summary ==="
          cd /tmp/vyrak-demo-admin

          if [ -d "dist" ]; then
            echo "✓ Build artifacts found in dist/"
            echo "Build size: $(du -sh dist | cut -f1)"
          elif [ -d ".next" ]; then
            echo "✓ Build artifacts found in .next/"
            echo "Build size: $(du -sh .next | cut -f1)"
          elif [ -d "build" ]; then
            echo "✓ Build artifacts found in build/"
            echo "Build size: $(du -sh build | cut -f1)"
          else
            echo "⚠ No standard build directory found"
          fi

          echo ""
          echo "Completed at: $(date)"
          echo "=== Build Successful ==="
'

echo "Creating build job for vyrak-demo-admin..."

response=$(jq -n \
    --arg name "build-vyrak-demo-admin" \
    --arg workflow "$workflow" \
    '{name: $name, workflow_yaml: $workflow, priority: 10, timeout_seconds: 600, max_attempts: 1}' | \
    curl -s -X POST "$BASE_URL" \
    -H "Content-Type: application/json" \
    -d @-)

job_id=$(echo "$response" | jq -r '.id')

if [ "$job_id" != "null" ] && [ -n "$job_id" ]; then
    echo "✓ Created job #$job_id: build-vyrak-demo-admin"
    echo ""
    echo "View job status:"
    echo "  Web UI: http://localhost:3000"
    echo "  API: curl http://localhost:8080/api/jobs/$job_id | jq"
    echo "  Logs: curl http://localhost:8080/api/jobs/$job_id/logs | jq"
else
    echo "✗ Failed to create job"
    echo "$response" | jq
    exit 1
fi
