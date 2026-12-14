import { spawnSync } from "node:child_process";
import { readFile, stat } from "node:fs/promises";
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

/** Per-file content cap for the publish flow (1 MiB), matching the runner. */
const MAX_PUBLISHABLE_FILE_BYTES = 1 << 20;

// Publish env contract, mirroring internal/runner/publish on the Go side.
const PUSH_CHANGES_ENV = "BULLER_PUSH_CHANGES";
const PUSH_REPO_ENV = "BULLER_PUSH_REPO";
const PUSH_BRANCH_ENV = "BULLER_PUSH_BRANCH";
const PUSH_BASE_ENV = "BULLER_PUSH_BASE";
const PR_TITLE_ENV = "BULLER_PR_TITLE";
const PUSH_MESSAGE_ENV = "BULLER_PUSH_MESSAGE";
const JOB_ID_ENV = "BULLER_JOB_ID";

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

/** Injectable for tests; defaults to the global fetch(). */
export type FetchFn = typeof fetch;

/**
 * Injectable git runner: executes `git <args>` in the workspace and returns
 * trimmed stdout, or null when the command fails. Defaults to spawnSync("git").
 */
export type GitFn = (args: string[]) => string | null;

export interface AgentOptions {
  workspace?: string;
  model?: string;
  maxTurns?: number;
  queryFn?: QueryFn;
  fetchFn?: FetchFn;
  gitFn?: GitFn;
  onEvent?: (event: ToolEvent) => void;
  /** Edge gateway URL for MCP tool access, e.g. http://edge:9090 */
  edgeUrl?: string;
  /** Bearer token for the Edge MCP endpoint (EDGE_JWT from the runner) */
  edgeToken?: string;
  /** Override process.env reads for testing. */
  env?: Record<string, string | undefined>;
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

/** Summary of one container-side publish run. */
export interface PublishResult {
  pushedFiles: number;
  prCreated: boolean;
  notes: string[];
}

/**
 * Returns true when the value is a truthy flag: "1", "true", "yes", or "on"
 * (case-insensitive), matching the Go publish package.
 */
export function isTruthy(v: string | undefined): boolean {
  switch ((v ?? "").trim().toLowerCase()) {
    case "1":
    case "true":
    case "yes":
    case "on":
      return true;
    default:
      return false;
  }
}

/**
 * Extracts owner/repo from common git remote URL forms:
 * - https://github.com/owner/repo[.git]
 * - git@github.com:owner/repo[.git]
 * Returns null when the URL cannot be parsed.
 */
export function parseGitRemoteURL(remote: string): { owner: string; repo: string } | null {
  let s = remote.trim().replace(/\.git$/, "");
  if (s.startsWith("https://") || s.startsWith("http://")) {
    const idx = s.indexOf("://");
    s = s.slice(idx + 3);
    // drop credentials and host
    const slash = s.indexOf("/");
    if (slash < 0) return null;
    s = s.slice(slash + 1);
  } else if (s.startsWith("git@")) {
    const colon = s.indexOf(":");
    if (colon < 0) return null;
    s = s.slice(colon + 1);
  } else if (s.startsWith("ssh://")) {
    s = s.slice("ssh://".length);
    const slash = s.indexOf("/");
    if (slash < 0) return null;
    s = s.slice(slash + 1);
  }
  const parts = s.split("/");
  if (parts.length < 2 || !parts[0] || !parts[1]) return null;
  return { owner: parts[0], repo: parts[1] };
}

/**
 * Decodes the payload claims from a JWT without verifying the signature.
 * Returns an empty object on any parse failure.
 */
export function decodeJwtClaims(token: string): Record<string, unknown> {
  const parts = token.split(".");
  if (parts.length !== 3) return {};
  try {
    const payload = Buffer.from(parts[1], "base64url").toString("utf8");
    return JSON.parse(payload) as Record<string, unknown>;
  } catch {
    return {};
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
  private readonly fetchFn: FetchFn;
  private readonly gitFn: GitFn;
  private readonly onEvent: (event: ToolEvent) => void;
  private readonly edgeUrl?: string;
  private readonly edgeToken?: string;
  private readonly env: Record<string, string | undefined>;
  private sessionId?: string;
  /** Ensures the publish flow runs at most once per agent process. */
  private publishAttempted = false;

  constructor(options: AgentOptions = {}) {
    this.workspace = options.workspace ?? DEFAULT_WORKSPACE;
    this.model = options.model ?? DEFAULT_MODEL;
    this.maxTurns = options.maxTurns ?? DEFAULT_MAX_TURNS;
    this.queryFn = options.queryFn ?? query;
    this.fetchFn = options.fetchFn ?? fetch;
    this.gitFn = options.gitFn ?? ((args) => runGit(this.workspace, args));
    this.onEvent =
      options.onEvent ?? ((event) => console.log(`EVENT: ${JSON.stringify(event)}`));
    this.edgeUrl = options.edgeUrl;
    this.edgeToken = options.edgeToken;
    this.env = options.env ?? process.env;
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

    // Run container-side publish once, after the main task completes, when
    // BULLER_PUSH_CHANGES is truthy. Failures are logged and do not propagate —
    // the job succeeded; publish is best-effort.
    if (isTruthy(this.env[PUSH_CHANGES_ENV]) && !this.publishAttempted) {
      this.publishAttempted = true;
      try {
        const publishResult = await this.runPublish();
        console.log(
          `[publish] pushed=${publishResult.pushedFiles} pr_created=${publishResult.prCreated}`,
          publishResult.notes.length > 0 ? publishResult.notes.join("; ") : "",
        );
      } catch (err) {
        console.error("[publish] unexpected error (job outcome unaffected):", err);
      }
    }

    return {
      response: result.result,
      tool_calls: toolCalls,
      stop_reason: result.stop_reason ?? result.subtype,
      session_id: result.session_id,
    };
  }

  /**
   * Runs the container-side publish flow: collect changed files from the
   * workspace, then call github__create_branch → github__push_files →
   * github__create_pull_request through the Edge MCP endpoint.
   *
   * All errors are caught and recorded in notes — they never fail the job.
   * Called only when BULLER_PUSH_CHANGES is truthy in the container env.
   */
  async runPublish(): Promise<PublishResult> {
    const result: PublishResult = { pushedFiles: 0, prCreated: false, notes: [] };

    if (!this.edgeUrl || !this.edgeToken) {
      result.notes.push("publish skipped: EDGE_URL or EDGE_JWT not set");
      return result;
    }

    // Resolve owner/repo.
    let owner: string;
    let repo: string;
    const repoEnv = this.env[PUSH_REPO_ENV];
    if (repoEnv) {
      const parsed = parseGitRemoteURL(repoEnv);
      if (!parsed) {
        result.notes.push(`publish skipped: could not parse BULLER_PUSH_REPO="${repoEnv}"`);
        return result;
      }
      owner = parsed.owner;
      repo = parsed.repo;
    } else {
      const remote = this.gitOutput(["remote", "get-url", "origin"]);
      if (remote === null) {
        result.notes.push("publish skipped: could not read git remote origin");
        return result;
      }
      const parsed = parseGitRemoteURL(remote);
      if (!parsed) {
        result.notes.push(`publish skipped: could not parse remote URL "${remote}"`);
        return result;
      }
      owner = parsed.owner;
      repo = parsed.repo;
    }

    // Resolve job ID for default branch/title/message names.
    const jobId = this.resolveJobId();

    // Branch
    const branch = this.env[PUSH_BRANCH_ENV] || `buller/job-${jobId}`;
    const baseBranch = this.env[PUSH_BASE_ENV] ?? "";
    const prTitle = this.env[PR_TITLE_ENV] || `Buller: automated changes from job ${jobId}`;
    const commitMessage =
      this.env[PUSH_MESSAGE_ENV] || `buller: automated changes from job ${jobId}`;
    const prBody = `Automated changes published by Buller runner for job ${jobId}.`;

    // Collect changed files from the workspace.
    const statusOut = this.gitOutput(["status", "--porcelain"]);
    if (statusOut === null) {
      result.notes.push("publish skipped: git status failed");
      return result;
    }
    if (statusOut === "") {
      result.notes.push("no changed files to publish");
      return result;
    }

    const changedPaths: string[] = [];
    const deletedPaths: string[] = [];
    for (const line of statusOut.split("\n")) {
      if (line.length < 4) continue;
      const status = line.slice(0, 2);
      let filePath = line.slice(3);
      // Rename: "R  old -> new" — take the new path
      const arrowIdx = filePath.indexOf(" -> ");
      if (arrowIdx >= 0) filePath = filePath.slice(arrowIdx + 4);
      filePath = filePath.replace(/^"(.*)"$/, "$1");
      if (!filePath) continue;
      if (status.includes("D")) {
        deletedPaths.push(filePath);
      } else {
        changedPaths.push(filePath);
      }
    }

    for (const d of deletedPaths) {
      result.notes.push(`deleted file not pushed: ${d}`);
    }
    if (changedPaths.length === 0) {
      result.notes.push("no changed files to publish");
      return result;
    }

    // Read file contents, skipping oversized or unreadable files.
    const files: Array<{ path: string; content: string }> = [];
    for (const rel of changedPaths) {
      const full = path.join(this.workspace, rel);
      let size: number;
      try {
        const info = await stat(full);
        size = info.size;
      } catch {
        result.notes.push(`unreadable file skipped: ${rel}`);
        continue;
      }
      if (size > MAX_PUBLISHABLE_FILE_BYTES) {
        result.notes.push(
          `file exceeds ${MAX_PUBLISHABLE_FILE_BYTES} bytes and was skipped: ${rel}`,
        );
        continue;
      }
      let content: string;
      try {
        content = await readFile(full, "utf8");
      } catch {
        result.notes.push(`unreadable file skipped: ${rel}`);
        continue;
      }
      files.push({ path: rel.split(path.sep).join("/"), content });
    }

    if (files.length === 0) {
      result.notes.push("no readable changed files to publish");
      return result;
    }

    // 1. Create branch (tolerate "already exists" responses).
    const branchArgs: Record<string, unknown> = { owner, repo, branch };
    if (baseBranch) branchArgs.from_branch = baseBranch;
    try {
      await this.callMcpTool("github__create_branch", branchArgs);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (isAlreadyExists(msg)) {
        result.notes.push(`branch already exists: ${branch}`);
      } else {
        result.notes.push(`create_branch failed (continuing): ${msg}`);
      }
    }

    // 2. Push files.
    try {
      await this.callMcpTool("github__push_files", {
        owner,
        repo,
        branch,
        files,
        message: commitMessage,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      result.notes.push(`push_files failed: ${msg}`);
      return result;
    }
    result.pushedFiles = files.length;

    // 3. Create pull request (tolerate "already exists" responses).
    const prArgs: Record<string, unknown> = { owner, repo, title: prTitle, head: branch, body: prBody };
    if (baseBranch) prArgs.base = baseBranch;
    try {
      await this.callMcpTool("github__create_pull_request", prArgs);
      result.prCreated = true;
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (isAlreadyExists(msg)) {
        result.notes.push(`pull request already exists for branch: ${branch}`);
      } else {
        result.notes.push(`create_pull_request failed: ${msg}`);
      }
    }

    return result;
  }

  /**
   * Posts a tools/call JSON-RPC request to the Edge MCP endpoint.
   * Uses the same edgeUrl/edgeToken already configured for the SDK's mcpServers,
   * so no separate HTTP client is needed.
   */
  private async callMcpTool(
    toolName: string,
    args: Record<string, unknown>,
  ): Promise<unknown> {
    const url = `${this.edgeUrl}/mcp`;
    const body = JSON.stringify({
      jsonrpc: "2.0",
      id: 1,
      method: "tools/call",
      params: { name: toolName, arguments: args },
    });

    let resp: Response;
    try {
      resp = await this.fetchFn(url, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: "application/json",
          Authorization: `Bearer ${this.edgeToken}`,
        },
        body,
      });
    } catch (err) {
      throw new Error(`mcp http: ${err instanceof Error ? err.message : String(err)}`);
    }

    if (resp.status < 200 || resp.status >= 300) {
      throw new Error(`mcp HTTP ${resp.status}`);
    }

    let rpc: { result?: unknown; error?: { code: number; message: string } };
    try {
      rpc = (await resp.json()) as typeof rpc;
    } catch (err) {
      throw new Error(`mcp decode response: ${err instanceof Error ? err.message : String(err)}`);
    }

    if (rpc.error) {
      throw new Error(`mcp RPC error ${rpc.error.code}: ${rpc.error.message}`);
    }
    return rpc.result;
  }

  /**
   * Resolves the job ID for use in default branch and PR name templates.
   * Checks BULLER_JOB_ID env var first, then falls back to the "job_id" or
   * "sub" claim decoded from EDGE_JWT without verifying the signature.
   */
  private resolveJobId(): string {
    const fromEnv = this.env[JOB_ID_ENV];
    if (fromEnv) return fromEnv;
    const token = this.edgeToken ?? this.env["EDGE_JWT"];
    if (token) {
      const claims = decodeJwtClaims(token);
      const jobId = claims.job_id ?? claims.sub;
      if (jobId !== undefined && jobId !== null) return String(jobId);
    }
    return "unknown";
  }

  /**
   * Runs a git command in the workspace and returns trimmed stdout, or null
   * on error.
   */
  private gitOutput(args: string[]): string | null {
    return this.gitFn(args);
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

function isAlreadyExists(msg: string): boolean {
  const m = msg.toLowerCase();
  return (
    m.includes("already exists") ||
    m.includes("already_exist") ||
    m.includes("reference already exists") ||
    m.includes("duplicate")
  );
}

/** Default git runner: executes git in dir and returns trimmed stdout or null. */
function runGit(dir: string, args: string[]): string | null {
  const result = spawnSync("git", args, {
    cwd: dir,
    env: { ...process.env, GIT_TERMINAL_PROMPT: "0" },
    encoding: "utf8",
  });
  if (result.error || result.status !== 0) return null;
  return (result.stdout as string).replace(/[\r\n]+$/, "");
}

