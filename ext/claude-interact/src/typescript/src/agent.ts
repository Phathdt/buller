import path from "node:path";
import {
  query,
  type Options,
  type SDKMessage,
  type SDKResultMessage,
} from "@anthropic-ai/claude-agent-sdk";

export const DEFAULT_MODEL = "claude-opus-5-5";
export const DEFAULT_MAX_TURNS = 10;
export const DEFAULT_WORKSPACE = "/workspace";

export interface ToolCall {
  name: string;
  input: Record<string, unknown>;
}

export interface ToolEvent {
  type: "file_created";
  path: string;
}

/** Injectable for tests; defaults to the Agent SDK's query(). */
export type QueryFn = (params: { prompt: string; options: Options }) => AsyncIterable<SDKMessage>;

export interface AgentOptions {
  workspace?: string;
  model?: string;
  maxTurns?: number;
  queryFn?: QueryFn;
  onEvent?: (event: ToolEvent) => void;
  /** Edge gateway URL for MCP tool access, e.g. http://edge:9090 */
  edgeUrl?: string;
  /** Bearer token for the Edge MCP endpoint (EDGE_JWT from the runner) */
  edgeToken?: string;
}

export interface AgentResponse {
  response: string;
  tool_calls: ToolCall[];
  stop_reason: string;
  session_id: string;
}

/** A turn that completed but reported an error result (max turns, API error, ...). */
export class AgentResultError extends Error {
  constructor(
    message: string,
    readonly subtype: string,
    readonly errors: string[],
    readonly sessionId?: string,
  ) {
    super(message);
    this.name = "AgentResultError";
  }
}

/**
 * One agent = one conversation. The Agent SDK persists the session; each turn
 * resumes it by id, so the service keeps no message history of its own.
 */
export class Agent {
  private readonly workspace: string;
  private readonly model: string;
  private readonly maxTurns: number;
  private readonly queryFn: QueryFn;
  private readonly onEvent: (event: ToolEvent) => void;
  private readonly edgeUrl?: string;
  private readonly edgeToken?: string;
  private sessionId?: string;

  constructor(options: AgentOptions = {}) {
    this.workspace = options.workspace ?? DEFAULT_WORKSPACE;
    this.model = options.model ?? DEFAULT_MODEL;
    this.maxTurns = options.maxTurns ?? DEFAULT_MAX_TURNS;
    this.queryFn = options.queryFn ?? query;
    this.onEvent =
      options.onEvent ?? ((event) => console.log(`EVENT: ${JSON.stringify(event)}`));
    this.edgeUrl = options.edgeUrl;
    this.edgeToken = options.edgeToken;
  }

  get session(): string | undefined {
    return this.sessionId;
  }

  async handleMessage(message: string): Promise<AgentResponse> {
    const toolCalls: ToolCall[] = [];
    const options: Options = {
      cwd: this.workspace,
      model: this.model,
      maxTurns: this.maxTurns,
      // Headless CI: the agent runs unattended, so file edits and commands
      // must not wait for an interactive approval prompt.
      permissionMode: "bypassPermissions",
      allowDangerouslySkipPermissions: true,
      systemPrompt: { type: "preset", preset: "claude_code" },
      // Do not load user/project/local settings or hooks: in a CI container the
      // agent should behave deterministically and not execute repo-defined hooks.
      settingSources: [],
      ...(this.sessionId ? { resume: this.sessionId } : {}),
      ...(this.buildMcpServers()),
    };

    let result: SDKResultMessage | undefined;

    for await (const event of this.queryFn({ prompt: message, options })) {
      if ("session_id" in event && typeof event.session_id === "string") {
        this.sessionId = event.session_id;
      }

      if (event.type === "assistant") {
        for (const block of event.message.content) {
          if (block.type !== "tool_use") continue;

          const input = (block.input ?? {}) as Record<string, unknown>;
          toolCalls.push({ name: block.name, input });

          // Emit a structured event for file creation so the worker can upload
          // the artifact.
          if (block.name === "Write") {
            this.emitFileCreated(input.file_path);
          }
        }
      } else if (event.type === "result") {
        result = event;
      }
    }

    if (!result) {
      throw new Error("agent stream ended without a result message");
    }

    if (result.subtype !== "success" || result.is_error) {
      const errors =
        result.subtype === "success" ? [result.result] : result.errors;
      throw new AgentResultError(
        errors.filter(Boolean).join("; ") || result.subtype,
        result.subtype,
        errors,
        result.session_id,
      );
    }

    return {
      response: result.result,
      tool_calls: toolCalls,
      stop_reason: result.stop_reason ?? result.subtype,
      session_id: result.session_id,
    };
  }

  /**
   * Builds the mcpServers option when Edge gateway credentials are available.
   * Returns an empty object when edgeUrl or edgeToken is missing so the SDK
   * behaves exactly as before — no MCP servers configured.
   *
   * Tool names from the edge server will appear as mcp__edge__github__<tool>
   * in tool_calls, e.g. mcp__edge__github__create_pull_request.
   */
  private buildMcpServers(): Pick<Options, "mcpServers"> {
    if (!this.edgeUrl || !this.edgeToken) return {};
    return {
      mcpServers: {
        edge: {
          type: "http" as const,
          url: `${this.edgeUrl}/mcp`,
          headers: { Authorization: `Bearer ${this.edgeToken}` },
        },
      },
    };
  }

  private emitFileCreated(filePath: unknown): void {
    if (typeof filePath !== "string" || filePath === "") return;

    const root = path.resolve(this.workspace);
    const absolute = path.isAbsolute(filePath) ? filePath : path.resolve(root, filePath);
    const relative = path.relative(root, absolute);
    const eventPath =
      relative !== "" && !relative.startsWith("..") && !path.isAbsolute(relative)
        ? relative.split(path.sep).join("/")
        : filePath;

    this.onEvent({ type: "file_created", path: eventPath });
  }
}

