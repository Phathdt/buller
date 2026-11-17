#!/bin/bash
set -e

curl -X POST http://localhost:8080/api/jobs \
  -H "Content-Type: application/json" \
  -d @- <<'EOF' | jq .
{
  "name": "demo-workflow",
  "workflow_yaml": "name: Demo Workflow\njobs:\n  main:\n    steps:\n      - name: Checkout\n        run: echo \"Checking out code...\" && sleep 1\n      - name: Install Dependencies\n        run: echo \"Installing dependencies...\" && sleep 2 && echo \"Dependencies installed!\"\n      - name: Run Tests\n        run: echo \"Running tests...\" && sleep 1 && echo \"✓ All tests passed!\"\n      - name: Compile\n        run: echo \"Compiling application...\" && sleep 2 && echo \"✓ Compilation successful!\"\n      - name: Deploy\n        run: echo \"Deploying to production...\" && sleep 1 && echo \"✓ Deployment complete!\"",
  "env_vars": {
    "ENVIRONMENT": "production",
    "VERSION": "1.0.0"
  }
}
EOF
