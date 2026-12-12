package security

import (
	"fmt"
	"strings"
)

// suspiciousPatterns lists substrings that indicate path traversal or template
// injection attempts in tool call arguments. Only string values in the args
// map are checked — numeric and boolean values are not affected.
var suspiciousPatterns = []string{
	"../",
	`..\ `,
	"\x00",         // null byte
	"/etc/passwd",
	"/etc/shadow",
	"~/.ssh",
	"169.254.",       // link-local / metadata IP prefix
	"metadata.google",
	"{{",             // Go / Jinja template injection
	"}}",
	"${",             // shell / JavaScript template injection
	"<%",             // EL / JSP injection
}

// ArgValidator checks tool call argument maps for path traversal and injection
// patterns. Only string values are inspected; nested objects are recursed into
// but their keys are never coerced to strings.
type ArgValidator struct{}

// NewArgValidator returns a ready ArgValidator.
func NewArgValidator() *ArgValidator {
	return &ArgValidator{}
}

// Validate returns a non-nil error if any string value in args (recursively)
// contains a suspicious pattern. The error names the matched pattern so the
// caller can audit it without having to log the full argument value.
func (v *ArgValidator) Validate(args map[string]any) error {
	return validateMap(args)
}

func validateMap(m map[string]any) error {
	for k, val := range m {
		if err := validateValue(k, val); err != nil {
			return err
		}
	}
	return nil
}

func validateValue(key string, val any) error {
	switch v := val.(type) {
	case string:
		return checkString(key, v)
	case map[string]any:
		return validateMap(v)
	case []any:
		for i, elem := range v {
			if err := validateValue(fmt.Sprintf("%s[%d]", key, i), elem); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkString(key, s string) error {
	for _, pattern := range suspiciousPatterns {
		// Strip surrounding whitespace that was baked into the pattern string
		// (the backslash-space entry above is intentional for `..\ `).
		if strings.Contains(s, strings.TrimRight(pattern, " ")) {
			return fmt.Errorf("argvalidator: suspicious pattern %q detected in argument %q", strings.TrimRight(pattern, " "), key)
		}
	}
	return nil
}
