package models

// Action đại diện cho nội dung file action.yml của một GitHub Action
type Action struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Inputs      map[string]Input  `yaml:"inputs"`
	Outputs     map[string]Output `yaml:"outputs"`
	Runs        ActionRuns        `yaml:"runs"`
}

// Input mô tả một input parameter của action
type Input struct {
	Description string `yaml:"description"`
	Required    bool   `yaml:"required"`
	Default     string `yaml:"default"`
}

// Output mô tả một output của action
type Output struct {
	Description string `yaml:"description"`
	Value       string `yaml:"value"` // dùng trong composite action: ${{ steps.x.outputs.y }}
}

// ActionRuns chứa thông tin cách chạy action
type ActionRuns struct {
	Using      string   `yaml:"using"`      // "node16", "node20", "node24", "docker", "composite"
	Main       string   `yaml:"main"`       // js: đường dẫn entry script
	Pre        string   `yaml:"pre"`        // js: pre-step script
	PreIf      string   `yaml:"pre-if"`     // default: "always()"
	Post       string   `yaml:"post"`       // js: post-step script
	PostIf     string   `yaml:"post-if"`    // default: "always()"
	Image      string   `yaml:"image"`      // docker: image name hoặc "Dockerfile"
	Entrypoint string   `yaml:"entrypoint"` // docker: override entrypoint
	Args       []string `yaml:"args"`       // docker: command args
	Steps      []Step   `yaml:"steps"`      // composite: child steps
}

// ActionRunsUsing là các giá trị hợp lệ cho ActionRuns.Using
type ActionRunsUsing string

const (
	ActionRunsUsingNode16    ActionRunsUsing = "node16"
	ActionRunsUsingNode20    ActionRunsUsing = "node20"
	ActionRunsUsingNode24    ActionRunsUsing = "node24"
	ActionRunsUsingDocker    ActionRunsUsing = "docker"
	ActionRunsUsingComposite ActionRunsUsing = "composite"
)

// IsNodeAction trả về true nếu action chạy bằng Node.js
func (r ActionRuns) IsNodeAction() bool {
	u := ActionRunsUsing(r.Using)
	return u == ActionRunsUsingNode16 || u == ActionRunsUsingNode20 || u == ActionRunsUsingNode24
}

// ApplyDefaults điền default values cho các field optional
func (a *Action) ApplyDefaults() {
	if a.Runs.PreIf == "" {
		a.Runs.PreIf = "always()"
	}
	if a.Runs.PostIf == "" {
		a.Runs.PostIf = "always()"
	}
	if a.Inputs == nil {
		a.Inputs = make(map[string]Input)
	}
	if a.Outputs == nil {
		a.Outputs = make(map[string]Output)
	}
}
