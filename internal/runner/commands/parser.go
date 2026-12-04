package commands

import (
	"regexp"
	"strings"
	"sync"
)

// Command represents a workflow command parsed from step stdout.
type Command struct {
	Name    string
	Params  map[string]string
	Message string
}

var (
	// GitHub Actions format: ::name param1=value1,param2=value2::message
	ghCommandRe = regexp.MustCompile(`^::([^ :]+)( (.+))?::(.*)$`)
	// Azure DevOps legacy format: ##[name param1=value1;param2=value2]message
	azureCommandRe = regexp.MustCompile(`^##\[([^ \]]+)( ([^\]]+))?\](.*)$`)
)

// ParseCommandLine parses a single stdout line.
// Returns (cmd, true) if the line is a workflow command, (nil, false) otherwise.
// It supports the GitHub Actions format "::command params::message" and the
// Azure DevOps legacy format "##[command params]message".
func ParseCommandLine(line string) (*Command, bool) {
	if m := ghCommandRe.FindStringSubmatch(line); m != nil {
		cmd := &Command{
			Name:    m[1],
			Params:  parseParams(m[3], ","),
			Message: m[4],
		}
		return cmd, true
	}
	if m := azureCommandRe.FindStringSubmatch(line); m != nil {
		cmd := &Command{
			Name:    m[1],
			Params:  parseParams(m[3], ";"),
			Message: m[4],
		}
		return cmd, true
	}
	return nil, false
}

// parseParams splits a parameter string into name/value pairs.
// GitHub uses comma-separated pairs; the Azure format uses semicolons.
// Names and values are URL-decoded because GitHub Actions percent-encodes
// special characters inside parameters.
func parseParams(s, sep string) map[string]string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, sep)
	params := make(map[string]string, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		params[urlDecode(key)] = urlDecode(val)
	}
	return params
}

// urlDecode percent-decodes a string. On malformed input it returns the
// original string rather than failing, matching GitHub's tolerant behavior.
func urlDecode(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := unhex(s[i+1])
			lo, ok2 := unhex(s[i+2])
			if ok1 && ok2 {
				out = append(out, hi<<4|lo)
				i += 2
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// CommandHandler processes workflow commands emitted on step stdout and
// dispatches them to callbacks. It is safe for concurrent use.
type CommandHandler struct {
	mu        sync.Mutex
	stopToken string // when non-empty, commands are ignored until "::token::" is seen

	// OnOutput is called for set-output.
	OnOutput func(name, value string)
	// OnEnv is called for set-env.
	OnEnv func(name, value string)
	// OnState is called for save-state.
	OnState func(name, value string)
	// OnMask is called for add-mask.
	OnMask func(value string)
	// OnPath is called for add-path.
	OnPath func(path string)
	// OnLog is called for debug/warning/error/notice.
	OnLog func(level, message string)
}

// HandleLine processes one line of stdout output.
// It returns true if the line was a workflow command (and should not be
// logged as regular output), false otherwise.
func (h *CommandHandler) HandleLine(line string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	cmd, ok := ParseCommandLine(line)
	if !ok {
		return false
	}

	// While a stop token is active, only the resume token is honored.
	if h.stopToken != "" {
		if cmd.Name == h.stopToken {
			h.stopToken = ""
		}
		return true
	}

	switch cmd.Name {
	case "stop-commands":
		h.stopToken = cmd.Message
	case "set-output":
		if h.OnOutput != nil {
			h.OnOutput(cmd.Params["name"], cmd.Message)
		}
	case "set-env":
		if h.OnEnv != nil {
			h.OnEnv(cmd.Params["name"], cmd.Message)
		}
	case "save-state":
		if h.OnState != nil {
			h.OnState(cmd.Params["name"], cmd.Message)
		}
	case "add-mask":
		if h.OnMask != nil {
			h.OnMask(cmd.Message)
		}
	case "add-path":
		if h.OnPath != nil {
			h.OnPath(cmd.Message)
		}
	case "debug", "warning", "error", "notice":
		if h.OnLog != nil {
			h.OnLog(cmd.Name, cmd.Message)
		}
	default:
		// Unknown commands are consumed so they do not pollute logs.
	}
	return true
}
