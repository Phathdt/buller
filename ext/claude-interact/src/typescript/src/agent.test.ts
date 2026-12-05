import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type Anthropic from "@anthropic-ai/sdk";
import { Agent, type AgentClient } from "./agent";

function assistantReply(text: string): Anthropic.Beta.Messages.BetaMessage {
  return {
    id: `msg_${text}`,
    type: "message",
    role: "assistant",
    model: "test-model",
    content: [{ type: "text", text, citations: [] }],
    stop_reason: "end_turn",
    stop_sequence: null,
    usage: { input_tokens: 1, output_tokens: 1 },
  } as unknown as Anthropic.Beta.Messages.BetaMessage;
}

function fakeClient() {
  const calls: Anthropic.Beta.Messages.BetaToolRunnerParams[] = [];
  const client: AgentClient = {
    beta: {
      messages: {
        toolRunner(params) {
          calls.push(params);
          return {
            runUntilDone: async () => assistantReply(`reply ${calls.length}`),
          };
        },
      },
    },
  };
  return { client, calls };
}

describe("Agent", () => {
  it("sends the user message and returns the assistant text", async () => {
    const { client, calls } = fakeClient();
    const agent = new Agent({ client, workspace: "/tmp/workspace" });

    const result = await agent.handleMessage("hello");

    assert.equal(result.response, "reply 1");
    assert.equal(result.stop_reason, "end_turn");
    assert.deepEqual(result.tool_calls, []);
    assert.deepEqual(calls[0].messages, [{ role: "user", content: "hello" }]);
    assert.equal(calls[0].max_iterations, 10);
    assert.equal(calls[0].model, "claude-opus-5-5");
    assert.equal(calls[0].tools.length, 3);
  });

  it("persists conversation state across calls", async () => {
    const { client, calls } = fakeClient();
    const agent = new Agent({ client, workspace: "/tmp/workspace" });

    await agent.handleMessage("first");
    const second = await agent.handleMessage("second");

    assert.equal(second.response, "reply 2");
    assert.deepEqual(calls[1].messages, [
      { role: "user", content: "first" },
      { role: "assistant", content: assistantReply("reply 1").content },
      { role: "user", content: "second" },
    ]);
    assert.equal(agent.history.length, 4);
  });

  it("keeps the runner's full turn history, including tool exchanges", async () => {
    const fullHistory = [
      { role: "user", content: "first" },
      {
        role: "assistant",
        content: [{ type: "tool_use", id: "toolu_1", name: "write_file", input: {} }],
      },
      {
        role: "user",
        content: [{ type: "tool_result", tool_use_id: "toolu_1", content: "ok" }],
      },
      { role: "assistant", content: [{ type: "text", text: "done" }] },
    ] as unknown as Anthropic.Beta.Messages.BetaMessageParam[];

    const client: AgentClient = {
      beta: {
        messages: {
          toolRunner: () => ({
            params: { messages: fullHistory },
            runUntilDone: async () => assistantReply("done"),
          }),
        },
      },
    };
    const agent = new Agent({ client });

    await agent.handleMessage("first");

    assert.deepEqual(agent.history, fullHistory);
  });

  it("does not commit a turn when the tool runner fails", async () => {
    const client: AgentClient = {
      beta: {
        messages: {
          toolRunner: () => ({
            runUntilDone: async () => {
              throw new Error("api down");
            },
          }),
        },
      },
    };
    const agent = new Agent({ client });

    await assert.rejects(agent.handleMessage("hello"), /api down/);
    assert.equal(agent.history.length, 0);
  });
});
