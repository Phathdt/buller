package expr

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// callFunction dispatches a built-in function call with evaluated arguments.
func callFunction(name string, args []interface{}, ctx *EvalContext) (interface{}, error) {
	switch name {
	// ---- string functions ----
	case "contains":
		if len(args) != 2 {
			return nil, fmt.Errorf("contains() requires 2 arguments")
		}
		return strings.Contains(
			strings.ToLower(valueToString(args[0])),
			strings.ToLower(valueToString(args[1])),
		), nil

	case "startsWith":
		if len(args) != 2 {
			return nil, fmt.Errorf("startsWith() requires 2 arguments")
		}
		return strings.HasPrefix(
			strings.ToLower(valueToString(args[0])),
			strings.ToLower(valueToString(args[1])),
		), nil

	case "endsWith":
		if len(args) != 2 {
			return nil, fmt.Errorf("endsWith() requires 2 arguments")
		}
		return strings.HasSuffix(
			strings.ToLower(valueToString(args[0])),
			strings.ToLower(valueToString(args[1])),
		), nil

	case "format":
		if len(args) < 1 {
			return nil, fmt.Errorf("format() requires at least 1 argument")
		}
		return formatString(valueToString(args[0]), args[1:]), nil

	case "join":
		if len(args) < 1 || len(args) > 2 {
			return nil, fmt.Errorf("join() requires 1 or 2 arguments")
		}
		sep := ","
		if len(args) == 2 {
			sep = valueToString(args[1])
		}
		return joinValue(args[0], sep), nil

	// ---- encode / decode ----
	case "toJSON":
		if len(args) != 1 {
			return nil, fmt.Errorf("toJSON() requires 1 argument")
		}
		b, err := json.Marshal(args[0])
		if err != nil {
			return nil, fmt.Errorf("toJSON: %w", err)
		}
		return string(b), nil

	case "fromJSON":
		if len(args) != 1 {
			return nil, fmt.Errorf("fromJSON() requires 1 argument")
		}
		var out interface{}
		if err := json.Unmarshal([]byte(valueToString(args[0])), &out); err != nil {
			return nil, fmt.Errorf("fromJSON: %w", err)
		}
		return out, nil

	case "toBase64":
		if len(args) != 1 {
			return nil, fmt.Errorf("toBase64() requires 1 argument")
		}
		return base64.StdEncoding.EncodeToString([]byte(valueToString(args[0]))), nil

	case "fromBase64":
		if len(args) != 1 {
			return nil, fmt.Errorf("fromBase64() requires 1 argument")
		}
		b, err := base64.StdEncoding.DecodeString(valueToString(args[0]))
		if err != nil {
			return nil, fmt.Errorf("fromBase64: %w", err)
		}
		return string(b), nil

	// ---- status functions ----
	case "success":
		if len(args) != 0 {
			return nil, fmt.Errorf("success() takes no arguments")
		}
		if ctx == nil {
			return true, nil
		}
		return ctx.JobStatus != "failure" && ctx.JobStatus != "cancelled", nil

	case "failure":
		if len(args) != 0 {
			return nil, fmt.Errorf("failure() takes no arguments")
		}
		if ctx == nil {
			return false, nil
		}
		return ctx.JobStatus == "failure", nil

	case "always":
		if len(args) != 0 {
			return nil, fmt.Errorf("always() takes no arguments")
		}
		return true, nil

	case "cancelled":
		if len(args) != 0 {
			return nil, fmt.Errorf("cancelled() takes no arguments")
		}
		if ctx == nil {
			return false, nil
		}
		return ctx.JobStatus == "cancelled", nil

	// ---- hash stub ----
	case "hashFiles":
		// Stub: returns empty string. A real implementation would hash the
		// matched files, but file I/O at expression-evaluation time is out of
		// scope for the current phase.
		return "", nil

	default:
		return nil, fmt.Errorf("unknown function %q", name)
	}
}

// formatString replaces {0}, {1}, ... in s with the corresponding args.
var formatPlaceholder = regexp.MustCompile(`\{(\d+)\}`)

func formatString(s string, args []interface{}) string {
	return formatPlaceholder.ReplaceAllStringFunc(s, func(m string) string {
		inner := m[1 : len(m)-1] // strip { }
		idx := 0
		for _, ch := range inner {
			idx = idx*10 + int(ch-'0')
		}
		if idx < len(args) {
			return valueToString(args[idx])
		}
		return m // leave unresolved placeholder intact
	})
}

// joinValue converts v to a comma-separated string. If v is a slice, each
// element is converted individually; otherwise v is stringified directly.
func joinValue(v interface{}, sep string) string {
	switch t := v.(type) {
	case []interface{}:
		parts := make([]string, len(t))
		for i, el := range t {
			parts[i] = valueToString(el)
		}
		return strings.Join(parts, sep)
	default:
		return valueToString(v)
	}
}
