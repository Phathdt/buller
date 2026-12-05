# Human Approve Extension

Pause job execution and wait for human approval before proceeding to the next step.

## Use Case

Commonly used between planning and implementation phases to give humans a chance to review generated artifacts (PRD, ADR, Implementation Plans) before autonomous code implementation begins.

## Inputs

| Input | Description | Required | Default |
|-------|-------------|----------|---------|
| `message` | Message to display in approval dialog | No | "Please review and approve to proceed" |
| `artifacts` | Comma-separated list of artifact names to review | No | "" |
| `timeout` | Approval timeout in seconds (0 = no timeout) | No | "0" |

## Outputs

| Output | Description |
|--------|-------------|
| `approved` | Whether the job was approved (`true`/`false`) |
| `approved_by` | User ID who approved |
| `approved_at` | Timestamp when approved |

## Example Usage

### Basic Approval Gate

```yaml
steps:
  - uses: ./ext/claude-interact
    with:
      mode: interactive
      phase: planning

  - uses: ./ext/human-approve
    with:
      message: "Review planning artifacts before implementation"
```

### With Artifact Review

```yaml
steps:
  - uses: ./ext/claude-interact
    with:
      mode: interactive
      output_artifacts:
        - PRD.md
        - ADR.md
        - IMPLEMENTATION_PLAN.md

  - uses: ./ext/human-approve
    with:
      message: "Review PRD, ADR, and Implementation Plan"
      artifacts: "PRD.md,ADR.md,IMPLEMENTATION_PLAN.md"
```

### With Timeout

```yaml
steps:
  - uses: ./ext/human-approve
    with:
      message: "Auto-approve after 1 hour if no response"
      timeout: "3600"
```

## How It Works

1. When this step runs, it signals the worker that approval is required
2. Worker updates job status to `waiting_approval`
3. Job execution pauses
4. UI shows approval dialog with artifacts and message
5. User reviews artifacts via UI
6. User clicks "Approve" or "Reject"
7. API endpoint processes approval:
   - **Approve**: Job status → `running`, step continues
   - **Reject**: Job status → `failure`, workflow cancelled

## API Endpoints

### Approve Job

```bash
POST /api/jobs/{job_id}/approve
Authorization: Bearer <token>
```

Response:
```json
{
  "status": "approved",
  "next_job": "implement"
}
```

### Reject Job

```bash
POST /api/jobs/{job_id}/reject
Authorization: Bearer <token>
Content-Type: application/json

{
  "reason": "PRD needs revision"
}
```

Response:
```json
{
  "status": "rejected"
}
```

## UI Integration

The UI should:

1. Poll or listen for jobs with `status = 'waiting_approval'`
2. Display approval dialog with:
   - Approval message
   - List of artifacts with download/view links
   - Approve and Reject buttons
3. Call the appropriate API endpoint when user decides

Example UI:

```
┌─────────────────────────────────────────────┐
│ Approval Required                           │
├─────────────────────────────────────────────┤
│ Review PRD, ADR, and Implementation Plan    │
│                                             │
│ Artifacts ready for review:                 │
│ • PRD.md                    [View] [Download]│
│ • ADR.md                    [View] [Download]│
│ • IMPLEMENTATION_PLAN.md    [View] [Download]│
│                                             │
│           [Reject]           [Approve]      │
└─────────────────────────────────────────────┘
```

## Implementation Notes

- The extension itself just signals the requirement
- The worker's step executor handles the actual pause/resume logic
- Approval state is tracked in the `jobs` table:
  - `approval_required BOOLEAN`
  - `approved_by VARCHAR`
  - `approved_at TIMESTAMP`
- Container can be stopped during approval wait to save resources
- Session state (`agent_session_id`) is preserved for resumption

## See Also

- [Claude Interact Extension](../claude-interact/README.md)
- [Two-Phase Workflow Design](../../plans/design-261205-1200-two-phase-agent-workflow.md)
