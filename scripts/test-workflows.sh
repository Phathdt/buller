#!/bin/bash
set -e

API_URL="${API_URL:-http://localhost:8080}"
BASE_URL="$API_URL/api/jobs"

# Colors for output
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

echo "Testing Buller Job Queue Workflows"
echo "API: $BASE_URL"
echo ""

# Function to create a job and return its ID
create_job() {
    local name=$1
    local workflow=$2
    local priority=${3:-0}

    echo -e "${YELLOW}Creating job: $name${NC}"

    # Use jq to properly construct JSON with multi-line content
    response=$(jq -n \
        --arg name "$name" \
        --arg workflow "$workflow" \
        --argjson priority "$priority" \
        '{name: $name, workflow_yaml: $workflow, priority: $priority}' | \
        curl -s -X POST "$BASE_URL" \
        -H "Content-Type: application/json" \
        -d @-)

    job_id=$(echo "$response" | jq -r '.id')

    if [ "$job_id" != "null" ] && [ -n "$job_id" ]; then
        echo -e "${GREEN}✓ Created job #$job_id${NC}"
        echo "$job_id"
    else
        echo "✗ Failed to create job"
        echo "$response" | jq
        return 1
    fi
}

# 1. Small workflow - quick echo
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "1. Small Workflow - Simple echo"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"

small_workflow='name: small-echo
jobs:
  main:
    steps:
      - name: greeting
        run: |
          echo "Hello from Buller!"
          echo "Current time: $(date)"
          echo "Job completed successfully"
'

create_job "small-echo-test" "$small_workflow"
echo ""

# 2. Big workflow - multiple steps with delays
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "2. Big Workflow - Multi-step processing"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"

big_workflow='name: big-processing
jobs:
  main:
    steps:
      - name: initialize
        run: |
          echo "Initializing big job..."
          echo "Setting up environment"
          sleep 2
          echo "Environment ready"

      - name: data-processing
        run: |
          echo "Processing data batch 1..."
          for i in {1..5}; do
            echo "  Processing item $i/5"
            sleep 1
          done
          echo "Data processing complete"

      - name: analysis
        run: |
          echo "Running analysis..."
          echo "Analyzing results..."
          sleep 2
          echo "Analysis complete"

      - name: report
        run: |
          echo "Generating report..."
          echo "Report Summary:"
          echo "  - Items processed: 5"
          echo "  - Success rate: 100%"
          echo "  - Duration: ~10 seconds"
          echo "Report generation complete"
'

create_job "big-multi-step-job" "$big_workflow" 5
echo ""

# 3. Refactor workflow - code quality checks
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "3. Refactor Workflow - Code quality checks"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"

refactor_workflow='name: refactor-checks
jobs:
  main:
    steps:
      - name: lint
        run: |
          echo "Running linter..."
          echo "  ✓ Checking code style"
          echo "  ✓ Checking naming conventions"
          echo "  ✓ Checking documentation"
          sleep 1
          echo "Linting passed: 0 errors, 0 warnings"

      - name: type-check
        run: |
          echo "Running type checker..."
          echo "  ✓ Checking type safety"
          echo "  ✓ Validating interfaces"
          sleep 1
          echo "Type check passed"

      - name: unit-tests
        run: |
          echo "Running unit tests..."
          for i in {1..3}; do
            echo "  ✓ Test suite $i passed"
            sleep 0.5
          done
          echo "All tests passed: 25/25"

      - name: refactor-report
        run: |
          echo "Generating refactor recommendations..."
          echo ""
          echo "Refactoring Report:"
          echo "  - Code complexity: Low"
          echo "  - Test coverage: 95%"
          echo "  - Duplicate code: 0 instances"
          echo "  - Recommendations: 3 minor improvements"
          echo ""
          echo "Refactor analysis complete"
'

create_job "refactor-code-quality" "$refactor_workflow" 3
echo ""

# 4. Parallel workflow simulation
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "4. Parallel Jobs - Simulating concurrent execution"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"

parallel_workflow='name: parallel-task
jobs:
  main:
    steps:
      - name: task
        run: |
          echo "Executing task TASK_NUM"
          sleep 3
          echo "Task TASK_NUM complete"
'

for i in {1..3}; do
    workflow_with_id=$(echo "$parallel_workflow" | sed "s/TASK_NUM/$i/g")
    create_job "parallel-task-$i" "$workflow_with_id" 1
done
echo ""

# 5. Error handling workflow
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "5. Error Handling - Demonstrating failure scenarios"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"

error_workflow='name: error-test
jobs:
  main:
    steps:
      - name: setup
        run: |
          echo "Setting up..."
          sleep 1
          echo "Setup complete"

      - name: risky-operation
        run: |
          echo "Running risky operation..."
          echo "This step will fail intentionally"
          sleep 1
          exit 1

      - name: cleanup
        run: |
          echo "This step will not run due to previous failure"
'

create_job "error-handling-test" "$error_workflow"
echo ""

# Summary
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "Test workflows created successfully!"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo ""
echo "View jobs in the web interface: http://localhost:3000"
echo "Or check via API:"
echo "  curl $BASE_URL | jq"
echo ""
echo "Watch logs for a specific job:"
echo "  curl $BASE_URL/<job-id>/logs | jq"
echo ""
