#!/usr/bin/env bash
# Enqueue a Go CI workflow job via the control-plane API.
set -euo pipefail

API="${API_URL:-http://localhost:8080}"
WORKFLOW_FILE="${1:-$(dirname "$0")/go-ci.yml}"

if [[ ! -f "$WORKFLOW_FILE" ]]; then
  echo "ERROR: workflow file not found: $WORKFLOW_FILE" >&2
  exit 1
fi

WORKFLOW_YAML=$(cat "$WORKFLOW_FILE")

PAYLOAD=$(jq -n \
  --arg name "go-ci-$(date +%s)" \
  --arg yaml "$WORKFLOW_YAML" \
  '{name: $name, workflow_yaml: $yaml, labels: ["go", "ci"], priority: 0}')

echo "==> Enqueueing job to $API/api/jobs ..."
RESPONSE=$(curl -s -w "\n%{http_code}" \
  -X POST "$API/api/jobs" \
  -H "Content-Type: application/json" \
  -d "$PAYLOAD")

HTTP_CODE=$(echo "$RESPONSE" | tail -1)
BODY=$(echo "$RESPONSE" | head -n -1)

echo "HTTP $HTTP_CODE"
echo "$BODY" | jq . 2>/dev/null || echo "$BODY"

if [[ "$HTTP_CODE" != "200" && "$HTTP_CODE" != "201" ]]; then
  echo "ERROR: enqueue failed" >&2
  exit 1
fi

JOB_ID=$(echo "$BODY" | jq -r '.id // .job_id // empty')
if [[ -n "$JOB_ID" ]]; then
  echo ""
  echo "==> Job enqueued: id=$JOB_ID"
  echo "==> Poll status: curl $API/jobs/$JOB_ID"
fi
