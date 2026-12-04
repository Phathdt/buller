package masking

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedactor_AddSecret_MinimumLength(t *testing.T) {
	r := NewRedactor()

	// Too short
	err := r.AddSecret("short")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "too short")

	// Exactly minimum
	err = r.AddSecret("12345678")
	assert.NoError(t, err)

	// Longer than minimum
	err = r.AddSecret("ValidSecret123")
	assert.NoError(t, err)
}

func TestRedactor_Mask_ExactMatch(t *testing.T) {
	r := NewRedactor()
	secret := "test-secret-exact-match"
	require.NoError(t, r.AddSecret(secret))

	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{
			name:   "exact match",
			input:  "test-secret-exact-match",
			expect: "***",
		},
		{
			name:   "prefix",
			input:  "prefix test-secret-exact-match",
			expect: "prefix ***",
		},
		{
			name:   "suffix",
			input:  "test-secret-exact-match suffix",
			expect: "*** suffix",
		},
		{
			name:   "middle",
			input:  "before test-secret-exact-match after",
			expect: "before *** after",
		},
		{
			name:   "multiple occurrences",
			input:  "test-secret-exact-match and test-secret-exact-match again",
			expect: "*** and *** again",
		},
		{
			name:   "no match",
			input:  "no secrets here",
			expect: "no secrets here",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := r.Mask(tt.input)
			assert.Equal(t, tt.expect, result)
		})
	}
}

func TestRedactor_Mask_Base64Encoding(t *testing.T) {
	r := NewRedactor()
	secret := "test-secret-b64-12345"
	require.NoError(t, r.AddSecret(secret))

	// Standard Base64
	encoded := base64.StdEncoding.EncodeToString([]byte(secret))
	result := r.Mask("Token: " + encoded)
	assert.Equal(t, "Token: ***", result)

	// Base64 with prefix (1-byte shift should match substring)
	prefixed := "x" + secret
	encodedPrefixed := base64.StdEncoding.EncodeToString([]byte(prefixed))
	result = r.Mask("Auth: " + encodedPrefixed)
	// Should mask the secret portion (shift1 encoding)
	assert.Contains(t, result, "***")
}

func TestRedactor_Mask_Base64Shifts(t *testing.T) {
	r := NewRedactor()
	secret := "test-secret-shifts-abc"
	require.NoError(t, r.AddSecret(secret))

	// Test 1-byte shift encoding is registered
	shift1 := base64.StdEncoding.EncodeToString([]byte(secret[1:]))
	result := r.Mask("Shifted1: " + shift1)
	assert.Equal(t, "Shifted1: ***", result)

	// Test 2-byte shift encoding is registered
	shift2 := base64.StdEncoding.EncodeToString([]byte(secret[2:]))
	result = r.Mask("Shifted2: " + shift2)
	assert.Equal(t, "Shifted2: ***", result)
}

func TestRedactor_Mask_JSONEncoding(t *testing.T) {
	r := NewRedactor()
	secret := "test-secret-json-key-12345"
	require.NoError(t, r.AddSecret(secret))

	// JSON payload
	payload := map[string]string{"token": secret}
	jsonBytes, _ := json.Marshal(payload)
	jsonStr := string(jsonBytes)

	result := r.Mask(jsonStr)
	assert.Contains(t, result, "***")
	assert.NotContains(t, result, secret)
}

func TestRedactor_Mask_JSONEscaping(t *testing.T) {
	r := NewRedactor()
	// Secret with special chars that need JSON escaping
	secret := "test-secret-with\"quotes"
	require.NoError(t, r.AddSecret(secret))

	// Create JSON with the secret
	jsonBytes, _ := json.Marshal(secret)
	jsonStr := string(jsonBytes)

	result := r.Mask(jsonStr)
	assert.Contains(t, result, "***")
}

func TestRedactor_Mask_URIEncoding(t *testing.T) {
	r := NewRedactor()
	secret := "test-secret&with=special"
	require.NoError(t, r.AddSecret(secret))

	// URL with encoded secret
	urlStr := "https://api.example.com?token=" + url.QueryEscape(secret)
	result := r.Mask(urlStr)

	assert.Contains(t, result, "***")
	assert.NotContains(t, result, url.QueryEscape(secret))
}

func TestRedactor_Mask_OverlapMerge(t *testing.T) {
	r := NewRedactor()

	// Register overlapping secrets
	require.NoError(t, r.AddSecret("test-secretABC"))
	require.NoError(t, r.AddSecret("ABCtest-secret"))

	input := "test-secretABCtest-secret"
	result := r.Mask(input)

	// Should merge to single mask token
	assert.Equal(t, "***", result)
}

func TestRedactor_Mask_OverlapMerge_Adjacent(t *testing.T) {
	r := NewRedactor()

	require.NoError(t, r.AddSecret("secret-one-123"))
	require.NoError(t, r.AddSecret("secret-two-456"))

	// Adjacent secrets should be merged
	input := "secret-one-123secret-two-456"
	result := r.Mask(input)

	assert.Equal(t, "***", result)
}

func TestRedactor_Mask_OverlapMerge_Separated(t *testing.T) {
	r := NewRedactor()

	require.NoError(t, r.AddSecret("secret-alpha-123"))
	require.NoError(t, r.AddSecret("secret-beta-456"))

	// Separated secrets should not be merged
	input := "secret-alpha-123 normal text secret-beta-456"
	result := r.Mask(input)

	assert.Equal(t, "*** normal text ***", result)
}

func TestRedactor_Mask_CaseSensitive(t *testing.T) {
	r := NewRedactor()
	secret := "test-CaseSensitive-123"
	require.NoError(t, r.AddSecret(secret))

	// Exact case matches
	assert.Equal(t, "***", r.Mask("test-CaseSensitive-123"))

	// Different case does not match
	assert.Equal(t, "test-casesensitive-123", r.Mask("test-casesensitive-123"))
	assert.Equal(t, "TEST-CASESENSITIVE-123", r.Mask("TEST-CASESENSITIVE-123"))
}

func TestRedactor_Mask_EmptyAndNil(t *testing.T) {
	r := NewRedactor()
	require.NoError(t, r.AddSecret("test-secret-empty-123"))

	assert.Equal(t, "", r.Mask(""))
	assert.Equal(t, "normal text", r.Mask("normal text"))
}

func TestRedactor_Mask_NoSecretsRegistered(t *testing.T) {
	r := NewRedactor()

	// Fast path: no secrets registered
	input := "this should pass through unchanged"
	result := r.Mask(input)

	assert.Equal(t, input, result)
}

func TestRedactor_ThreadSafety(t *testing.T) {
	r := NewRedactor()

	var wg sync.WaitGroup

	// Concurrent registration
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			secret := "test-thread-" + strings.Repeat("x", MinSecretLength) + string(rune('0'+n%10))
			_ = r.AddSecret(secret)
		}(i)
	}

	// Concurrent masking
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Mask("test input with secrets")
		}()
	}

	wg.Wait()

	// No race conditions detected (run with -race flag)
	assert.True(t, r.SecretCount() > 0)
}

func TestRedactor_ThreadSafety_MixedOperations(t *testing.T) {
	r := NewRedactor()

	var wg sync.WaitGroup
	iterations := 50

	// Mixed concurrent operations
	for i := 0; i < iterations; i++ {
		wg.Add(3)

		// Add secrets
		go func(n int) {
			defer wg.Done()
			secret := "test-mixed-" + strings.Repeat("a", MinSecretLength+n%5)
			_ = r.AddSecret(secret)
		}(i)

		// Mask operations
		go func(n int) {
			defer wg.Done()
			input := "log line " + strings.Repeat("b", n%20)
			_ = r.Mask(input)
		}(i)

		// Check secret count
		go func() {
			defer wg.Done()
			_ = r.SecretCount()
		}()
	}

	wg.Wait()
	assert.True(t, r.HasSecrets())
}

func TestRedactor_Performance(t *testing.T) {
	r := NewRedactor()

	// Register 100 secrets
	for i := 0; i < 100; i++ {
		secret := "test-perf-secret-" + strings.Repeat("x", 20) + "-" + string(rune('0'+i%10))
		require.NoError(t, r.AddSecret(secret))
	}

	// 10KB log line
	logLine := strings.Repeat("normal log output with no secrets ", 300)

	// Should complete in < 5ms
	start := time.Now()
	for i := 0; i < 10; i++ {
		_ = r.Mask(logLine)
	}
	elapsed := time.Since(start)

	avgPerCall := elapsed / 10
	t.Logf("Average masking time: %v for 10KB line with 100 secrets", avgPerCall)

	// Loose assertion: < 5ms per call
	assert.Less(t, avgPerCall.Milliseconds(), int64(5))
}

func TestRedactor_SyntheticSecrets(t *testing.T) {
	// Never use real credentials in tests
	r := NewRedactor()

	syntheticSecret := "test-secret-a1b2c3d4-synthetic"
	require.NoError(t, r.AddSecret(syntheticSecret))

	input := "Logging: " + syntheticSecret
	result := r.Mask(input)

	assert.Equal(t, "Logging: ***", result)
}

func TestRedactor_MultipleSecrets(t *testing.T) {
	r := NewRedactor()

	secrets := map[string]string{
		"API_KEY":    "test-api-key-12345678",
		"DB_PASS":    "test-db-password-secure",
		"AUTH_TOKEN": "test-auth-token-xyz123",
	}

	require.NoError(t, r.AddSecrets(secrets))

	input := "Config: test-api-key-12345678, test-db-password-secure, test-auth-token-xyz123"
	result := r.Mask(input)

	assert.Equal(t, "Config: ***, ***, ***", result)
}

func TestRedactor_AddSecrets_Batch(t *testing.T) {
	r := NewRedactor()

	secrets := map[string]string{
		"KEY1": "test-batch-secret-001",
		"KEY2": "test-batch-secret-002",
		"KEY3": "test-batch-secret-003",
	}

	err := r.AddSecrets(secrets)
	require.NoError(t, err)

	// Verify all secrets can be masked
	input := "test-batch-secret-001 test-batch-secret-002 test-batch-secret-003"
	result := r.Mask(input)
	assert.Equal(t, "*** *** ***", result)
}

func TestRedactor_AddSecrets_BatchError(t *testing.T) {
	r := NewRedactor()

	secrets := map[string]string{
		"VALID":   "test-valid-secret-123",
		"INVALID": "short", // Too short
	}

	err := r.AddSecrets(secrets)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "too short")
}

func TestRedactor_MaskField(t *testing.T) {
	r := NewRedactor()
	secret := "test-field-secret-123"
	require.NoError(t, r.AddSecret(secret))

	result := r.MaskField("User logged in with test-field-secret-123")
	assert.Equal(t, "User logged in with ***", result)
}

func TestRedactor_HasSecrets(t *testing.T) {
	r := NewRedactor()
	assert.False(t, r.HasSecrets())

	require.NoError(t, r.AddSecret("test-has-secrets-123"))
	assert.True(t, r.HasSecrets())
}

func TestRedactor_SecretCount(t *testing.T) {
	r := NewRedactor()
	assert.Equal(t, 0, r.SecretCount())

	// Add one secret - should register multiple variants
	require.NoError(t, r.AddSecret("test-count-secret-123"))

	// Count should be > 1 due to encoders
	count := r.SecretCount()
	assert.Greater(t, count, 1)
}

func TestRedactor_EncoderCoverage(t *testing.T) {
	r := NewRedactor()
	secret := "test-encoder-coverage-abc"
	require.NoError(t, r.AddSecret(secret))

	// Verify all 5 encoders are working
	tests := []struct {
		name     string
		input    string
		expected bool // Should contain ***
	}{
		{
			name:     "original value",
			input:    secret,
			expected: true,
		},
		{
			name:     "base64 standard",
			input:    base64.StdEncoding.EncodeToString([]byte(secret)),
			expected: true,
		},
		{
			name:     "base64 shift1",
			input:    base64.StdEncoding.EncodeToString([]byte(secret[1:])),
			expected: true,
		},
		{
			name:     "base64 shift2",
			input:    base64.StdEncoding.EncodeToString([]byte(secret[2:])),
			expected: true,
		},
		{
			name:     "json encoded",
			input:    func() string { b, _ := json.Marshal(secret); return string(b) }(),
			expected: true,
		},
		{
			name:     "uri encoded",
			input:    url.QueryEscape(secret),
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := r.Mask(tt.input)
			if tt.expected {
				assert.Contains(t, result, "***")
			}
		})
	}
}

func TestRedactor_LongSecret(t *testing.T) {
	r := NewRedactor()
	// Test with a very long secret
	secret := "test-long-" + strings.Repeat("verylongsecretvalue", 10)
	require.NoError(t, r.AddSecret(secret))

	input := "Before " + secret + " After"
	result := r.Mask(input)
	assert.Equal(t, "Before *** After", result)
}

func TestRedactor_SpecialCharacters(t *testing.T) {
	r := NewRedactor()

	tests := []struct {
		name   string
		secret string
	}{
		{"with spaces", "test secret with spaces"},
		{"with newlines", "test-secret\nwith\nnewlines"},
		{"with tabs", "test-secret\twith\ttabs"},
		{"with unicode", "test-秘密-secret-🔒"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.secret) < MinSecretLength {
				t.Skip("Secret too short for test")
			}
			require.NoError(t, r.AddSecret(tt.secret))

			input := "Before " + tt.secret + " After"
			result := r.Mask(input)
			assert.Equal(t, "Before *** After", result)
		})
	}
}

// Benchmarks

func BenchmarkRedactor_Mask_NoSecrets(b *testing.B) {
	r := NewRedactor()
	input := strings.Repeat("log line with no secrets ", 100)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Mask(input)
	}
}

func BenchmarkRedactor_Mask_10Secrets(b *testing.B) {
	r := NewRedactor()
	for i := 0; i < 10; i++ {
		_ = r.AddSecret("test-benchmark-secret-" + strings.Repeat("x", 20))
	}

	input := strings.Repeat("log line ", 1000) // ~10KB

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Mask(input)
	}
}

func BenchmarkRedactor_Mask_100Secrets(b *testing.B) {
	r := NewRedactor()
	for i := 0; i < 100; i++ {
		_ = r.AddSecret("test-benchmark-secret-" + strings.Repeat("x", 20))
	}

	input := strings.Repeat("log line ", 1000) // ~10KB

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Mask(input)
	}
}

func BenchmarkRedactor_Mask_1000Secrets(b *testing.B) {
	r := NewRedactor()
	for i := 0; i < 1000; i++ {
		_ = r.AddSecret("test-benchmark-secret-" + strings.Repeat("x", 20))
	}

	input := strings.Repeat("log line ", 1000) // ~10KB

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Mask(input)
	}
}

func BenchmarkRedactor_AddSecret(b *testing.B) {
	r := NewRedactor()
	secrets := make([]string, b.N)
	for i := 0; i < b.N; i++ {
		secrets[i] = "test-benchmark-add-" + strings.Repeat("x", 20)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.AddSecret(secrets[i])
	}
}

func BenchmarkRedactor_Mask_WithMatches(b *testing.B) {
	r := NewRedactor()
	secret := "test-benchmark-match-secret"
	_ = r.AddSecret(secret)

	// Input with the secret embedded
	input := "Start " + strings.Repeat("normal text ", 100) + secret + " " + strings.Repeat("more text ", 100)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = r.Mask(input)
	}
}
