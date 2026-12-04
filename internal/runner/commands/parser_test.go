package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// ---------------------------------------------------------------------------
// ParseCommandLine
// ---------------------------------------------------------------------------

func TestParseCommandLine_SetOutput(t *testing.T) {
	cmd, ok := ParseCommandLine("::set-output name=version::1.2.3")
	if !ok {
		t.Fatal("expected command, got false")
	}
	if cmd.Name != "set-output" {
		t.Errorf("Name = %q, want set-output", cmd.Name)
	}
	if cmd.Params["name"] != "version" {
		t.Errorf("Params[name] = %q, want version", cmd.Params["name"])
	}
	if cmd.Message != "1.2.3" {
		t.Errorf("Message = %q, want 1.2.3", cmd.Message)
	}
}

func TestParseCommandLine_Debug(t *testing.T) {
	cmd, ok := ParseCommandLine("::debug::some message")
	if !ok {
		t.Fatal("expected command")
	}
	if cmd.Name != "debug" {
		t.Errorf("Name = %q, want debug", cmd.Name)
	}
	if cmd.Message != "some message" {
		t.Errorf("Message = %q, want 'some message'", cmd.Message)
	}
	if len(cmd.Params) != 0 {
		t.Errorf("Params should be empty, got %v", cmd.Params)
	}
}

func TestParseCommandLine_AddMask(t *testing.T) {
	cmd, ok := ParseCommandLine("::add-mask::supersecret")
	if !ok {
		t.Fatal("expected command")
	}
	if cmd.Name != "add-mask" {
		t.Errorf("Name = %q, want add-mask", cmd.Name)
	}
	if cmd.Message != "supersecret" {
		t.Errorf("Message = %q, want supersecret", cmd.Message)
	}
}

func TestParseCommandLine_NormalLine(t *testing.T) {
	cmd, ok := ParseCommandLine("normal log line")
	if ok || cmd != nil {
		t.Errorf("expected (nil, false), got (%v, %v)", cmd, ok)
	}
}

func TestParseCommandLine_StopCommands(t *testing.T) {
	cmd, ok := ParseCommandLine("::stop-commands::abc123")
	if !ok {
		t.Fatal("expected command")
	}
	if cmd.Name != "stop-commands" {
		t.Errorf("Name = %q, want stop-commands", cmd.Name)
	}
	if cmd.Message != "abc123" {
		t.Errorf("Message = %q, want abc123", cmd.Message)
	}
}

func TestParseCommandLine_WarningWithParams(t *testing.T) {
	cmd, ok := ParseCommandLine("::warning file=foo.go,line=10::bad code")
	if !ok {
		t.Fatal("expected command")
	}
	if cmd.Name != "warning" {
		t.Errorf("Name = %q, want warning", cmd.Name)
	}
	if cmd.Params["file"] != "foo.go" {
		t.Errorf("Params[file] = %q, want foo.go", cmd.Params["file"])
	}
	if cmd.Params["line"] != "10" {
		t.Errorf("Params[line] = %q, want 10", cmd.Params["line"])
	}
	if cmd.Message != "bad code" {
		t.Errorf("Message = %q, want 'bad code'", cmd.Message)
	}
}

func TestParseCommandLine_AzureDevOpsFormat(t *testing.T) {
	cmd, ok := ParseCommandLine("##[warning]something went wrong")
	if !ok {
		t.Fatal("expected command for Azure format")
	}
	if cmd.Name != "warning" {
		t.Errorf("Name = %q, want warning", cmd.Name)
	}
	if cmd.Message != "something went wrong" {
		t.Errorf("Message = %q, want 'something went wrong'", cmd.Message)
	}
}

func TestParseCommandLine_URLDecodedParams(t *testing.T) {
	// GitHub Actions percent-encodes special characters in param values.
	// The param name is "name"; its value "my%20key" should decode to "my key".
	cmd, ok := ParseCommandLine("::set-output name=my%20key::hello")
	if !ok {
		t.Fatal("expected command")
	}
	if cmd.Params["name"] != "my key" {
		t.Errorf("URL decoding failed: Params[name] = %q, want 'my key'", cmd.Params["name"])
	}
}

func TestParseCommandLine_EmptyMessage(t *testing.T) {
	cmd, ok := ParseCommandLine("::debug::")
	if !ok {
		t.Fatal("expected command")
	}
	if cmd.Message != "" {
		t.Errorf("Message = %q, want empty", cmd.Message)
	}
}

// ---------------------------------------------------------------------------
// CommandHandler
// ---------------------------------------------------------------------------

func TestCommandHandler_SetOutput(t *testing.T) {
	var gotName, gotVal string
	h := &CommandHandler{
		OnOutput: func(name, value string) { gotName = name; gotVal = value },
	}
	if !h.HandleLine("::set-output name=ver::1.0.0") {
		t.Fatal("HandleLine should return true for a command")
	}
	if gotName != "ver" || gotVal != "1.0.0" {
		t.Errorf("got (%q, %q), want (ver, 1.0.0)", gotName, gotVal)
	}
}

func TestCommandHandler_PlainLineReturnsFalse(t *testing.T) {
	h := &CommandHandler{}
	if h.HandleLine("just a plain log line") {
		t.Fatal("HandleLine should return false for a plain line")
	}
}

func TestCommandHandler_StopToken(t *testing.T) {
	var received []string
	h := &CommandHandler{
		OnOutput: func(name, value string) { received = append(received, name+"="+value) },
	}

	h.HandleLine("::stop-commands::mytoken")
	// This command should be ignored.
	h.HandleLine("::set-output name=blocked::yes")
	// Resume token.
	h.HandleLine("::mytoken::")
	// This command should be processed.
	h.HandleLine("::set-output name=allowed::yes")

	if len(received) != 1 {
		t.Fatalf("expected 1 output, got %d: %v", len(received), received)
	}
	if received[0] != "allowed=yes" {
		t.Errorf("unexpected output: %q", received[0])
	}
}

func TestCommandHandler_StopTokenCommandsAreConsumed(t *testing.T) {
	h := &CommandHandler{}
	h.HandleLine("::stop-commands::tok")
	// Commands during stop period must be consumed (return true), not passed through.
	if !h.HandleLine("::set-output name=x::y") {
		t.Error("commands during stop period should still return true (consumed)")
	}
}

func TestCommandHandler_AllCallbacks(t *testing.T) {
	var env, state, path, mask, logLevel string
	h := &CommandHandler{
		OnEnv:   func(name, value string) { env = name + "=" + value },
		OnState: func(name, value string) { state = name + "=" + value },
		OnPath:  func(p string) { path = p },
		OnMask:  func(v string) { mask = v },
		OnLog:   func(level, msg string) { logLevel = level },
	}

	h.HandleLine("::set-env name=FOO::bar")
	h.HandleLine("::save-state name=mystate::data")
	h.HandleLine("::add-path::/usr/local/bin")
	h.HandleLine("::add-mask::secret")
	h.HandleLine("::debug::msg")

	if env != "FOO=bar" {
		t.Errorf("env = %q", env)
	}
	if state != "mystate=data" {
		t.Errorf("state = %q", state)
	}
	if path != "/usr/local/bin" {
		t.Errorf("path = %q", path)
	}
	if mask != "secret" {
		t.Errorf("mask = %q", mask)
	}
	if logLevel != "debug" {
		t.Errorf("logLevel = %q", logLevel)
	}
}

// ---------------------------------------------------------------------------
// ParseEnvFile
// ---------------------------------------------------------------------------

func TestParseEnvFile_SimpleKV(t *testing.T) {
	m := ParseEnvFile("KEY=VALUE\n")
	if m["KEY"] != "VALUE" {
		t.Errorf("KEY = %q, want VALUE", m["KEY"])
	}
}

func TestParseEnvFile_Heredoc(t *testing.T) {
	m := ParseEnvFile("MULTI<<EOF\nline 1\nline 2\nEOF\n")
	if m["MULTI"] != "line 1\nline 2" {
		t.Errorf("MULTI = %q, want 'line 1\\nline 2'", m["MULTI"])
	}
}

func TestParseEnvFile_SplitOnFirstEquals(t *testing.T) {
	m := ParseEnvFile("KEY=val=with=equals\n")
	if m["KEY"] != "val=with=equals" {
		t.Errorf("KEY = %q, want 'val=with=equals'", m["KEY"])
	}
}

func TestParseEnvFile_Empty(t *testing.T) {
	m := ParseEnvFile("")
	if len(m) != 0 {
		t.Errorf("expected empty map, got %v", m)
	}
}

func TestParseEnvFile_MultipleKeys(t *testing.T) {
	content := "A=1\nB=2\nC=3\n"
	m := ParseEnvFile(content)
	for k, want := range map[string]string{"A": "1", "B": "2", "C": "3"} {
		if m[k] != want {
			t.Errorf("%s = %q, want %q", k, m[k], want)
		}
	}
}

func TestParseEnvFile_MalformedLinesSkipped(t *testing.T) {
	content := "GOOD=ok\nnot-an-assignment\nALSO=fine\n"
	m := ParseEnvFile(content)
	if m["GOOD"] != "ok" || m["ALSO"] != "fine" {
		t.Errorf("unexpected map: %v", m)
	}
	if len(m) != 2 {
		t.Errorf("expected 2 entries, got %d", len(m))
	}
}

// ---------------------------------------------------------------------------
// ParsePathFile
// ---------------------------------------------------------------------------

func TestParsePathFile(t *testing.T) {
	paths := ParsePathFile("path1\npath2\n\npath3")
	want := []string{"path1", "path2", "path3"}
	if len(paths) != len(want) {
		t.Fatalf("got %v, want %v", paths, want)
	}
	for i, p := range want {
		if paths[i] != p {
			t.Errorf("[%d] = %q, want %q", i, paths[i], p)
		}
	}
}

func TestParsePathFile_Empty(t *testing.T) {
	paths := ParsePathFile("")
	if len(paths) != 0 {
		t.Errorf("expected empty slice, got %v", paths)
	}
}

// ---------------------------------------------------------------------------
// MaskingWriter
// ---------------------------------------------------------------------------

func TestMaskingWriter_ReplacesMaskedValue(t *testing.T) {
	var buf bytes.Buffer
	mw := NewMaskingWriter(&buf)
	mw.AddMask("supersecret")
	mw.Write([]byte("the value is supersecret here"))
	if got := buf.String(); got != "the value is *** here" {
		t.Errorf("got %q", got)
	}
}

func TestMaskingWriter_MultiplesMasks(t *testing.T) {
	var buf bytes.Buffer
	mw := NewMaskingWriter(&buf)
	mw.AddMask("token")
	mw.AddMask("pass")
	mw.Write([]byte("token and pass"))
	if got := buf.String(); got != "*** and ***" {
		t.Errorf("got %q", got)
	}
}

func TestMaskingWriter_MultilineMask(t *testing.T) {
	var buf bytes.Buffer
	mw := NewMaskingWriter(&buf)
	// A multiline mask value: each segment should be replaced individually.
	mw.AddMask("line1\nline2")
	mw.Write([]byte("before line1 after"))
	if got := buf.String(); got != "before *** after" {
		t.Errorf("got %q", got)
	}
}

func TestMaskingWriter_NoDuplicateMasks(t *testing.T) {
	mw := NewMaskingWriter(&bytes.Buffer{})
	mw.AddMask("x")
	mw.AddMask("x")
	if len(mw.masks) != 1 {
		t.Errorf("expected 1 mask, got %d", len(mw.masks))
	}
}

// ---------------------------------------------------------------------------
// SetupFileCommandPaths / ReadFileCommandResults
// ---------------------------------------------------------------------------

func TestSetupAndReadFileCommandPaths(t *testing.T) {
	dir := t.TempDir()
	stepDir := filepath.Join(dir, "step-0")

	paths, err := SetupFileCommandPaths(stepDir)
	if err != nil {
		t.Fatalf("SetupFileCommandPaths: %v", err)
	}

	expected := []string{"GITHUB_OUTPUT", "GITHUB_ENV", "GITHUB_PATH", "GITHUB_STATE", "GITHUB_STEP_SUMMARY"}
	for _, key := range expected {
		if _, ok := paths[key]; !ok {
			t.Errorf("missing key %s in returned map", key)
		}
		if _, err := os.Stat(paths[key]); err != nil {
			t.Errorf("file for %s not created: %v", key, err)
		}
	}
}

func TestReadFileCommandResults(t *testing.T) {
	dir := t.TempDir()
	stepDir := filepath.Join(dir, "step-0")

	paths, err := SetupFileCommandPaths(stepDir)
	if err != nil {
		t.Fatalf("SetupFileCommandPaths: %v", err)
	}

	os.WriteFile(paths["GITHUB_OUTPUT"], []byte("OUT=hello\n"), 0o644)
	os.WriteFile(paths["GITHUB_ENV"], []byte("MYENV=world\n"), 0o644)
	os.WriteFile(paths["GITHUB_PATH"], []byte("/opt/bin\n/usr/local/bin\n"), 0o644)
	os.WriteFile(paths["GITHUB_STATE"], []byte("ST=data\n"), 0o644)

	res, err := ReadFileCommandResults(stepDir)
	if err != nil {
		t.Fatalf("ReadFileCommandResults: %v", err)
	}

	if res.Outputs["OUT"] != "hello" {
		t.Errorf("Outputs[OUT] = %q", res.Outputs["OUT"])
	}
	if res.Env["MYENV"] != "world" {
		t.Errorf("Env[MYENV] = %q", res.Env["MYENV"])
	}
	if len(res.Paths) != 2 || res.Paths[0] != "/opt/bin" {
		t.Errorf("Paths = %v", res.Paths)
	}
	if res.State["ST"] != "data" {
		t.Errorf("State[ST] = %q", res.State["ST"])
	}
}
