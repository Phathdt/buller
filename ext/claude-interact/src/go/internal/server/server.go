// Package server hosts the HTTP API that drives a single Claude conversation.
package server

import (
	"context"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/gofiber/fiber/v3"
)

// Runner advances a conversation by one turn.
type Runner interface {
	Run(ctx context.Context, conversation []anthropic.BetaMessageParam) (*anthropic.BetaMessage, error)
}

// AnthropicRunner runs one conversation turn through the SDK tool runner.
type AnthropicRunner struct {
	Client        anthropic.Client
	Tools         []anthropic.BetaTool
	Model         anthropic.Model
	MaxTokens     int64
	MaxIterations int
}

// Run sends the conversation to Claude and executes tools until the model
// stops asking for more.
func (r *AnthropicRunner) Run(ctx context.Context, conversation []anthropic.BetaMessageParam) (*anthropic.BetaMessage, error) {
	runner := r.Client.Beta.Messages.NewToolRunner(r.Tools, anthropic.BetaToolRunnerParams{
		BetaMessageNewParams: anthropic.BetaMessageNewParams{
			Model:     r.Model,
			MaxTokens: r.MaxTokens,
			Messages:  conversation,
		},
		MaxIterations: r.MaxIterations,
	})

	return runner.RunToCompletion(ctx)
}

// Agent keeps the in-memory conversation for the lifetime of the container.
type Agent struct {
	mu           sync.Mutex
	conversation []anthropic.BetaMessageParam
	runner       Runner
}

// NewAgent creates an agent backed by runner.
func NewAgent(runner Runner) *Agent {
	return &Agent{runner: runner}
}

// App builds the Fiber application with the agent routes.
func (a *Agent) App() *fiber.App {
	app := fiber.New()

	app.Get("/health", a.handleHealth)
	app.Post("/message", a.handleMessage)

	return app
}

type messageRequest struct {
	Message string `json:"message"`
}

type messageResponse struct {
	Response string `json:"response"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func (a *Agent) handleHealth(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"status": "ok"})
}

func (a *Agent) handleMessage(c fiber.Ctx) error {
	var req messageRequest
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(errorResponse{Error: "invalid request body"})
	}
	if strings.TrimSpace(req.Message) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(errorResponse{Error: "message is required"})
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	next := make([]anthropic.BetaMessageParam, len(a.conversation), len(a.conversation)+2)
	copy(next, a.conversation)
	next = append(next, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(req.Message)))

	result, err := a.runner.Run(context.Background(), next)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(errorResponse{Error: err.Error()})
	}

	a.conversation = append(next, result.ToParam())

	return c.JSON(messageResponse{Response: responseText(result)})
}

func responseText(message *anthropic.BetaMessage) string {
	parts := make([]string, 0, len(message.Content))
	for _, block := range message.Content {
		if block.Type != "text" {
			continue
		}
		if text := block.AsText().Text; text != "" {
			parts = append(parts, text)
		}
	}

	return strings.Join(parts, "")
}
