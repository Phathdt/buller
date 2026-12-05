package main

import (
	"fmt"
	"os"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/phathdt/buller/claude-interact-agent/internal/server"
	"github.com/phathdt/buller/claude-interact-agent/internal/tools"
)

const (
	defaultPort   = "8080"
	workspaceDir  = "/workspace"
	maxTokens     = 4096
	maxIterations = 10
	defaultAgent  = anthropic.ModelClaudeOpus5_5
)

func main() {
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		fmt.Fprintln(os.Stderr, "ANTHROPIC_API_KEY is required")
		os.Exit(1)
	}

	executor := tools.NewExecutor(workspaceDir, os.Stdout)
	agentTools, err := executor.Tools()
	if err != nil {
		fmt.Fprintf(os.Stderr, "build tools: %v\n", err)
		os.Exit(1)
	}

	runner := &server.AnthropicRunner{
		Client:        anthropic.NewClient(option.WithAPIKey(apiKey)),
		Tools:         agentTools,
		Model:         defaultAgent,
		MaxTokens:     maxTokens,
		MaxIterations: maxIterations,
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	fmt.Printf("agent listening on :%s\n", port)
	if err := server.NewAgent(runner).App().Listen(":" + port); err != nil {
		fmt.Fprintf(os.Stderr, "listen: %v\n", err)
		os.Exit(1)
	}
}
