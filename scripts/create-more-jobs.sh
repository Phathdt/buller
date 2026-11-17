#!/bin/bash
set -e

API_URL="${API_URL:-http://localhost:8080}"
BASE_URL="$API_URL/api/jobs"

# Function to create job
create_job() {
    local name=$1
    local workflow=$2
    local priority=${3:-0}

    response=$(jq -n \
        --arg name "$name" \
        --arg workflow "$workflow" \
        --argjson priority "$priority" \
        '{name: $name, workflow_yaml: $workflow, priority: $priority, timeout_seconds: 300}' | \
        curl -s -X POST "$BASE_URL" \
        -H "Content-Type: application/json" \
        -d @-)

    job_id=$(echo "$response" | jq -r '.id')

    if [ "$job_id" != "null" ] && [ -n "$job_id" ]; then
        echo "✓ Created job #$job_id: $name"
    else
        echo "✗ Failed: $name"
        echo "$response" | jq
    fi
}

echo "Creating additional test jobs..."
echo ""

# 1. Quick health check jobs
for i in {1..3}; do
    workflow="name: health-check-$i
jobs:
  main:
    steps:
      - name: check
        run: |
          echo 'Health check $i running...'
          sleep 1
          echo 'System status: OK'
          echo 'Response time: $(( RANDOM % 100 + 50 ))ms'"

    create_job "health-check-$i" "$workflow" $((5 - i))
done

echo ""

# 2. Data processing pipeline
workflow="name: data-pipeline
jobs:
  main:
    steps:
      - name: extract
        run: |
          echo 'Extracting data from source...'
          sleep 2
          echo 'Extracted 1000 records'

      - name: transform
        run: |
          echo 'Transforming data...'
          for i in {1..5}; do
            echo \"  Processing batch \$i\"
            sleep 1
          done
          echo 'Transformation complete'

      - name: load
        run: |
          echo 'Loading data to destination...'
          sleep 2
          echo 'Loaded successfully'"

create_job "etl-pipeline" "$workflow" 8

echo ""

# 3. Performance test
workflow="name: performance-test
jobs:
  main:
    steps:
      - name: warmup
        run: |
          echo 'Warming up system...'
          sleep 1
          echo 'Warmup complete'

      - name: benchmark
        run: |
          echo 'Running benchmark...'
          echo 'Test 1: Throughput - 1000 req/s'
          sleep 1
          echo 'Test 2: Latency - 50ms p95'
          sleep 1
          echo 'Test 3: Memory - 512MB peak'
          sleep 1
          echo 'Benchmark complete'"

create_job "performance-benchmark" "$workflow" 6

echo ""

# 4. Batch processing jobs
for i in {1..5}; do
    workflow="name: batch-$i
jobs:
  main:
    steps:
      - name: process
        run: |
          echo 'Processing batch $i...'
          sleep \$(( RANDOM % 3 + 2 ))
          echo 'Batch $i completed'"

    create_job "batch-processing-$i" "$workflow" $((10 - i))
done

echo ""
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "All jobs created! View at http://localhost:3000"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
