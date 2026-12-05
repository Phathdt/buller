# Human Approval Gate

Human approval gates enable workflows to pause at specific steps and wait for manual approval before continuing execution. This is useful for:

- Reviewing planning documents before implementation
- Approving deployment to production
- Validating critical configuration changes
- Manual quality gates in CI/CD pipelines

## Quick Start

### 1. Add Approval Step to Workflow

```yaml
name: Deploy to Production
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: ./ext/checkout
      - run: npm run build
      
      - name: Request production approval
        uses: ./ext/human-approve
        with:
          message: "Approve deployment to production"
          timeout: "3600"  # 1 hour timeout
```

### 2. Monitor Waiting Jobs

```bash
curl http://localhost:8080/api/jobs/waiting-approval
```

### 3. Approve or Reject

```bash
# Approve
curl -X POST http://localhost:8080/api/jobs/123/approve

# Reject
curl -X POST http://localhost:8080/api/jobs/123/reject \
  -H "Content-Type: application/json" \
  -d '{"reason": "Build artifacts need review"}'
```

## API Reference

### GET /api/jobs/waiting-approval

List all jobs waiting for approval.

**Query Parameters:**
- `limit` (optional): Maximum number of jobs to return (default: 50, max: 100)

**Response:**
```json
{
  "jobs": [
    {
      "id": 123,
      "name": "deploy-prod",
      "status": "waiting_approval",
      "approval_required": true,
      "created_at": "2026-12-05T11:30:00Z"
    }
  ],
  "count": 1
}
```

### POST /api/jobs/:id/approve

Approve a job waiting for approval.

**Response:**
```json
{
  "status": "approved",
  "job_id": 123,
  "message": "Job approved and will resume execution"
}
```

**Error Responses:**
- `400 Bad Request`: Job is not in waiting_approval status
- `404 Not Found`: Job does not exist

### POST /api/jobs/:id/reject

Reject a job waiting for approval.

**Request Body:**
```json
{
  "reason": "Deployment blocked due to failing tests"
}
```

**Response:**
```json
{
  "status": "rejected",
  "job_id": 123,
  "message": "Job rejected and marked as failed"
}
```

**Error Responses:**
- `400 Bad Request`: Job is not in waiting_approval status or invalid request body
- `404 Not Found`: Job does not exist

## Extension Reference

### human-approve

Signals that the workflow should pause and wait for human approval.

**Inputs:**

| Input | Required | Default | Description |
|-------|----------|---------|-------------|
| `message` | No | - | Message displayed to approver |
| `artifacts` | No | - | Comma-separated list of artifacts to review |
| `timeout` | No | `0` | Timeout in seconds (0 = no timeout) |

**Outputs:**

| Output | Description |
|--------|-------------|
| `approved` | `"true"` if approved, `"false"` if rejected |
| `approved_by` | User ID who approved |
| `approved_at` | ISO 8601 timestamp of approval |

**Example:**

```yaml
- name: Review planning phase
  uses: ./ext/human-approve
  with:
    message: "Review PRD and ADR before implementation"
    artifacts: "PRD.md,ADR.md"
    timeout: "7200"  # 2 hours
```

## How It Works

1. **Signal Detection**: The `human-approve` extension outputs `APPROVAL_REQUIRED=true` to stdout
2. **Status Update**: Worker detects the signal and updates job status to `waiting_approval`
3. **Wait**: Worker polls database every 5 seconds checking for status change
4. **Resume/Fail**: 
   - On approval: Job status → `success`, workflow continues
   - On rejection: Job status → `failure`, workflow fails

## Testing

Run the interactive test script:

```bash
./scripts/test-approval-gate.sh
```

This script will:
1. Create a test workflow with approval gate
2. Wait for job to reach `waiting_approval` status
3. Prompt you to approve or reject
4. Show the final workflow status

## Example Workflows

### Planning Phase Approval

```yaml
name: Feature Development
jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: ./ext/checkout
      - run: |
          # Generate planning documents
          echo "# PRD" > PRD.md
          echo "# ADR" > ADR.md
      
      - uses: ./ext/upload-artifact
        with:
          name: planning-docs
          path: "*.md"
      
      - uses: ./ext/human-approve
        with:
          message: "Review planning documents"
          artifacts: "PRD.md,ADR.md"
  
  implement:
    needs: [plan]
    runs-on: ubuntu-latest
    steps:
      - uses: ./ext/download-artifact
        with:
          name: planning-docs
      - run: echo "Implementing based on approved plan..."
```

### Production Deployment Gate

```yaml
name: Deploy to Production
jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: ./ext/checkout
      - run: npm run build
      - run: npm test
      
      - uses: ./ext/human-approve
        with:
          message: "Approve production deployment"
          timeout: "1800"  # 30 minutes
      
      - run: kubectl apply -f k8s/production/
```

## Architecture

### Database Schema

```sql
-- Jobs table columns
approval_required BOOLEAN
approved_by VARCHAR(255)
approved_at TIMESTAMP
```

### Polling Strategy

The worker uses simple database polling:

- **Interval**: 5 seconds
- **Timeout**: Configurable (default 1 hour)
- **Behavior**: Auto-reject on timeout

Future versions may migrate to PostgreSQL LISTEN/NOTIFY for real-time response.

## Limitations

- **Polling Delay**: 5-second latency between approval and resume
- **No UI**: Manual API calls required (UI coming in future release)
- **Resource Usage**: Container stays running during approval wait
- **Single Approver**: No multi-approver workflow support yet

## Related

- [Two-Phase Agent Workflow Design](../../plans/design-261205-1200-two-phase-agent-workflow.md)
- [Implementation Report](../../../orca/workspaces/buller/tương-tác-với-claude-code/plans/reports/agent-261205-1123-approval-implementation.md)
- Extension: `/ext/human-approve/`
