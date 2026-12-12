package security

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestArgValidator_CleanArgs(t *testing.T) {
	v := NewArgValidator()
	args := map[string]any{
		"repo":  "owner/repo",
		"path":  "src/main.go",
		"limit": 10,
	}
	require.NoError(t, v.Validate(args))
}

func TestArgValidator_PathTraversal_Forward(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"path": "../../etc/passwd"})
	require.Error(t, err)
}

func TestArgValidator_PathTraversal_Backslash(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"path": `..\..\windows\system32`})
	require.Error(t, err)
}

func TestArgValidator_NullByte(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"name": "file\x00.txt"})
	require.Error(t, err)
}

func TestArgValidator_EtcPasswd(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"file": "/etc/passwd"})
	require.Error(t, err)
}

func TestArgValidator_EtcShadow(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"file": "/etc/shadow"})
	require.Error(t, err)
}

func TestArgValidator_SSHDir(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"key": "~/.ssh/id_rsa"})
	require.Error(t, err)
}

func TestArgValidator_MetadataIP(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"url": "http://169.254.169.254/latest"})
	require.Error(t, err)
}

func TestArgValidator_MetadataHostname(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"endpoint": "metadata.google.internal"})
	require.Error(t, err)
}

func TestArgValidator_GoTemplateInjection(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"template": "{{.Secret}}"})
	require.Error(t, err)
}

func TestArgValidator_ShellTemplateInjection(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"cmd": "${HOME}"})
	require.Error(t, err)
}

func TestArgValidator_JSPInjection(t *testing.T) {
	v := NewArgValidator()
	err := v.Validate(map[string]any{"fragment": "<% exec %>"})
	require.Error(t, err)
}

func TestArgValidator_NestedMapDetected(t *testing.T) {
	v := NewArgValidator()
	args := map[string]any{
		"options": map[string]any{
			"path": "../../secret",
		},
	}
	require.Error(t, v.Validate(args))
}

func TestArgValidator_NestedSliceDetected(t *testing.T) {
	v := NewArgValidator()
	args := map[string]any{
		"paths": []any{"normal.txt", "../traverse"},
	}
	require.Error(t, v.Validate(args))
}

func TestArgValidator_NonStringValuesIgnored(t *testing.T) {
	v := NewArgValidator()
	args := map[string]any{
		"count":   42,
		"enabled": true,
		"ratio":   3.14,
	}
	require.NoError(t, v.Validate(args))
}

func TestArgValidator_EmptyArgs(t *testing.T) {
	v := NewArgValidator()
	require.NoError(t, v.Validate(map[string]any{}))
}
