import express, { type Express, type Request, type Response } from "express";
import { Agent, DEFAULT_WORKSPACE, type AgentResponse } from "./agent";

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

if (require.main === module) {
  main();
}
