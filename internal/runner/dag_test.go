package runner

import (
	"testing"

	"github.com/phathdt/buller/internal/models"
	"github.com/stretchr/testify/assert"
)

func TestExtractOrderedJobSpecs_ValidDAG(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"build": {
				Steps: []models.Step{
					{Run: "echo build"},
				},
			},
			"test": {
				Needs: []string{"build"},
				Steps: []models.Step{
					{Run: "echo test"},
				},
			},
			"deploy": {
				Needs: []string{"build", "test"},
				Steps: []models.Step{
					{Run: "echo deploy"},
				},
			},
		},
	}

	specs, err := ExtractOrderedJobSpecs(workflow)
	assert.NoError(t, err)
	assert.Len(t, specs, 3)

	// Build a position map
	positions := make(map[string]int)
	for i, spec := range specs {
		positions[spec.JobID] = i
	}

	// Assert ordering: build must come before test, test before deploy
	assert.Less(t, positions["build"], positions["test"])
	assert.Less(t, positions["test"], positions["deploy"])
	assert.Less(t, positions["build"], positions["deploy"])
}

func TestExtractOrderedJobSpecs_UnknownDependency(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"test": {
				Needs: []string{"build"},
				Steps: []models.Step{
					{Run: "echo test"},
				},
			},
		},
	}

	_, err := ExtractOrderedJobSpecs(workflow)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "unknown dependency")
	assert.Contains(t, err.Error(), "build")
}

func TestExtractOrderedJobSpecs_SimpleCycle(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"a": {
				Needs: []string{"b"},
				Steps: []models.Step{
					{Run: "echo a"},
				},
			},
			"b": {
				Needs: []string{"a"},
				Steps: []models.Step{
					{Run: "echo b"},
				},
			},
		},
	}

	_, err := ExtractOrderedJobSpecs(workflow)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cycle detected")
}

func TestExtractOrderedJobSpecs_SelfCycle(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"a": {
				Needs: []string{"a"},
				Steps: []models.Step{
					{Run: "echo a"},
				},
			},
		},
	}

	_, err := ExtractOrderedJobSpecs(workflow)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cycle detected")
}

func TestExtractOrderedJobSpecs_ComplexDAG(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"a": {
				Steps: []models.Step{
					{Run: "echo a"},
				},
			},
			"b": {
				Needs: []string{"a"},
				Steps: []models.Step{
					{Run: "echo b"},
				},
			},
			"c": {
				Needs: []string{"b"},
				Steps: []models.Step{
					{Run: "echo c"},
				},
			},
			"d": {
				Needs: []string{"c", "a"},
				Steps: []models.Step{
					{Run: "echo d"},
				},
			},
			"e": {
				Needs: []string{"d", "b"},
				Steps: []models.Step{
					{Run: "echo e"},
				},
			},
		},
	}

	specs, err := ExtractOrderedJobSpecs(workflow)
	assert.NoError(t, err)
	assert.Len(t, specs, 5)

	// Build a position map
	positions := make(map[string]int)
	for i, spec := range specs {
		positions[spec.JobID] = i
	}

	// Verify topological order
	assert.Less(t, positions["a"], positions["b"])
	assert.Less(t, positions["b"], positions["c"])
	assert.Less(t, positions["c"], positions["d"])
	assert.Less(t, positions["a"], positions["d"])
	assert.Less(t, positions["d"], positions["e"])
	assert.Less(t, positions["b"], positions["e"])
}

func TestExtractOrderedJobSpecs_ComplexCycle(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"a": {
				Needs: []string{"e"},
				Steps: []models.Step{
					{Run: "echo a"},
				},
			},
			"b": {
				Needs: []string{"a"},
				Steps: []models.Step{
					{Run: "echo b"},
				},
			},
			"c": {
				Needs: []string{"b"},
				Steps: []models.Step{
					{Run: "echo c"},
				},
			},
			"d": {
				Needs: []string{"c", "a"},
				Steps: []models.Step{
					{Run: "echo d"},
				},
			},
			"e": {
				Needs: []string{"d", "b"},
				Steps: []models.Step{
					{Run: "echo e"},
				},
			},
		},
	}

	_, err := ExtractOrderedJobSpecs(workflow)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "cycle detected")
}

func TestExtractOrderedJobSpecs_EmptyNeeds(t *testing.T) {
	workflow := &models.Workflow{
		Name: "test-workflow",
		Jobs: map[string]models.WorkflowJob{
			"build": {
				Container: "golang:1.21",
				Env:       map[string]string{"GO_ENV": "test"},
				Steps: []models.Step{
					{Run: "go build"},
				},
			},
			"test": {
				Needs:     []string{"build"},
				Container: "golang:1.21",
				Steps: []models.Step{
					{Run: "go test"},
				},
			},
		},
	}

	specs, err := ExtractOrderedJobSpecs(workflow)
	assert.NoError(t, err)
	assert.Len(t, specs, 2)

	// Build must come before test
	positions := make(map[string]int)
	for i, spec := range specs {
		positions[spec.JobID] = i
		assert.NotEmpty(t, spec.Steps)
	}
	assert.Less(t, positions["build"], positions["test"])
}
