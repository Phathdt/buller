export const AI_WORKFLOW_YAML = `name: AI Feature Development
on: manual

jobs:
  planning:
    runs-on: ubuntu-latest
    steps:
      - uses: ./ext/checkout

      - uses: ./ext/setup-go
        with:
          go-version: "1.23"

      - uses: ./ext/setup-node
        with:
          node-version: "26"

      - uses: ./ext/claude-interact
        with:
          mode: interactive
          phase: planning
          output_artifacts:
            - PRD.md
            - ADR.md
            - IMPLEMENTATION_PLAN.md

      - uses: ./ext/human-approve
        with:
          message: "Review planning documents before implementation"
          artifacts: "PRD.md,ADR.md,IMPLEMENTATION_PLAN.md"

  implementation:
    runs-on: ubuntu-latest
    needs: [planning]
    steps:
      - uses: ./ext/checkout

      - uses: ./ext/setup-go
        with:
          go-version: "1.23"

      - uses: ./ext/setup-node
        with:
          node-version: "26"

      - uses: ./ext/claude-interact
        with:
          mode: autonomous
          phase: implementation
          input_artifacts:
            - PRD.md
            - ADR.md
            - IMPLEMENTATION_PLAN.md
          git_branch: "feature/ai-{workflow_run_id}"
          create_pr: true
`;
