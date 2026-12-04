package masking

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
)

const (
	// MinSecretLength is the minimum length for maskable secrets.
	// 8 characters balances security (sufficient entropy) vs false positives
	// (avoids masking common words). Matches GitHub Actions behavior.
	MinSecretLength = 8

	// MaskToken is the replacement string for masked secrets
	MaskToken = "***"
)

// Redactor masks secrets in log output using exact substring matching
// and value encoders (Base64, JSON, URI).
// Thread-safe for concurrent registration and masking.
type Redactor struct {
	mu      sync.RWMutex
	secrets map[string]struct{} // Set of all secret values (original + encoded)
}

// NewRedactor creates a new empty redactor
func NewRedactor() *Redactor {
	return &Redactor{
		secrets: make(map[string]struct{}),
	}
}

// match represents a secret match position in input string
type match struct {
	start  int
	end    int
	secret string
}

// matchList implements sort.Interface for overlap merging
type matchList []match

func (m matchList) Len() int           { return len(m) }
func (m matchList) Less(i, j int) bool { return m[i].start < m[j].start }
func (m matchList) Swap(i, j int)      { m[i], m[j] = m[j], m[i] }

// AddSecret registers a secret value and its encoded variants for masking.
// Returns error if secret is too short (< MinSecretLength).
func (r *Redactor) AddSecret(secret string) error {
	if len(secret) < MinSecretLength {
		return fmt.Errorf("secret too short: got %d characters, need at least %d", len(secret), MinSecretLength)
	}

	if secret == "" {
		return nil // No-op for empty string
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Add original value
	r.secrets[secret] = struct{}{}

	// Apply value encoders
	r.addEncodedVariants(secret)

	return nil
}

// addEncodedVariants generates and registers encoded forms of the secret
// Caller must hold r.mu.Lock()
func (r *Redactor) addEncodedVariants(secret string) {
	// 1. Base64 standard encoding
	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	if len(encoded) >= MinSecretLength {
		r.secrets[encoded] = struct{}{}
	}

	// 2. Base64 with 1-byte shift (handles alignment in concatenated strings)
	// Base64 operates on 3-byte blocks. When secrets are concatenated with other
	// data, they may appear at different alignments (0, 1, or 2 byte offsets).
	// Shifts 0, 1, 2 cover all possible base64 alignment cases.
	// Shift 3+ would wrap back to shift 0 due to 3-byte block alignment.
	if len(secret) > 1 {
		encoded := base64.StdEncoding.EncodeToString([]byte(secret[1:]))
		if len(encoded) >= MinSecretLength {
			r.secrets[encoded] = struct{}{}
		}
	}

	// 3. Base64 with 2-byte shift
	if len(secret) > 2 {
		encoded := base64.StdEncoding.EncodeToString([]byte(secret[2:]))
		if len(encoded) >= MinSecretLength {
			r.secrets[encoded] = struct{}{}
		}
	}

	// 4. JSON string escape (handles secrets in JSON payloads)
	jsonBytes, err := json.Marshal(secret)
	if err == nil {
		jsonStr := string(jsonBytes)
		// Strip surrounding quotes: "value" -> value
		if len(jsonStr) >= 2 && jsonStr[0] == '"' && jsonStr[len(jsonStr)-1] == '"' {
			jsonStr = jsonStr[1 : len(jsonStr)-1]
		}
		if len(jsonStr) >= MinSecretLength {
			r.secrets[jsonStr] = struct{}{}
		}
	}

	// 5. URI encoding (handles secrets in URLs and query strings)
	uriEncoded := url.QueryEscape(secret)
	if len(uriEncoded) >= MinSecretLength && uriEncoded != secret {
		r.secrets[uriEncoded] = struct{}{}
	}
}

// AddSecrets registers multiple secrets in batch
func (r *Redactor) AddSecrets(secrets map[string]string) error {
	for _, secret := range secrets {
		if err := r.AddSecret(secret); err != nil {
			return err
		}
	}
	return nil
}

// Mask replaces all registered secret values in input with MaskToken.
// Uses exact substring matching (case-sensitive) and merges overlapping matches.
func (r *Redactor) Mask(input string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(r.secrets) == 0 {
		return input // Fast path: no secrets registered
	}

	if len(input) == 0 {
		return input
	}

	// Find all matches
	matches := r.findMatches(input)
	if len(matches) == 0 {
		return input // No secrets found
	}

	// Sort by start position and merge overlaps
	sort.Sort(matchList(matches))
	merged := r.mergeOverlaps(matches)

	// Replace merged ranges with mask token
	return r.replaceMasked(input, merged)
}

// findMatches locates all secret occurrences in input
// Caller must hold r.mu.RLock()
func (r *Redactor) findMatches(input string) []match {
	var matches []match

	for secret := range r.secrets {
		// Length pre-filter: skip if input shorter than secret
		if len(input) < len(secret) {
			continue
		}

		// Find all occurrences of this secret
		idx := 0
		for {
			pos := strings.Index(input[idx:], secret)
			if pos == -1 {
				break
			}

			start := idx + pos
			end := start + len(secret)
			matches = append(matches, match{
				start:  start,
				end:    end,
				secret: secret,
			})

			idx = start + 1 // Continue search after match start (overlapping matches)
		}
	}

	return matches
}

// mergeOverlaps combines overlapping or adjacent match ranges
// Input must be sorted by start position
func (r *Redactor) mergeOverlaps(matches []match) []match {
	if len(matches) == 0 {
		return matches
	}

	merged := []match{matches[0]}

	for i := 1; i < len(matches); i++ {
		current := matches[i]
		last := &merged[len(merged)-1]

		// If current overlaps or is adjacent to last, merge
		if current.start <= last.end {
			if current.end > last.end {
				last.end = current.end
			}
			// Keep the longer secret name for debugging
			if len(current.secret) > len(last.secret) {
				last.secret = current.secret
			}
		} else {
			// No overlap, add as new range
			merged = append(merged, current)
		}
	}

	return merged
}

// replaceMasked builds output string with masked ranges replaced
func (r *Redactor) replaceMasked(input string, matches []match) string {
	if len(matches) == 0 {
		return input
	}

	var sb strings.Builder
	sb.Grow(len(input)) // Pre-allocate approximate size

	lastEnd := 0
	for _, m := range matches {
		// Copy plaintext before this match
		sb.WriteString(input[lastEnd:m.start])

		// Write mask token
		sb.WriteString(MaskToken)

		lastEnd = m.end
	}

	// Copy remaining plaintext after last match
	sb.WriteString(input[lastEnd:])

	return sb.String()
}

// MaskField is a convenience wrapper for masking single fields (e.g., zerolog)
func (r *Redactor) MaskField(value string) string {
	return r.Mask(value)
}

// HasSecrets returns true if any secrets are registered (nil-safe)
func (r *Redactor) HasSecrets() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.secrets) > 0
}

// SecretCount returns the total number of registered secret variants (nil-safe)
func (r *Redactor) SecretCount() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.secrets)
}
