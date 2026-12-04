package commands

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// ParseEnvFile parses the content of GITHUB_OUTPUT, GITHUB_ENV, or
// GITHUB_STATE files. It supports two formats:
//
//	KEY=VALUE
//	KEY<<DELIMITER\nvalue lines\nDELIMITER
//
// Malformed lines are skipped so a badly-written action cannot fail the job.
func ParseEnvFile(content string) map[string]string {
	result := make(map[string]string)

	lines := strings.Split(content, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if line == "" {
			continue
		}

		if key, delim, ok := parseHeredocStart(line); ok {
			var value []string
			i++
			for ; i < len(lines); i++ {
				body := strings.TrimSuffix(lines[i], "\r")
				if body == delim {
					result[key] = strings.Join(value, "\n")
					break
				}
				value = append(value, body)
			}
			// Unterminated heredoc: keep collected value, skip rest.
			if i >= len(lines) {
				result[key] = strings.Join(value, "\n")
			}
			continue
		}

		if m := kvLineRe.FindStringSubmatch(line); m != nil {
			result[m[1]] = m[2]
		}
		// Other lines are ignored.
	}
	return result
}

var kvLineRe = regexp.MustCompile(`^(\w[\w.]*?)=(.*)$`)

var heredocStartRe = regexp.MustCompile(`^(\w[\w.]*)<<(.+)$`)

func parseHeredocStart(line string) (key, delim string, ok bool) {
	m := heredocStartRe.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// ParsePathFile parses the content of a GITHUB_PATH file: one path per line,
// blank lines ignored.
func ParsePathFile(content string) []string {
	var paths []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(strings.TrimSpace(line), "\r")
		if line == "" {
			continue
		}
		paths = append(paths, line)
	}
	return paths
}

// MaskingWriter wraps an io.Writer and replaces masked values before writing.
type MaskingWriter struct {
	underlying io.Writer
	masks      []string
	mu         sync.RWMutex
}

// NewMaskingWriter creates a writer that redacts registered mask values.
func NewMaskingWriter(w io.Writer) *MaskingWriter {
	return &MaskingWriter{underlying: w}
}

// AddMask registers a value to be replaced with "***" in future writes.
func (m *MaskingWriter) AddMask(value string) {
	if value == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, existing := range m.masks {
		if existing == value {
			return
		}
	}
	m.masks = append(m.masks, value)
}

// Write applies all masks to p, then writes the result.
// Each mask value may itself span multiple lines; every line of the masked
// value is applied individually, like GitHub Actions does.
func (m *MaskingWriter) Write(p []byte) (n int, err error) {
	m.mu.RLock()
	masks := make([]string, len(m.masks))
	copy(masks, m.masks)
	m.mu.RUnlock()

	s := string(p)
	for _, mask := range masks {
		segments := strings.Split(mask, "\n")
		for _, seg := range segments {
			if seg != "" {
				s = strings.ReplaceAll(s, seg, "***")
			}
		}
	}
	return m.underlying.Write([]byte(s))
}

// fileCommandNames lists the env vars backed by per-step command files, in a
// stable order, paired with their file name inside the command directory.
var fileCommandNames = []struct {
	env  string
	file string
}{
	{"GITHUB_OUTPUT", "output"},
	{"GITHUB_ENV", "env"},
	{"GITHUB_PATH", "path"},
	{"GITHUB_STATE", "state"},
	{"GITHUB_STEP_SUMMARY", "summary.md"},
}

// SetupFileCommandPaths creates the file command files for a step and
// returns a map of env var names to their file paths (host paths).
// fileCmdsDir should be unique per step (e.g. /tmp/prowfish-job-{id}/step-{n}/).
func SetupFileCommandPaths(fileCmdsDir string) (map[string]string, error) {
	if err := os.MkdirAll(fileCmdsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create file commands dir: %w", err)
	}

	paths := make(map[string]string, len(fileCommandNames))
	for _, fc := range fileCommandNames {
		p := filepath.Join(fileCmdsDir, fc.file)
		f, err := os.OpenFile(p, os.O_RDONLY|os.O_CREATE, 0o644)
		if err != nil {
			return nil, fmt.Errorf("create %s file: %w", fc.env, err)
		}
		f.Close()
		paths[fc.env] = p
	}
	return paths, nil
}

// FileCommandResults holds the parsed contents of the per-step command files.
type FileCommandResults struct {
	Outputs map[string]string
	Env     map[string]string
	Paths   []string
	State   map[string]string
}

// ReadFileCommandResults reads all file command files after a step completes.
// Missing files are treated as empty; parse errors are not possible because
// the parsers tolerate malformed content.
func ReadFileCommandResults(fileCmdsDir string) (*FileCommandResults, error) {
	results := &FileCommandResults{
		Outputs: map[string]string{},
		Env:     map[string]string{},
		State:   map[string]string{},
	}

	for _, fc := range fileCommandNames {
		p := filepath.Join(fileCmdsDir, fc.file)
		data, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read %s file: %w", fc.env, err)
		}
		content := string(data)
		switch fc.env {
		case "GITHUB_OUTPUT":
			results.Outputs = ParseEnvFile(content)
		case "GITHUB_ENV":
			results.Env = ParseEnvFile(content)
		case "GITHUB_PATH":
			results.Paths = ParsePathFile(content)
		case "GITHUB_STATE":
			results.State = ParseEnvFile(content)
		case "GITHUB_STEP_SUMMARY":
			// Summary is markdown for humans; nothing to parse.
		}
	}
	return results, nil
}
