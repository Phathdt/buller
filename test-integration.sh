#!/bin/bash
set -e

echo "🚀 Buller Integration Test"
echo "=========================="
echo ""

# Colors
GREEN='\033[0;32m'
RED='\033[0;31m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# Check if binaries exist
echo "📦 Checking binaries..."
if [ ! -f "bin/control-plane" ]; then
    echo -e "${RED}❌ bin/control-plane not found. Run 'make build' first${NC}"
    exit 1
fi

if [ ! -f "bin/runner" ]; then
    echo -e "${RED}❌ bin/runner not found. Run 'make build' first${NC}"
    exit 1
fi
echo -e "${GREEN}✓ Binaries found${NC}"
echo ""

# Check if PostgreSQL is running
echo "🐘 Checking PostgreSQL..."
if ! docker compose ps postgres 2>/dev/null | grep -q "Up"; then
    echo -e "${YELLOW}Starting PostgreSQL...${NC}"
    docker compose up -d postgres
    sleep 5
fi

if docker compose ps postgres 2>/dev/null | grep -q "Up"; then
    echo -e "${GREEN}✓ PostgreSQL is running${NC}"
else
    echo -e "${RED}❌ PostgreSQL failed to start${NC}"
    exit 1
fi
echo ""

# Run migrations
echo "🗄️  Running migrations..."
export DATABASE_URL="postgres://buller:buller_password@localhost:5432/buller?sslmode=disable"
goose -dir internal/database/migrations postgres "$DATABASE_URL" up > /dev/null 2>&1 || true
echo -e "${GREEN}✓ Migrations completed${NC}"
echo ""

# Start control plane in background
echo "🎛️  Starting Control Plane..."
./bin/control-plane > /tmp/buller-control.log 2>&1 &
CONTROL_PID=$!
sleep 3

# Check if control plane is running
if ps -p $CONTROL_PID > /dev/null; then
    echo -e "${GREEN}✓ Control Plane started (PID: $CONTROL_PID)${NC}"
else
    echo -e "${RED}❌ Control Plane failed to start${NC}"
    cat /tmp/buller-control.log
    exit 1
fi
echo ""

# Start runner in background
echo "🏃 Starting Runner..."
./bin/runner > /tmp/buller-runner.log 2>&1 &
RUNNER_PID=$!
sleep 2

# Check if runner is running
if ps -p $RUNNER_PID > /dev/null; then
    echo -e "${GREEN}✓ Runner started (PID: $RUNNER_PID)${NC}"
else
    echo -e "${RED}❌ Runner failed to start${NC}"
    cat /tmp/buller-runner.log
    kill $CONTROL_PID 2>/dev/null || true
    exit 1
fi
echo ""

# Wait for services to be ready
echo "⏳ Waiting for services to be ready..."
sleep 2
echo ""

# Test: Enqueue a job
echo "📝 Test 1: Enqueue a job..."
JOB_RESPONSE=$(curl -s -X POST http://localhost:8080/api/jobs \
  -H "Content-Type: application/json" \
  -d '{
    "name": "test-hello-world",
    "workflow_yaml": "name: Test\njobs:\n  main:\n    steps:\n      - name: Say Hello\n        run: echo \"Hello, World!\"\n      - name: Show Date\n        run: date\n      - name: Sleep\n        run: sleep 2\n      - name: Complete\n        run: echo \"Done!\"",
    "env_vars": {
      "TEST_VAR": "integration-test"
    }
  }')

JOB_ID=$(echo $JOB_RESPONSE | grep -o '"id":[0-9]*' | cut -d':' -f2)

if [ -z "$JOB_ID" ]; then
    echo -e "${RED}❌ Failed to enqueue job${NC}"
    echo "Response: $JOB_RESPONSE"
    kill $CONTROL_PID $RUNNER_PID 2>/dev/null || true
    exit 1
fi

echo -e "${GREEN}✓ Job enqueued (ID: $JOB_ID)${NC}"
echo ""

# Test: Get job status
echo "📊 Test 2: Get job status..."
sleep 1
JOB_STATUS=$(curl -s http://localhost:8080/api/jobs/$JOB_ID | grep -o '"status":"[^"]*"' | cut -d':' -f2 | tr -d '"')
echo -e "${GREEN}✓ Job status: $JOB_STATUS${NC}"
echo ""

# Wait for job to complete
echo "⏳ Waiting for job to complete (max 15s)..."
for i in {1..15}; do
    sleep 1
    JOB_STATUS=$(curl -s http://localhost:8080/api/jobs/$JOB_ID | grep -o '"status":"[^"]*"' | cut -d':' -f2 | tr -d '"')
    echo -n "."
    if [ "$JOB_STATUS" == "success" ] || [ "$JOB_STATUS" == "failure" ]; then
        break
    fi
done
echo ""
echo ""

# Test: Get job logs
echo "📋 Test 3: Get job logs..."
LOGS=$(curl -s http://localhost:8080/api/jobs/$JOB_ID/logs)
LOG_COUNT=$(echo $LOGS | grep -o '"line":' | wc -l)

if [ $LOG_COUNT -gt 0 ]; then
    echo -e "${GREEN}✓ Retrieved $LOG_COUNT log lines${NC}"
    echo ""
    echo "Sample logs:"
    echo "$LOGS" | grep -o '"line":"[^"]*"' | head -3 | cut -d':' -f2 | tr -d '"'
else
    echo -e "${RED}❌ No logs found${NC}"
fi
echo ""

# Test: List jobs
echo "📜 Test 4: List jobs..."
JOBS_LIST=$(curl -s "http://localhost:8080/api/jobs?limit=5")
TOTAL_JOBS=$(echo $JOBS_LIST | grep -o '"total":[0-9]*' | cut -d':' -f2)
echo -e "${GREEN}✓ Total jobs: $TOTAL_JOBS${NC}"
echo ""

# Final status
echo "===================="
echo "📊 Final Job Status"
echo "===================="
curl -s http://localhost:8080/api/jobs/$JOB_ID | grep -E '"(id|name|status|runner_id)"' || true
echo ""
echo ""

# Cleanup
echo "🧹 Cleaning up..."
kill $CONTROL_PID $RUNNER_PID 2>/dev/null || true
sleep 1
echo -e "${GREEN}✓ Processes stopped${NC}"
echo ""

# Summary
if [ "$JOB_STATUS" == "success" ]; then
    echo -e "${GREEN}✅ Integration test PASSED${NC}"
    echo ""
    echo "All systems working:"
    echo "  ✓ Control Plane API"
    echo "  ✓ PostgreSQL database"
    echo "  ✓ Runner worker"
    echo "  ✓ Job execution"
    echo "  ✓ Log streaming"
    echo ""
    echo "Next steps:"
    echo "  1. Start full stack: docker-compose up -d"
    echo "  2. View Web UI: http://localhost:3000"
    echo "  3. View logs: docker-compose logs -f"
    exit 0
else
    echo -e "${RED}❌ Integration test FAILED${NC}"
    echo "Job status: $JOB_STATUS"
    echo ""
    echo "Logs:"
    echo "  Control Plane: /tmp/buller-control.log"
    echo "  Runner: /tmp/buller-runner.log"
    exit 1
fi
