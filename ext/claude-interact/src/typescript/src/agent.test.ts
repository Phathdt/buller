import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { Options, SDKMessage } from "@anthropic-ai/claude-agent-sdk";
import {
  Agent,
  AgentResultError,
  decodeJwtClaims,
  isTruthy,
  parseGitRemoteURL,
  type FetchFn,
  type GitFn,
  type PublishResult,
  type QueryFn,
  type ToolEvent,
} from "./agent.js";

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

// ---------------------------------------------------------------------------
// Helper type for mock fetch
// ---------------------------------------------------------------------------

interface FakeMcpCall {
  url: string;
  toolName: string;
  args: Record<string, unknown>;
}

function fakeMcpFetch(
  calls: FakeMcpCall[],
  handler: (toolName: string) => { ok: boolean; body: unknown },
): FetchFn {
  return async (input, init) => {
    const body = JSON.parse((init?.body as string) ?? "{}") as {
      params?: { name?: string; arguments?: Record<string, unknown> };
    };
    const toolName = body.params?.name ?? "";
    const args = body.params?.arguments ?? {};
    calls.push({ url: String(input), toolName, args });

    const { ok, body: respBody } = handler(toolName);
    const status = ok ? 200 : 500;
    return new Response(JSON.stringify(respBody), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  };
}

function successMcpResponse(result: unknown = {}): { ok: boolean; body: unknown } {
  return { ok: true, body: { jsonrpc: "2.0", id: 1, result } };
}

// ---------------------------------------------------------------------------
// Container-side publish tests
// ---------------------------------------------------------------------------

describe("container-side publish", () => {
  // Returns a queryFn that yields a successful result with no tool calls.
  function simpleQuery(): QueryFn {
    return fakeQuery([resultSuccess("task done")], []);
  }

  // Returns a gitFn stub: status returns the given porcelain output; remote
  // returns a fixed GitHub HTTPS URL.
  function fakeGit(statusOutput: string | null): GitFn {
    return (args) => {
      if (args[0] === "status") return statusOutput;
      if (args[0] === "remote") return "https://github.com/owner/repo.git";
      return null;
    };
  }

  it("calls create_branch, push_files, create_pull_request when BULLER_PUSH_CHANGES=1 and files changed", async () => {
    const mcpCalls: FakeMcpCall[] = [];
    const fetchFn = fakeMcpFetch(mcpCalls, () => successMcpResponse());

    // Write a temp file so stat() and readFile() can resolve it.
    const { mkdtemp, writeFile } = await import("node:fs/promises");
    const { tmpdir } = await import("node:os");
    const ws = await mkdtemp(tmpdir() + "/agent-test-");
    await writeFile(ws + "/changed.ts", "export const x = 1;");

    const agent = new Agent({
      workspace: ws,
      queryFn: simpleQuery(),
      fetchFn,
      gitFn: fakeGit(" M changed.ts"),
      edgeUrl: "http://edge:9090",
      edgeToken: "test-jwt",
      env: {
        BULLER_PUSH_CHANGES: "1",
        BULLER_JOB_ID: "42",
        BULLER_PUSH_REPO: "owner/repo",
      },
    });

    await agent.handleMessage("do the work");

    const toolNames = mcpCalls.map((c) => c.toolName);
    assert.ok(toolNames.includes("github__create_branch"), "should call create_branch");
    assert.ok(toolNames.includes("github__push_files"), "should call push_files");
    assert.ok(toolNames.includes("github__create_pull_request"), "should call create_pull_request");

    const pushCall = mcpCalls.find((c) => c.toolName === "github__push_files");
    assert.ok(pushCall, "push_files call present");
    assert.equal(pushCall.args.owner, "owner");
    assert.equal(pushCall.args.repo, "repo");
    assert.equal(pushCall.args.branch, "buller/job-42");
  });

  it("skips publish when BULLER_PUSH_CHANGES is not set", async () => {
    const mcpCalls: FakeMcpCall[] = [];
    const fetchFn = fakeMcpFetch(mcpCalls, () => successMcpResponse());

    const agent = new Agent({
      queryFn: simpleQuery(),
      fetchFn,
      gitFn: fakeGit(" M file.ts"),
      edgeUrl: "http://edge:9090",
      edgeToken: "test-jwt",
      env: {},
    });

    const response = await agent.handleMessage("do the work");

    assert.equal(response.response, "task done");
    assert.equal(mcpCalls.length, 0, "no MCP calls when publish disabled");
  });

  it("publish failure does not change exit code or throw from handleMessage", async () => {
    // push_files will fail
    const fetchFn = fakeMcpFetch([], (toolName) => {
      if (toolName === "github__push_files") {
        return { ok: true, body: { jsonrpc: "2.0", id: 1, error: { code: -32000, message: "push failed" } } };
      }
      return successMcpResponse();
    });

    const { mkdtemp, writeFile } = await import("node:fs/promises");
    const { tmpdir } = await import("node:os");
    const ws = await mkdtemp(tmpdir() + "/agent-test-");
    await writeFile(ws + "/f.ts", "x");

    const agent = new Agent({
      workspace: ws,
      queryFn: simpleQuery(),
      fetchFn,
      gitFn: fakeGit(" M f.ts"),
      edgeUrl: "http://edge:9090",
      edgeToken: "test-jwt",
      env: {
        BULLER_PUSH_CHANGES: "true",
        BULLER_PUSH_REPO: "owner/repo",
        BULLER_JOB_ID: "7",
      },
    });

    // Should resolve (not reject) even though push_files returned an RPC error
    const response = await agent.handleMessage("do the work");
    assert.equal(response.response, "task done");
    assert.equal(response.stop_reason, "end_turn");
  });

  it("publish runs at most once across multiple handleMessage calls", async () => {
    const mcpCalls: FakeMcpCall[] = [];
    const fetchFn = fakeMcpFetch(mcpCalls, () => successMcpResponse());

    const { mkdtemp, writeFile } = await import("node:fs/promises");
    const { tmpdir } = await import("node:os");
    const ws = await mkdtemp(tmpdir() + "/agent-test-");
    await writeFile(ws + "/f.ts", "x");

    const twoMessages: QueryFn = (async function* () {
      yield resultSuccess("first");
      yield resultSuccess("second");
    }) as unknown as QueryFn;

    // Build a queryFn that alternates between the two results
    let callCount = 0;
    const multiQuery: QueryFn = async function* (params) {
      void params;
      callCount += 1;
      yield resultSuccess(`turn ${callCount}`);
    };

    const agent = new Agent({
      workspace: ws,
      queryFn: multiQuery,
      fetchFn,
      gitFn: fakeGit(" M f.ts"),
      edgeUrl: "http://edge:9090",
      edgeToken: "test-jwt",
      env: {
        BULLER_PUSH_CHANGES: "1",
        BULLER_PUSH_REPO: "owner/repo",
        BULLER_JOB_ID: "1",
      },
    });

    await agent.handleMessage("first");
    await agent.handleMessage("second");

    const pushCalls = mcpCalls.filter((c) => c.toolName === "github__push_files");
    assert.equal(pushCalls.length, 1, "push_files called exactly once across two messages");
  });
});

// ---------------------------------------------------------------------------
// Pure-function helpers
// ---------------------------------------------------------------------------

describe("isTruthy", () => {
  it("returns true for '1', 'true', 'yes', 'on' (any case)", () => {
    for (const v of ["1", "true", "TRUE", "True", "yes", "YES", "on", "ON"]) {
      assert.ok(isTruthy(v), `expected ${v} to be truthy`);
    }
  });

  it("returns false for '0', 'false', empty, undefined", () => {
    for (const v of ["0", "false", "", "no", undefined] as (string | undefined)[]) {
      assert.ok(!isTruthy(v), `expected ${String(v)} to be falsy`);
    }
  });
});

describe("parseGitRemoteURL", () => {
  it("parses https URLs", () => {
    assert.deepEqual(
      parseGitRemoteURL("https://github.com/owner/repo.git"),
      { owner: "owner", repo: "repo" },
    );
    assert.deepEqual(
      parseGitRemoteURL("https://github.com/owner/repo"),
      { owner: "owner", repo: "repo" },
    );
  });

  it("parses git@ URLs", () => {
    assert.deepEqual(
      parseGitRemoteURL("git@github.com:owner/repo.git"),
      { owner: "owner", repo: "repo" },
    );
  });

  it("returns null for unrecognised formats", () => {
    assert.equal(parseGitRemoteURL("not-a-url"), null);
    assert.equal(parseGitRemoteURL("https://github.com"), null);
  });
});

describe("decodeJwtClaims", () => {
  it("decodes a valid JWT payload", () => {
    // Build a minimal JWT: header.payload.sig (sig ignored)
    const payload = Buffer.from(JSON.stringify({ job_id: 99, sub: "runner" })).toString("base64url");
    const token = `eyJ.${payload}.sig`;
    const claims = decodeJwtClaims(token);
    assert.equal(claims.job_id, 99);
  });

  it("returns {} for a malformed token", () => {
    assert.deepEqual(decodeJwtClaims("not.a.jwt.at.all"), {});
    assert.deepEqual(decodeJwtClaims(""), {});
  });
});
