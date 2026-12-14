import path from "node:path";
import { fileURLToPath } from "node:url";
import express, { type Express, type Request, type Response } from "express";
import {
  Agent,
  AgentResultError,
  DEFAULT_WORKSPACE,
  type AgentResponse,
} from "./agent.js";

export interface MessageHandler {
  handleMessage(message: string): Promise<AgentResponse>;
}

export function createApp(agent: MessageHandler): Express {
  const app = express();
  app.use(express.json({ limit: "2mb" }));

  app.get("/health", (_req: Request, res: Response) => {
    res.json({ status: "ok" });
  });

  app.post("/message", async (req: Request, res: Response) => {
    const message = req.body?.message;
    if (typeof message !== "string" || message.trim() === "") {
      res.status(400).json({ error: "message must be a non-empty string" });
      return;
    }

    try {
      const result = await agent.handleMessage(message);
      res.json(result);
    } catch (error) {
      console.error("agent request failed:", error);
      if (error instanceof AgentResultError) {
        res.status(500).json({
          error: error.message,
          stop_reason: error.subtype,
          session_id: error.sessionId ?? null,
        });
        return;
      }
      res.status(500).json({
        error: error instanceof Error ? error.message : "agent request failed",
      });
    }
  });

  return app;
}

function main(): void {
  const port = Number(process.env.PORT ?? 8080);
  const workspace = process.env.WORKSPACE_DIR ?? DEFAULT_WORKSPACE;
  // ANTHROPIC_MODEL is the canonical var injected by the Buller runner;
  // CLAUDE_MODEL is accepted as a fallback for backwards compatibility.
  const model = process.env.ANTHROPIC_MODEL || process.env.CLAUDE_MODEL || undefined;
  // EDGE_URL and EDGE_JWT are injected by the runner when the container runs
  // inside the Buller Edge Gateway. When both are present the agent SDK is
  // pointed at the Edge MCP endpoint so GitHub tools are available without
  // any GitHub credentials in the container.
  const edgeUrl = process.env.EDGE_URL || undefined;
  const edgeToken =
    process.env.EDGE_JWT ||
    process.env.ANTHROPIC_AUTH_TOKEN ||
    process.env.ANTHROPIC_API_KEY ||
    undefined;

  const agent = new Agent({ workspace, model, edgeUrl, edgeToken });
  const app = createApp(agent);

  app.listen(port, () => {
    const mcpStatus = edgeUrl ? `mcp: ${edgeUrl}/mcp` : "mcp: disabled";
    console.log(`agent service listening on :${port} (workspace: ${workspace}, ${mcpStatus})`);
  });
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
