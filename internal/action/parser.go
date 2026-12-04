package action

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/phathdt/buller/internal/models"
	"gopkg.in/yaml.v3"
)

// ParseActionYAML reads action.yml (or action.yaml as a fallback) from
// actionDir, unmarshals the content into a models.Action, applies default
// values, and returns the result.
//
// An error is returned if neither file exists or if parsing fails.
func ParseActionYAML(actionDir string) (*models.Action, error) {
	data, err := readActionFile(actionDir)
	if err != nil {
		return nil, err
	}

	var action models.Action
	if err := yaml.Unmarshal(data, &action); err != nil {
		return nil, fmt.Errorf("unmarshal action YAML in %s: %w", actionDir, err)
	}

	action.ApplyDefaults()
	return &action, nil
}

// readActionFile tries action.yml then action.yaml inside actionDir and
// returns the raw bytes of whichever file exists first.
func readActionFile(actionDir string) ([]byte, error) {
	for _, name := range []string{"action.yml", "action.yaml"} {
		p := filepath.Join(actionDir, name)
		data, err := os.ReadFile(p)
		if err == nil {
			return data, nil
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
	}
	return nil, fmt.Errorf("no action.yml or action.yaml found in %s", actionDir)
}
