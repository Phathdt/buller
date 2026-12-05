// Package tools exposes the file workspace as Claude tools.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/toolrunner"
)

// Executor runs the read_file, write_file and list_files tools against a
// single workspace directory.
type Executor struct {
	workspace string
	out       io.Writer
}

// NewExecutor creates an Executor rooted at workspace. Events are written to
// out, normally os.Stdout.
func NewExecutor(workspace string, out io.Writer) *Executor {
	return &Executor{workspace: workspace, out: out}
}

type readFileInput struct {
	Path string `json:"path" jsonschema:"required,description=Path of the file to read, relative to the workspace"`
}

type writeFileInput struct {
	Path    string `json:"path" jsonschema:"required,description=Path of the file to write, relative to the workspace"`
	Content string `json:"content" jsonschema:"required,description=Content to write to the file"`
}

type listFilesInput struct {
	Path string `json:"path" jsonschema:"required,description=Directory to list, relative to the workspace"`
}

// Tools builds the tool set handed to the SDK tool runner.
func (e *Executor) Tools() ([]anthropic.BetaTool, error) {
	readFile, err := toolrunner.NewBetaToolFromJSONSchema(
		"read_file",
		"Read the content of a file in the workspace",
		func(_ context.Context, in readFileInput) (anthropic.BetaToolResultBlockParamContentUnion, error) {
			full, err := e.resolve(in.Path)
			if err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}

			content, err := os.ReadFile(full)
			if err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}
			return textResult(string(content)), nil
		},
	)
	if err != nil {
		return nil, err
	}

	writeFile, err := toolrunner.NewBetaToolFromJSONSchema(
		"write_file",
		"Write content to a file in the workspace",
		func(_ context.Context, in writeFileInput) (anthropic.BetaToolResultBlockParamContentUnion, error) {
			full, err := e.resolve(in.Path)
			if err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}

			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}
			if err := os.WriteFile(full, []byte(in.Content), 0o644); err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}

			e.emitFileCreated(in.Path)
			return textResult(fmt.Sprintf("Successfully wrote %s", filepath.ToSlash(filepath.Clean(in.Path)))), nil
		},
	)
	if err != nil {
		return nil, err
	}

	listFiles, err := toolrunner.NewBetaToolFromJSONSchema(
		"list_files",
		"List the entries of a directory in the workspace",
		func(_ context.Context, in listFilesInput) (anthropic.BetaToolResultBlockParamContentUnion, error) {
			full, err := e.resolve(in.Path)
			if err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}

			entries, err := os.ReadDir(full)
			if err != nil {
				return anthropic.BetaToolResultBlockParamContentUnion{}, err
			}

			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			return textResult(strings.Join(names, "\n")), nil
		},
	)
	if err != nil {
		return nil, err
	}

	return []anthropic.BetaTool{readFile, writeFile, listFiles}, nil
}

// resolve turns a workspace-relative path into an absolute path and refuses
// anything that would escape the workspace.
func (e *Executor) resolve(path string) (string, error) {
	if path == "" {
		return "", errors.New("path must not be empty")
	}

	clean := filepath.Clean(path)
	if filepath.IsAbs(clean) {
		return "", fmt.Errorf("absolute path not allowed: %s", path)
	}

	full := filepath.Join(e.workspace, clean)
	rel, err := filepath.Rel(e.workspace, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes workspace: %s", path)
	}

	return full, nil
}

type fileCreatedEvent struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

func (e *Executor) emitFileCreated(path string) {
	payload, err := json.Marshal(fileCreatedEvent{
		Type: "file_created",
		Path: filepath.ToSlash(filepath.Clean(path)),
	})
	if err != nil {
		return
	}
	fmt.Fprintf(e.out, "EVENT: %s\n", payload)
}

func textResult(text string) anthropic.BetaToolResultBlockParamContentUnion {
	return anthropic.BetaToolResultBlockParamContentUnion{
		OfText: &anthropic.BetaTextBlockParam{Text: text},
	}
}
