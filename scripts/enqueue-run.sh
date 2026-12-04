#!/usr/bin/env bash
# Enqueue a multi-job workflow run via the control-plane API.
set -euo pipefail

API="${API_URL:-http://localhost:8080}"
WORKFLOW_FILE="${1:-$(dirname "$0")/multi-job-demo.yml}"

if [[ ! -f "$WORKFLOW_FILE" ]]; then
  echo "ERROR: workflow file not found: $WORKFLOW_FILE" >&2
  exit 1
fi

WORKFLOW_YAML=$(cat "$WORKFLOW_FILE")

PAYLOAD=$(jq -n \
  --arg name "multi-job-demo-$(date +%s)" \
  --arg yaml "$WORKFLOW_YAML" \
  '{name: $name, workflow_yaml: $yaml, labels: ["demo", "multi-job"], priority: 0}')

echo "==> Enqueueing workflow run to $API/api/runs ..."
RESPONSE=$(curl -s -w "\n%{http_code}" \
  -X POST "$API/api/runs" \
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

RUN_ID=$(echo "$BODY" | jq -r '.run_id // empty')
if [[ -n "$RUN_ID" ]]; then
  echo ""
  echo "==> Workflow run created: run_id=$RUN_ID"
  echo "==> Poll status: curl $API/api/runs/$RUN_ID"
fi
