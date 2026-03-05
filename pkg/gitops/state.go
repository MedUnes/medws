package gitops

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// StateLoader reads node state from the git repository.
type StateLoader struct {
	repoDir string
}

// NewStateLoader creates a new state loader.
func NewStateLoader(repoDir string) *StateLoader {
	return &StateLoader{repoDir: repoDir}
}

// LoadNodeState reads the deployments manifest for a specific node.
// Looks in: nodes/<hostname>/deployments.yaml (preferred)
// Falls back to: nodes/<hostname>/state.yaml (legacy)
func (l *StateLoader) LoadNodeState(hostname string) (*NodeState, error) {
	// Try deployments.yaml first (preferred)
	statePath := filepath.Join(l.repoDir, "nodes", hostname, "deployments.yaml")

	data, err := os.ReadFile(statePath)
	if err != nil {
		if os.IsNotExist(err) {
			// Fall back to state.yaml (legacy)
			statePath = filepath.Join(l.repoDir, "nodes", hostname, "state.yaml")
			data, err = os.ReadFile(statePath)
			if err != nil {
				if os.IsNotExist(err) {
					return nil, fmt.Errorf("no manifest file for node %s (tried deployments.yaml and state.yaml)", hostname)
				}
				return nil, fmt.Errorf("failed to read manifest file: %w", err)
			}
		} else {
			return nil, fmt.Errorf("failed to read manifest file: %w", err)
		}
	}

	var state NodeState
	if err := yaml.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("failed to parse manifest file: %w", err)
	}

	// Validate
	if err := l.validateState(&state); err != nil {
		return nil, err
	}

	return &state, nil
}

// validateState checks that the state is valid.
func (l *StateLoader) validateState(state *NodeState) error {
	if state.Node == "" {
		return fmt.Errorf("state.node is required")
	}

	for i, d := range state.Deployments {
		if d.Project == "" {
			return fmt.Errorf("deployments[%d].project is required", i)
		}
		if d.Environment == "" {
			return fmt.Errorf("deployments[%d].environment is required", i)
		}
		if len(d.ComposeFiles) == 0 {
			return fmt.Errorf("deployments[%d].compose_files is required", i)
		}

		// Verify compose files exist
		for _, cf := range d.ComposeFiles {
			path := filepath.Join(l.repoDir, cf)
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("deployments[%d].compose_files: %s not found", i, cf)
			}
		}
	}

	return nil
}

// ResolveComposeFiles converts relative paths to absolute paths.
func (l *StateLoader) ResolveComposeFiles(deployment Deployment) []string {
	resolved := make([]string, len(deployment.ComposeFiles))
	for i, cf := range deployment.ComposeFiles {
		resolved[i] = filepath.Join(l.repoDir, cf)
	}
	return resolved
}

// GetWorkDir returns the working directory for a deployment.
// This is the directory containing the first compose file.
func (l *StateLoader) GetWorkDir(deployment Deployment) string {
	if len(deployment.ComposeFiles) == 0 {
		return l.repoDir
	}
	return filepath.Dir(filepath.Join(l.repoDir, deployment.ComposeFiles[0]))
}
