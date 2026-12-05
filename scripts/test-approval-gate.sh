#!/bin/bash
# Manual test script for human approval gate integration

set -e

BASE_URL="http://localhost:8080"
WORKFLOW_FILE="examples/workflows/test-approval.yml"

echo "==================================="
echo "Human Approval Gate Test Script"
echo "==================================="
echo ""

# Color codes
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
NC='\033[0m' # No Color

# Step 1: Create workflow run
echo -e "${YELLOW}Step 1: Creating workflow run...${NC}"
RESPONSE=$(curl -s -X POST "$BASE_URL/api/runs" \
  -H "Content-Type: application/json" \
  -d "{
    \"workflow_file\": \"$WORKFLOW_FILE\",
    \"workflow_name\": \"Test Approval Gate\"
  }")

echo "$RESPONSE" | jq .

RUN_ID=$(echo "$RESPONSE" | jq -r '.run_id')
PLAN_JOB_ID=$(echo "$RESPONSE" | jq -r '.jobs[] | select(.job_name == "plan") | .id')

echo -e "${GREEN}✓ Workflow run created: Run ID = $RUN_ID, Plan Job ID = $PLAN_JOB_ID${NC}"
echo ""

# Step 2: Wait for job to reach waiting_approval status
echo -e "${YELLOW}Step 2: Waiting for job to reach waiting_approval status...${NC}"
echo "This may take 10-30 seconds depending on workflow execution time"
echo ""

MAX_WAIT=60
WAITED=0
while [ $WAITED -lt $MAX_WAIT ]; do
  JOB_STATUS=$(curl -s "$BASE_URL/api/jobs/$PLAN_JOB_ID" | jq -r '.status')

  if [ "$JOB_STATUS" = "waiting_approval" ]; then
    echo -e "${GREEN}✓ Job is now waiting for approval!${NC}"
    break
  elif [ "$JOB_STATUS" = "failure" ]; then
    echo -e "${RED}✗ Job failed before reaching approval step${NC}"
    curl -s "$BASE_URL/api/jobs/$PLAN_JOB_ID" | jq .
    exit 1
  else
    echo "Current status: $JOB_STATUS (waited ${WAITED}s)"
    sleep 5
    WAITED=$((WAITED + 5))
  fi
done

if [ $WAITED -ge $MAX_WAIT ]; then
  echo -e "${RED}✗ Timeout waiting for job to reach waiting_approval status${NC}"
  exit 1
fi

echo ""

# Step 3: List jobs waiting for approval
echo -e "${YELLOW}Step 3: Listing all jobs waiting for approval...${NC}"
curl -s "$BASE_URL/api/jobs/waiting-approval" | jq .
echo ""

# Step 4: Show logs
echo -e "${YELLOW}Step 4: Showing job logs (last 20 lines)...${NC}"
curl -s "$BASE_URL/api/jobs/$PLAN_JOB_ID/logs" | jq -r '.logs[-20:] | .[] | "\(.step) [\(.stream)]: \(.line)"'
echo ""

# Step 5: Prompt for approval/rejection
echo -e "${YELLOW}Step 5: Approval Decision${NC}"
echo "Job $PLAN_JOB_ID is waiting for approval."
echo ""
echo "Options:"
echo "  1) Approve job (workflow will continue)"
echo "  2) Reject job (workflow will fail)"
echo "  3) Cancel (leave job in waiting state)"
echo ""
read -p "Enter your choice (1/2/3): " CHOICE

case $CHOICE in
  1)
    # Approve
    echo ""
    echo -e "${YELLOW}Approving job...${NC}"
    APPROVE_RESPONSE=$(curl -s -X POST "$BASE_URL/api/jobs/$PLAN_JOB_ID/approve")
    echo "$APPROVE_RESPONSE" | jq .
    echo -e "${GREEN}✓ Job approved!${NC}"
    echo ""

    # Wait for completion
    echo -e "${YELLOW}Waiting for workflow to complete...${NC}"
    sleep 10

    echo "Final workflow status:"
    curl -s "$BASE_URL/api/runs/$RUN_ID" | jq .
    ;;

  2)
    # Reject
    echo ""
    read -p "Enter rejection reason: " REASON
    echo ""
    echo -e "${YELLOW}Rejecting job...${NC}"
    REJECT_RESPONSE=$(curl -s -X POST "$BASE_URL/api/jobs/$PLAN_JOB_ID/reject" \
      -H "Content-Type: application/json" \
      -d "{\"reason\": \"$REASON\"}")
    echo "$REJECT_RESPONSE" | jq .
    echo -e "${RED}✓ Job rejected!${NC}"
    echo ""

    echo "Final job status:"
    curl -s "$BASE_URL/api/jobs/$PLAN_JOB_ID" | jq .
    ;;

  3)
    # Cancel
    echo ""
    echo -e "${YELLOW}Test cancelled. Job $PLAN_JOB_ID remains in waiting_approval state.${NC}"
    echo "You can approve/reject it later with:"
    echo "  Approve: curl -X POST $BASE_URL/api/jobs/$PLAN_JOB_ID/approve"
    echo "  Reject:  curl -X POST $BASE_URL/api/jobs/$PLAN_JOB_ID/reject -d '{\"reason\":\"...\"}'"
    ;;

  *)
    echo -e "${RED}Invalid choice${NC}"
    exit 1
    ;;
esac

echo ""
echo -e "${GREEN}==================================="
echo "Test Complete!"
echo "===================================${NC}"
