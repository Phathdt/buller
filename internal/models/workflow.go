package models

// Workflow represents the parsed YAML workflow
type Workflow struct {
	Name string                 `yaml:"name"`
	On   interface{}            `yaml:"on"`
	Env  map[string]string      `yaml:"env"`
	Jobs map[string]WorkflowJob `yaml:"jobs"`
	// Secrets declares the secret names this workflow expects (top-level
	// `secrets:`). It documents intent; values are supplied at job creation.
	Secrets map[string]WorkflowSecret `yaml:"secrets"`
}

// WorkflowSecret declares a single workflow-level secret.
type WorkflowSecret struct {
	Description string `yaml:"description"`
	Required    bool   `yaml:"required"`
}

// WorkflowJob represents a job in the workflow
type WorkflowJob struct {
	Name           string                       `yaml:"name"`
	RunsOn         string                       `yaml:"runs-on"`
	Container      string                       `yaml:"container"`
	Env            map[string]string            `yaml:"env"`
	If             string                       `yaml:"if"`
	Needs           []string                     `yaml:"needs"`
	Steps          []Step                       `yaml:"steps"`
	Outputs        map[string]string            `yaml:"outputs"`
	TimeoutMinutes int                          `yaml:"timeout-minutes"`
	Services       map[string]ServiceContainer  `yaml:"services"`
}

// ServiceContainer represents a service container in a job
type ServiceContainer struct {
	Image   string            `yaml:"image"`
	Env     map[string]string `yaml:"env"`
	Ports   []string          `yaml:"ports"`
	Options string            `yaml:"options"`
}

// Step represents a single step in a job
type Step struct {
	ID               string            `yaml:"id"`
	Name             string            `yaml:"name"`
	If               string            `yaml:"if"`
	Uses             string            `yaml:"uses"`
	Run              string            `yaml:"run"`
	Shell            string            `yaml:"shell"`
	WorkingDirectory string            `yaml:"working-directory"`
	With             map[string]string `yaml:"with"`
	Env              map[string]string `yaml:"env"`
	ContinueOnError  bool              `yaml:"continue-on-error"`
	TimeoutMinutes   int               `yaml:"timeout-minutes"`
}

// StepType phân loại cách execute một step
type StepType int

const (
	StepTypeRun         StepType = iota // run: "..."
	StepTypeUsesLocal                   // uses: ./path
	StepTypeUsesRemote                  // uses: owner/repo@ref
	StepTypeUsesDocker                  // uses: docker://image:tag
)

// Type trả về loại step dựa trên nội dung
func (s *Step) Type() StepType {
	if s.Run != "" {
		return StepTypeRun
	}
	if len(s.Uses) >= 9 && s.Uses[:9] == "docker://" {
		return StepTypeUsesDocker
	}
	if len(s.Uses) >= 2 && s.Uses[:2] == "./" {
		return StepTypeUsesLocal
	}
	return StepTypeUsesRemote
}
