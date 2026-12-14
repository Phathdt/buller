import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { Options, SDKMessage } from "@anthropic-ai/claude-agent-sdk";
import { Agent, AgentResultError, type QueryFn, type ToolEvent } from "./agent.js";

interface Recorded {
  prompt: string;
  options: Options;
}

function assistantWrite(filePath: string, sessionId = "sess_1"): SDKMessage {
  return {
    type: "assistant",
    message: {
      id: "msg_1",
      type: "message",
      role: "assistant",
      model: "test",
      content: [
        {
          type: "tool_use",
          id: "toolu_1",
          name: "Write",
          input: { file_path: filePath, content: "# PRD" },
        },
      ],
      stop_reason: null,
      stop_sequence: null,
      usage: { input_tokens: 1, output_tokens: 1 },
    },
    parent_tool_use_id: null,
    uuid: "uuid_1",
    session_id: sessionId,
  } as unknown as SDKMessage;
}

function resultSuccess(text: string, sessionId = "sess_1"): SDKMessage {
  return {
    type: "result",
    subtype: "success",
    is_error: false,
    result: text,
    stop_reason: "end_turn",
    num_turns: 1,
    session_id: sessionId,
  } as unknown as SDKMessage;
}

function resultError(subtype: string, errors: string[]): SDKMessage {
  return {
    type: "result",
    subtype,
    is_error: true,
    errors,
    stop_reason: null,
    num_turns: 1,
    session_id: "sess_1",
  } as unknown as SDKMessage;
}

function fakeQuery(messages: SDKMessage[], calls: Recorded[]): QueryFn {
  return async function* ({ prompt, options }) {
    calls.push({ prompt, options });
    for (const message of messages) {
      yield message;
    }
  };
}

describe("Agent", () => {
  it("runs the Agent SDK query with workspace options and returns the result", async () => {
    const calls: Recorded[] = [];
    const events: ToolEvent[] = [];
    const agent = new Agent({
      workspace: "/tmp/ws",
      queryFn: fakeQuery(
        [assistantWrite("/tmp/ws/plans/PRD.md"), resultSuccess("done")],
        calls,
      ),
      onEvent: (event) => events.push(event),
    });

    const response = await agent.handleMessage("Create a PRD");

    assert.deepEqual(response, {
      response: "done",
      tool_calls: [
        { name: "Write", input: { file_path: "/tmp/ws/plans/PRD.md", content: "# PRD" } },
      ],
      stop_reason: "end_turn",
      session_id: "sess_1",
    });
    assert.deepEqual(events, [{ type: "file_created", path: "plans/PRD.md" }]);

    assert.equal(calls[0].prompt, "Create a PRD");
    assert.equal(calls[0].options.cwd, "/tmp/ws");
    assert.equal(calls[0].options.model, "claude-opus-5-5");
    assert.equal(calls[0].options.maxTurns, 10);
    assert.equal(calls[0].options.permissionMode, "bypassPermissions");
    assert.equal(calls[0].options.allowDangerouslySkipPermissions, true);
    assert.equal(calls[0].options.resume, undefined);
  });

  it("resumes the persisted session on later calls", async () => {
    const calls: Recorded[] = [];
    const agent = new Agent({
      queryFn: fakeQuery([resultSuccess("one"), resultSuccess("two")], calls),
    });

    await agent.handleMessage("first");
    const second = await agent.handleMessage("second");

    assert.equal(second.response, "two");
    assert.equal(calls[1].options.resume, "sess_1");
    assert.equal(agent.session, "sess_1");
  });

  it("logs file_created events to stdout by default", async () => {
    const lines: string[] = [];
    const original = console.log;
    console.log = (...args: unknown[]) => {
      lines.push(args.map(String).join(" "));
    };
    try {
      const agent = new Agent({
        queryFn: fakeQuery([assistantWrite("plans/PRD.md"), resultSuccess("ok")], []),
      });
      await agent.handleMessage("write");
    } finally {
      console.log = original;
    }

    assert.deepEqual(lines, ['EVENT: {"type":"file_created","path":"plans/PRD.md"}']);
  });

  it("throws AgentResultError for an error result", async () => {
    const agent = new Agent({
      queryFn: fakeQuery([resultError("error_max_turns", ["maximum turns reached"])], []),
    });

    await assert.rejects(agent.handleMessage("loop"), (error: unknown) => {
      assert.ok(error instanceof AgentResultError);
      assert.equal(error.subtype, "error_max_turns");
      assert.deepEqual(error.errors, ["maximum turns reached"]);
      return true;
    });
  });

  it("throws when the stream ends without a result message", async () => {
    const agent = new Agent({ queryFn: fakeQuery([assistantWrite("a.txt")], []) });

    await assert.rejects(agent.handleMessage("hi"), /without a result message/);
  });

  it("does not set mcpServers when edgeUrl or edgeToken is missing", async () => {
    const calls: Recorded[] = [];
    const agentNoUrl = new Agent({
      queryFn: fakeQuery([resultSuccess("ok")], calls),
      edgeToken: "jwt-only",
    });
    await agentNoUrl.handleMessage("hi");
    assert.equal(calls[0].options.mcpServers, undefined, "no mcpServers without edgeUrl");

    calls.length = 0;
    const agentNoToken = new Agent({
      queryFn: fakeQuery([resultSuccess("ok")], calls),
      edgeUrl: "http://edge:9090",
    });
    await agentNoToken.handleMessage("hi");
    assert.equal(calls[0].options.mcpServers, undefined, "no mcpServers without edgeToken");
  });

  it("sets mcpServers.edge when both edgeUrl and edgeToken are provided", async () => {
    const calls: Recorded[] = [];
    const agent = new Agent({
      queryFn: fakeQuery([resultSuccess("ok")], calls),
      edgeUrl: "http://edge:9090",
      edgeToken: "test-jwt",
    });
    await agent.handleMessage("hi");

    const mcp = calls[0].options.mcpServers as Record<string, unknown> | undefined;
    assert.ok(mcp, "mcpServers should be set");
    assert.ok("edge" in mcp, "mcpServers.edge should be present");
    const edge = mcp.edge as Record<string, unknown>;
    assert.equal(edge.type, "http");
    assert.equal(edge.url, "http://edge:9090/mcp");
    assert.deepEqual(edge.headers, { Authorization: "Bearer test-jwt" });
  });
});
