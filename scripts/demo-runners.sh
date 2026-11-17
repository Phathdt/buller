#!/bin/bash
set -e

API_URL="${API_URL:-http://localhost:8080}"

echo "════════════════════════════════════════════════════════════"
echo "  Buller Runner Management Demo"
echo "════════════════════════════════════════════════════════════"
echo ""

# Function to display runners
show_runners() {
    echo "📊 Active Runners:"
    echo "────────────────────────────────────────────────────────────"
    curl -s "$API_URL/api/runners" | jq -r '
        "Total: \(.total)",
        "Online: \([.runners[] | select(.status == "online")] | length)",
        "",
        "Runner Details:",
        (.runners[] | "  • \(.id) (\(.hostname)) - \(.status) - Jobs: \(.jobs_completed)/\(.jobs_failed)")
    '
    echo ""
}

# Function to show jobs with runner assignments
show_jobs() {
    echo "💼 Recent Jobs with Runner Assignments:"
    echo "────────────────────────────────────────────────────────────"
    curl -s "$API_URL/api/jobs?limit=10" | jq -r '
        .jobs[] | "  Job #\(.id): \(.name) - \(.status) - Runner: \(.runner_id // "not assigned")"
    '
    echo ""
}

# Show current state
show_runners
show_jobs

echo "════════════════════════════════════════════════════════════"
echo "  Dynamic Scaling Demo"
echo "════════════════════════════════════════════════════════════"
echo ""

# Check current runner count
echo "Step 1: Current runner count"
current=$(docker compose ps runner -q | wc -l)
echo "  → $current runners running"
echo ""

# Scale to 5
echo "Step 2: Scaling up to 5 runners..."
docker compose up -d --scale runner=5 > /dev/null 2>&1
sleep 3
echo "  → Scaled to 5 runners"
show_runners

# Scale to 2
echo "Step 3: Scaling down to 2 runners..."
docker compose up -d --scale runner=2 > /dev/null 2>&1
sleep 3
echo "  → Scaled to 2 runners"
echo "  → Note: Stopped runners will appear offline after 30s (heartbeat timeout)"
show_runners

# Scale back to 3
echo "Step 4: Scaling back to 3 runners (default)..."
docker compose up -d --scale runner=3 > /dev/null 2>&1
sleep 3
echo "  → Scaled to 3 runners"
show_runners

echo "════════════════════════════════════════════════════════════"
echo "  API Endpoints"
echo "════════════════════════════════════════════════════════════"
echo ""
echo "Runners API:"
echo "  GET $API_URL/api/runners"
echo ""
echo "Jobs API (with runner_id):"
echo "  GET $API_URL/api/jobs"
echo "  GET $API_URL/api/jobs/:id"
echo ""
echo "Web Interface:"
echo "  http://localhost:3000"
echo ""
