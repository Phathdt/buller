import assert from "node:assert/strict";
import { promises as fs } from "node:fs";
import os from "node:os";
import path from "node:path";
import { after, before, describe, it } from "node:test";
import { createAgentTools, resolveWorkspacePath, type ToolEvent } from "./tools";

describe("workspace tools", () => {
  let workspace: string;

  before(async () => {
    workspace = await fs.mkdtemp(path.join(os.tmpdir(), "buller-agent-"));
  });

  after(async () => {
    await fs.rm(workspace, { recursive: true, force: true });
  });

  function tool(name: string, events: ToolEvent[] = []) {
    const tools = createAgentTools({
      workspace,
      onEvent: (event) => events.push(event),
    });
    const found = tools.find((entry) => entry.name === name);
    assert.ok(found, `tool ${name} is registered`);
    return found;
  }

  it("registers read_file, write_file and list_files", () => {
    const names = createAgentTools({ workspace }).map((entry) => entry.name);
    assert.deepEqual(names.sort(), ["list_files", "read_file", "write_file"]);
  });

  it("write_file creates parent directories, writes content and emits file_created", async () => {
    const events: ToolEvent[] = [];
    const result = await tool("write_file", events).run({
      path: "plans/PRD.md",
      content: "# PRD",
    });

    assert.equal(result, "Successfully wrote plans/PRD.md");
    assert.equal(await fs.readFile(path.join(workspace, "plans/PRD.md"), "utf8"), "# PRD");
    assert.deepEqual(events, [{ type: "file_created", path: "plans/PRD.md" }]);
  });

  it("write_file logs an EVENT line to stdout by default", async () => {
    const lines: string[] = [];
    const original = console.log;
    console.log = (...args: unknown[]) => {
      lines.push(args.map(String).join(" "));
    };
    try {
      const tools = createAgentTools({ workspace });
      const writeFile = tools.find((entry) => entry.name === "write_file");
      assert.ok(writeFile);
      await writeFile.run({ path: "notes.txt", content: "hello" });
    } finally {
      console.log = original;
    }

    assert.deepEqual(lines, ['EVENT: {"type":"file_created","path":"notes.txt"}']);
  });

  it("read_file returns file content", async () => {
    const result = await tool("read_file").run({ path: "plans/PRD.md" });
    assert.equal(result, "# PRD");
  });

  it("list_files lists directories with a trailing slash", async () => {
    const result = await tool("list_files").run({});
    assert.equal(result, "notes.txt\nplans/");
  });

  it("rejects paths that escape the workspace", async () => {
    await assert.rejects(
      tool("read_file").run({ path: "../../etc/passwd" }),
      /path escapes the workspace/,
    );
    await assert.rejects(
      tool("write_file").run({ path: "/etc/passwd", content: "nope" }),
      /path escapes the workspace/,
    );
  });

  it("resolveWorkspacePath keeps paths inside the root", () => {
    assert.equal(resolveWorkspacePath(workspace, "a/b.txt"), path.join(workspace, "a/b.txt"));
  });

  it("rejects non-string tool inputs", async () => {
    await assert.rejects(tool("read_file").run({ path: 42 }), /missing string parameter: path/);
  });
});
