// Package expr implements a GitHub Actions style ${{ }} expression
// evaluator: context access, comparison and logical operators, and a set of
// built-in functions used in workflow and action definitions.
package expr

// EvalContext holds all data available to expressions during evaluation.
type EvalContext struct {
	Github  map[string]interface{}
	Env     map[string]string
	Steps   map[string]StepResult
	Runner  map[string]interface{}
	Inputs  map[string]interface{}
	Secrets map[string]string
	Matrix  map[string]interface{}
	Needs   map[string]NeedResult
	// JobStatus is "success", "failure", or "cancelled". It drives the
	// success(), failure(), and cancelled() status functions.
	JobStatus string
}

// StepResult describes the outcome of a previously executed step.
type StepResult struct {
	Outputs    map[string]string
	Conclusion string // final conclusion after if/continue-on-error: "success", "failure", "skipped"
	Outcome    string // raw result before continue-on-error applies
}

// NeedResult describes the outcome of a job this job depends on.
type NeedResult struct {
	Outputs map[string]string
	Result  string // "success", "failure", "skipped", "cancelled"
}
