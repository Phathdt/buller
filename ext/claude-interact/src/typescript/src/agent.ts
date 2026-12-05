import Anthropic from "@anthropic-ai/sdk";
import { createAgentTools, type ToolCall } from "./tools";

export const DEFAULT_MODEL = "claude-opus-5-5";
export const DEFAULT_MAX_TOKENS = 16000;
export const DEFAULT_MAX_ITERATIONS = 10;
export const DEFAULT_WORKSPACE = "/workspace";

/** Minimal surface of the SDK client the agent needs; lets tests inject a fake. */
export interface AgentToolRunner {
  runUntilDone(): Promise<Anthropic.Beta.Messages.BetaMessage>;
  /** The full message list the SDK runner accumulated, when it exposes one. */
  params?: { messages?: Anthropic.Beta.Messages.BetaMessageParam[] };
}

export interface AgentClient {
  beta: {
    messages: {
      toolRunner(params: Anthropic.Beta.Messages.BetaToolRunnerParams): AgentToolRunner;
    };
  };
}

export interface AgentOptions {
  client?: AgentClient;
  model?: string;
  maxTokens?: number;
  maxIterations?: number;
  workspace?: string;
}

export interface AgentResponse {
  response: string;
  tool_calls: ToolCall[];
  stop_reason: string;
}

/**
 * One agent = one conversation. The in-memory history is appended after each
 * successful turn, so container lifetime is conversation lifetime.
 */
export class Agent {
  private readonly client: AgentClient;
  private readonly model: string;
  private readonly maxTokens: number;
  private readonly maxIterations: number;
  private readonly workspace: string;
  private conversation: Anthropic.Beta.Messages.BetaMessageParam[] = [];

  constructor(options: AgentOptions = {}) {
    this.client = options.client ?? new Anthropic();
    this.model = options.model ?? DEFAULT_MODEL;
    this.maxTokens = options.maxTokens ?? DEFAULT_MAX_TOKENS;
    this.maxIterations = options.maxIterations ?? DEFAULT_MAX_ITERATIONS;
    this.workspace = options.workspace ?? DEFAULT_WORKSPACE;
  }

  get history(): readonly Anthropic.Beta.Messages.BetaMessageParam[] {
    return this.conversation;
  }

  async handleMessage(message: string): Promise<AgentResponse> {
    const toolCalls: ToolCall[] = [];
    const tools = createAgentTools({
      workspace: this.workspace,
      onToolCall: (call) => toolCalls.push(call),
    });

    const messages: Anthropic.Beta.Messages.BetaMessageParam[] = [
      ...this.conversation,
      { role: "user", content: message },
    ];

    const runner = this.client.beta.messages.toolRunner({
      model: this.model,
      max_tokens: this.maxTokens,
      max_iterations: this.maxIterations,
      tools,
      messages,
    });

    const finalMessage = await runner.runUntilDone();

    // Commit the turn only after it succeeded, so a failed request does not
    // leave a dangling user message in the history. Prefer the runner's own
    // list: it holds the whole turn (assistant tool calls and tool results),
    // which keeps the replayed history append-only for the next request.
    this.conversation = runner.params?.messages
      ? [...runner.params.messages]
      : [...messages, { role: "assistant", content: finalMessage.content }];

    const response = finalMessage.content
      .filter((block) => block.type === "text")
      .map((block) => block.text)
      .join("");

    return {
      response,
      tool_calls: toolCalls,
      stop_reason: finalMessage.stop_reason ?? "unknown",
    };
  }
}
