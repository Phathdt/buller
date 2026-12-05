import assert from "node:assert/strict";
import type { AddressInfo } from "node:net";
import { after, before, describe, it } from "node:test";
import { createApp, type MessageHandler } from "./server.js";
import type { AgentResponse } from "./agent.js";

const reply: AgentResponse = {
  response: "hello from the agent",
  tool_calls: [{ name: "Write", input: { file_path: "a.txt", content: "x" } }],
  stop_reason: "end_turn",
  session_id: "sess_test",
};

const handler: MessageHandler = {
  async handleMessage(message: string) {
    if (message === "boom") {
      throw new Error("agent exploded");
    }
    return { ...reply, response: `${reply.response}: ${message}` };
  },
};

describe("HTTP server", () => {
  let baseUrl: string;
  let close: () => Promise<void>;

  before(async () => {
    const server = createApp(handler).listen(0);
    await new Promise<void>((resolve) => server.once("listening", resolve));
    const { port } = server.address() as AddressInfo;
    baseUrl = `http://127.0.0.1:${port}`;
    close = () => new Promise<void>((resolve) => server.close(() => resolve()));
  });

  after(async () => {
    await close();
  });

  it("GET /health responds ok", async () => {
    const response = await fetch(`${baseUrl}/health`);
    assert.equal(response.status, 200);
    assert.deepEqual(await response.json(), { status: "ok" });
  });

  it("POST /message returns the agent response", async () => {
    const response = await fetch(`${baseUrl}/message`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ message: "hi" }),
    });

    assert.equal(response.status, 200);
    assert.deepEqual(await response.json(), {
      response: "hello from the agent: hi",
      tool_calls: reply.tool_calls,
      stop_reason: "end_turn",
      session_id: "sess_test",
    });
  });

  it("rejects an empty message", async () => {
    const response = await fetch(`${baseUrl}/message`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ message: "   " }),
    });

    assert.equal(response.status, 400);
    assert.deepEqual(await response.json(), { error: "message must be a non-empty string" });
  });

  it("returns 500 when the agent fails", async () => {
    const response = await fetch(`${baseUrl}/message`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ message: "boom" }),
    });

    assert.equal(response.status, 500);
    assert.deepEqual(await response.json(), { error: "agent exploded" });
  });
});
