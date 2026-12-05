import { promises as fs } from "node:fs";
import path from "node:path";
import { betaTool } from "@anthropic-ai/sdk/helpers/beta/json-schema";

export interface ToolEvent {
  type: "file_created";
  path: string;
}

export interface ToolCall {
  name: string;
  input: Record<string, unknown>;
}

export interface ToolContext {
  /** Directory the agent may read from and write to. */
  workspace: string;
  /** Called for every tool invocation, before the tool runs. */
  onToolCall?: (call: ToolCall) => void;
  /** Called for structured events. Defaults to writing an EVENT line to stdout. */
  onEvent?: (event: ToolEvent) => void;
}

function emitEvent(ctx: ToolContext, event: ToolEvent): void {
  if (ctx.onEvent) {
    ctx.onEvent(event);
    return;
  }
  console.log(`EVENT: ${JSON.stringify(event)}`);
}

/**
 * Resolve a model-supplied path against the workspace root and reject anything
 * that escapes it (`..`, absolute paths, symlink-free lexical check).
 */
export function resolveWorkspacePath(workspace: string, target: string): string {
  const root = path.resolve(workspace);
  const resolved = path.resolve(root, target);
  const relative = path.relative(root, resolved);

  if (relative === ".." || relative.startsWith(`..${path.sep}`) || path.isAbsolute(relative)) {
    throw new Error(`path escapes the workspace: ${target}`);
  }
  return resolved;
}

function readString(input: unknown, key: string): string {
  const value = (input as Record<string, unknown> | null)?.[key];
  if (typeof value !== "string") {
    throw new Error(`missing string parameter: ${key}`);
  }
  return value;
}

function readToolCall(ctx: ToolContext, name: string, input: unknown): Record<string, unknown> {
  const args = (input ?? {}) as Record<string, unknown>;
  ctx.onToolCall?.({ name, input: args });
  return args;
}

export function createAgentTools(ctx: ToolContext) {
  const readFile = betaTool({
    name: "read_file",
    description:
      "Read a UTF-8 text file from the workspace. `path` is relative to the workspace root.",
    inputSchema: {
      type: "object",
      properties: {
        path: { type: "string", description: "File path relative to the workspace root" },
      },
      required: ["path"],
    },
    run: async (input) => {
      const args = readToolCall(ctx, "read_file", input);
      const target = resolveWorkspacePath(ctx.workspace, readString(args, "path"));
      return await fs.readFile(target, "utf8");
    },
  });

  const writeFile = betaTool({
    name: "write_file",
    description:
      "Write UTF-8 text to a file in the workspace, creating parent directories as needed. `path` is relative to the workspace root.",
    inputSchema: {
      type: "object",
      properties: {
        path: { type: "string", description: "File path relative to the workspace root" },
        content: { type: "string", description: "Text content to write" },
      },
      required: ["path", "content"],
    },
    run: async (input) => {
      const args = readToolCall(ctx, "write_file", input);
      const relativePath = readString(args, "path");
      const content = readString(args, "content");
      const target = resolveWorkspacePath(ctx.workspace, relativePath);

      await fs.mkdir(path.dirname(target), { recursive: true });
      await fs.writeFile(target, content, "utf8");

      const eventPath = path.relative(path.resolve(ctx.workspace), target).split(path.sep).join("/");
      emitEvent(ctx, { type: "file_created", path: eventPath });
      return `Successfully wrote ${eventPath}`;
    },
  });

  const listFiles = betaTool({
    name: "list_files",
    description:
      "List files and directories at a workspace path. `path` is relative to the workspace root and defaults to the root.",
    inputSchema: {
      type: "object",
      properties: {
        path: {
          type: "string",
          description: "Directory path relative to the workspace root (default: root)",
        },
      },
      required: [],
    },
    run: async (input) => {
      const args = readToolCall(ctx, "list_files", input);
      const relativePath = typeof args.path === "string" ? args.path : ".";
      const target = resolveWorkspacePath(ctx.workspace, relativePath);
      const entries = await fs.readdir(target, { withFileTypes: true });

      if (entries.length === 0) {
        return "(empty directory)";
      }
      return entries
        .sort((a, b) => a.name.localeCompare(b.name))
        .map((entry) => (entry.isDirectory() ? `${entry.name}/` : entry.name))
        .join("\n");
    },
  });

  return [readFile, writeFile, listFiles];
}
