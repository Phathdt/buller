package expr

import (
	"testing"
)

// sampleCtx builds a reusable EvalContext for most test cases.
func sampleCtx() *EvalContext {
	return &EvalContext{
		JobStatus: "success",
		Env: map[string]string{
			"MY_VAR": "hello",
			"PORT":   "8080",
		},
		Github: map[string]interface{}{
			"ref":        "refs/heads/main",
			"event_name": "push",
		},
		Runner: map[string]interface{}{
			"os": "Linux",
		},
		Inputs: map[string]interface{}{
			"version": "1.2.3",
		},
		Secrets: map[string]string{
			"TOKEN": "secret-value",
		},
		Matrix: map[string]interface{}{
			"node": "18",
		},
		Steps: map[string]StepResult{
			"build": {
				Conclusion: "success",
				Outcome:    "success",
				Outputs:    map[string]string{"version": "2.0.0", "artifact": "app.tar.gz"},
			},
			"test": {
				Conclusion: "failure",
				Outcome:    "failure",
				Outputs:    map[string]string{},
			},
		},
		Needs: map[string]NeedResult{
			"setup": {
				Result:  "success",
				Outputs: map[string]string{"config": "prod"},
			},
		},
	}
}

// ---- Evaluate (template interpolation) ----

func TestEvaluate_LiteralPassthrough(t *testing.T) {
	got, err := Evaluate("no expressions here", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "no expressions here" {
		t.Errorf("got %q, want %q", got, "no expressions here")
	}
}

func TestEvaluate_EnvAccess(t *testing.T) {
	got, err := Evaluate("${{ env.MY_VAR }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}
}

func TestEvaluate_StepOutputs(t *testing.T) {
	got, err := Evaluate("${{ steps.build.outputs.version }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "2.0.0" {
		t.Errorf("got %q, want %q", got, "2.0.0")
	}
}

func TestEvaluate_StepConclusion(t *testing.T) {
	got, err := Evaluate("${{ steps.build.conclusion }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "success" {
		t.Errorf("got %q, want %q", got, "success")
	}
}

func TestEvaluate_GithubContext(t *testing.T) {
	got, err := Evaluate("${{ github.ref }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "refs/heads/main" {
		t.Errorf("got %q, want %q", got, "refs/heads/main")
	}
}

func TestEvaluate_RunnerContext(t *testing.T) {
	got, err := Evaluate("${{ runner.os }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "Linux" {
		t.Errorf("got %q, want %q", got, "Linux")
	}
}

func TestEvaluate_InputsContext(t *testing.T) {
	got, err := Evaluate("${{ inputs.version }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "1.2.3" {
		t.Errorf("got %q, want %q", got, "1.2.3")
	}
}

func TestEvaluate_SecretsContext(t *testing.T) {
	got, err := Evaluate("${{ secrets.TOKEN }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "secret-value" {
		t.Errorf("got %q, want %q", got, "secret-value")
	}
}

func TestEvaluate_MatrixContext(t *testing.T) {
	got, err := Evaluate("${{ matrix.node }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "18" {
		t.Errorf("got %q, want %q", got, "18")
	}
}

func TestEvaluate_NeedsResult(t *testing.T) {
	got, err := Evaluate("${{ needs.setup.result }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "success" {
		t.Errorf("got %q, want %q", got, "success")
	}
}

func TestEvaluate_NeedsOutputs(t *testing.T) {
	got, err := Evaluate("${{ needs.setup.outputs.config }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "prod" {
		t.Errorf("got %q, want %q", got, "prod")
	}
}

func TestEvaluate_MultipartTemplate(t *testing.T) {
	got, err := Evaluate("version-${{ steps.build.outputs.version }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "version-2.0.0" {
		t.Errorf("got %q, want %q", got, "version-2.0.0")
	}
}

func TestEvaluate_MultipleExpressions(t *testing.T) {
	got, err := Evaluate("${{ github.event_name }}-${{ runner.os }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "push-Linux" {
		t.Errorf("got %q, want %q", got, "push-Linux")
	}
}

// ---- Operators ----

func TestEvaluate_EqualityTrue(t *testing.T) {
	got, err := Evaluate("${{ 1 == 1 }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_EqualityFalse(t *testing.T) {
	got, err := Evaluate("${{ 1 == 2 }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "false" {
		t.Errorf("got %q, want %q", got, "false")
	}
}

func TestEvaluate_InequalityTrue(t *testing.T) {
	got, err := Evaluate("${{ 'a' != 'b' }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_NumericLessThan(t *testing.T) {
	got, err := Evaluate("${{ 3 < 5 }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_NumericGreaterThanOrEqual(t *testing.T) {
	got, err := Evaluate("${{ 5 >= 5 }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_LogicalAnd(t *testing.T) {
	got, err := Evaluate("${{ true && false }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "false" {
		t.Errorf("got %q, want %q", got, "false")
	}
}

func TestEvaluate_LogicalOr(t *testing.T) {
	got, err := Evaluate("${{ false || true }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_LogicalNot(t *testing.T) {
	got, err := Evaluate("${{ !false }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_Parentheses(t *testing.T) {
	got, err := Evaluate("${{ (1 == 1) && (2 == 2) }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_NullLiteral(t *testing.T) {
	got, err := Evaluate("${{ null }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("got %q, want empty string for null", got)
	}
}

// ---- Functions ----

func TestEvaluate_Contains(t *testing.T) {
	got, err := Evaluate("${{ contains('hello world', 'hello') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_ContainsCaseInsensitive(t *testing.T) {
	got, err := Evaluate("${{ contains('Hello World', 'hello') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_ContainsFalse(t *testing.T) {
	got, err := Evaluate("${{ contains('hello', 'world') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "false" {
		t.Errorf("got %q, want %q", got, "false")
	}
}

func TestEvaluate_StartsWith(t *testing.T) {
	got, err := Evaluate("${{ startsWith('refs/heads/main', 'refs/heads/') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_EndsWith(t *testing.T) {
	got, err := Evaluate("${{ endsWith('app.tar.gz', '.gz') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_Format(t *testing.T) {
	got, err := Evaluate("${{ format('Hello {0}!', 'World') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "Hello World!" {
		t.Errorf("got %q, want %q", got, "Hello World!")
	}
}

func TestEvaluate_FormatMultipleArgs(t *testing.T) {
	got, err := Evaluate("${{ format('Hello {0}, {1}!', 'World', 'Go') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "Hello World, Go!" {
		t.Errorf("got %q, want %q", got, "Hello World, Go!")
	}
}

func TestEvaluate_Join(t *testing.T) {
	got, err := Evaluate("${{ join('hello', '-') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}
}

func TestEvaluate_ToJSON(t *testing.T) {
	got, err := Evaluate(`${{ toJSON('hello') }}`, sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != `"hello"` {
		t.Errorf("got %q, want %q", got, `"hello"`)
	}
}

func TestEvaluate_ToBase64(t *testing.T) {
	got, err := Evaluate("${{ toBase64('hello') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "aGVsbG8=" {
		t.Errorf("got %q, want %q", got, "aGVsbG8=")
	}
}

func TestEvaluate_FromBase64(t *testing.T) {
	got, err := Evaluate("${{ fromBase64('aGVsbG8=') }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Errorf("got %q, want %q", got, "hello")
	}
}

// ---- Status functions ----

func TestEvaluate_SuccessWhenJobOK(t *testing.T) {
	got, err := Evaluate("${{ success() }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_SuccessFalseWhenFailed(t *testing.T) {
	ctx := sampleCtx()
	ctx.JobStatus = "failure"
	got, err := Evaluate("${{ success() }}", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "false" {
		t.Errorf("got %q, want %q", got, "false")
	}
}

func TestEvaluate_FailureTrue(t *testing.T) {
	ctx := sampleCtx()
	ctx.JobStatus = "failure"
	got, err := Evaluate("${{ failure() }}", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_AlwaysTrue(t *testing.T) {
	ctx := sampleCtx()
	ctx.JobStatus = "failure"
	got, err := Evaluate("${{ always() }}", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

func TestEvaluate_CancelledTrue(t *testing.T) {
	ctx := sampleCtx()
	ctx.JobStatus = "cancelled"
	got, err := Evaluate("${{ cancelled() }}", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != "true" {
		t.Errorf("got %q, want %q", got, "true")
	}
}

// ---- EvaluateBool + wrapWithDefaultStatus ----

func TestEvaluateBool_PlainExprGetsWrapped(t *testing.T) {
	// "steps.build.conclusion == 'success'" has no status func, so it is
	// wrapped as "success() && (steps.build.conclusion == 'success')".
	// With JobStatus="success" and build.conclusion="success" the result is true.
	got, err := EvaluateBool("steps.build.conclusion == 'success'", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Error("expected true")
	}
}

func TestEvaluateBool_PlainExprWrappedFailsWhenJobFailed(t *testing.T) {
	ctx := sampleCtx()
	ctx.JobStatus = "failure"
	// Job is failed so success() is false, entire condition is false.
	got, err := EvaluateBool("steps.build.conclusion == 'success'", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	// sampleCtx has JobStatus="success", so this remains true.
	if !got {
		t.Error("expected true with success job status")
	}

	got2, err := EvaluateBool("steps.build.conclusion == 'success'", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got2 {
		t.Error("expected false when job status is failure and expression wrapped with success()")
	}
}

func TestEvaluateBool_ExprWithExplicitAlwaysNotWrapped(t *testing.T) {
	ctx := sampleCtx()
	ctx.JobStatus = "failure"
	// always() is present so no extra wrapping; plain true expected.
	got, err := EvaluateBool("always()", ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Error("expected true for always()")
	}
}

func TestEvaluateBool_DollarBraceStripped(t *testing.T) {
	got, err := EvaluateBool("${{ success() }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Error("expected true")
	}
}

func TestEvaluateBool_FalseCondition(t *testing.T) {
	got, err := EvaluateBool("${{ 1 == 2 }}", sampleCtx())
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Error("expected false for '1 == 2'")
	}
}

// ---- wrapWithDefaultStatus ----

func TestWrapWithDefaultStatus_NoStatusFunc(t *testing.T) {
	got := wrapWithDefaultStatus("env.X == 'foo'")
	want := "success() && (env.X == 'foo')"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWrapWithDefaultStatus_HasSuccess(t *testing.T) {
	expr := "success() && env.X == 'foo'"
	got := wrapWithDefaultStatus(expr)
	if got != expr {
		t.Errorf("should not wrap when success() present; got %q", got)
	}
}

func TestWrapWithDefaultStatus_HasFailure(t *testing.T) {
	expr := "failure()"
	got := wrapWithDefaultStatus(expr)
	if got != expr {
		t.Errorf("should not wrap when failure() present; got %q", got)
	}
}

func TestWrapWithDefaultStatus_HasAlways(t *testing.T) {
	expr := "always()"
	got := wrapWithDefaultStatus(expr)
	if got != expr {
		t.Errorf("should not wrap when always() present; got %q", got)
	}
}

func TestWrapWithDefaultStatus_HasCancelled(t *testing.T) {
	expr := "cancelled()"
	got := wrapWithDefaultStatus(expr)
	if got != expr {
		t.Errorf("should not wrap when cancelled() present; got %q", got)
	}
}
