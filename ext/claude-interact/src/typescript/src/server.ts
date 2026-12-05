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
  const model = process.env.CLAUDE_MODEL || undefined;

  const agent = new Agent({ workspace, model });
  const app = createApp(agent);

  app.listen(port, () => {
    console.log(`agent service listening on :${port} (workspace: ${workspace})`);
  });
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
