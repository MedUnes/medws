package gitops

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/medunes/medws/pkg/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockEngine for testing
type mockEngine struct {
	upCalls   []string
	execCalls []string
	projects  []engine.ProjectInfo
}

func (m *mockEngine) Up(ctx context.Context, name, workDir string, composeFiles []string, envs map[string]string, writer io.Writer) error {
	m.upCalls = append(m.upCalls, name)
	return nil
}
func (m *mockEngine) Down(ctx context.Context, name, workDir string, writer io.Writer) error {
	return nil
}
func (m *mockEngine) Status(ctx context.Context, name, workDir string) (engine.StackStatus, error) {
	return engine.StackStatus{}, nil
}
func (m *mockEngine) Exec(ctx context.Context, projectName, workDir string, opts engine.ExecOptions, writer io.Writer) error {
	m.execCalls = append(m.execCalls, opts.Container)
	return nil
}
func (m *mockEngine) ListProjects(ctx context.Context) ([]engine.ProjectInfo, error) {
	return m.projects, nil
}
func (m *mockEngine) Logs(ctx context.Context, projectName string, services []string, follow bool, tail int, writer io.Writer) error {
	return nil
}

func TestDeployment_IsEnabled(t *testing.T) {
	t.Run("default is enabled", func(t *testing.T) {
		d := Deployment{Project: "test", Environment: "prod"}
		assert.True(t, d.IsEnabled())
	})

	t.Run("explicitly enabled", func(t *testing.T) {
		enabled := true
		d := Deployment{Project: "test", Environment: "prod", Enabled: &enabled}
		assert.True(t, d.IsEnabled())
	})

	t.Run("explicitly disabled", func(t *testing.T) {
		enabled := false
		d := Deployment{Project: "test", Environment: "prod", Enabled: &enabled}
		assert.False(t, d.IsEnabled())
	})
}

func TestDeployment_GetImageTag(t *testing.T) {
	t.Run("defaults to environment", func(t *testing.T) {
		d := Deployment{Project: "test", Environment: "review-123"}
		assert.Equal(t, "review-123", d.GetImageTag())
	})

	t.Run("uses explicit image_tag", func(t *testing.T) {
		d := Deployment{Project: "test", Environment: "review-123", ImageTag: "v1.2.3"}
		assert.Equal(t, "v1.2.3", d.GetImageTag())
	})
}

func TestDeployment_DeploymentKey(t *testing.T) {
	d := Deployment{Project: "myapp", Environment: "staging"}
	assert.Equal(t, "myapp/staging", d.DeploymentKey())
}

func TestStateLoader_LoadNodeState(t *testing.T) {
	tmpDir := t.TempDir()

	// Create directory structure
	nodeDir := filepath.Join(tmpDir, "nodes", "vm1.example.com")
	require.NoError(t, os.MkdirAll(nodeDir, 0755))

	// Create a project with compose file
	projectDir := filepath.Join(tmpDir, "base-projects", "myapp")
	require.NoError(t, os.MkdirAll(projectDir, 0755))
	require.NoError(t, os.WriteFile(
		filepath.Join(projectDir, "docker-compose.yml"),
		[]byte("services: {}"),
		0644,
	))

	// Create deployments.yaml (preferred name)
	stateContent := `
api_version: medws.gitops/v1
node: vm1.example.com
deployments:
  - project: myapp
    environment: integration
    compose_files:
      - base-projects/myapp/docker-compose.yml
  - project: myapp
    environment: review-123
    compose_files:
      - base-projects/myapp/docker-compose.yml
    image_tag: feature-branch
    env_overrides:
      DEBUG: "true"
`
	// Use state.yaml (legacy name) to test backward compatibility
	require.NoError(t, os.WriteFile(
		filepath.Join(nodeDir, "state.yaml"),
		[]byte(stateContent),
		0644,
	))

	loader := NewStateLoader(tmpDir)

	state, err := loader.LoadNodeState("vm1.example.com")
	require.NoError(t, err)

	assert.Equal(t, "vm1.example.com", state.Node)
	assert.Len(t, state.Deployments, 2)

	// First deployment
	assert.Equal(t, "myapp", state.Deployments[0].Project)
	assert.Equal(t, "integration", state.Deployments[0].Environment)
	assert.Equal(t, "integration", state.Deployments[0].GetImageTag())

	// Second deployment with overrides
	assert.Equal(t, "review-123", state.Deployments[1].Environment)
	assert.Equal(t, "feature-branch", state.Deployments[1].GetImageTag())
	assert.Equal(t, "true", state.Deployments[1].EnvOverrides["DEBUG"])
}

func TestStateLoader_LoadNodeState_MissingNode(t *testing.T) {
	tmpDir := t.TempDir()
	loader := NewStateLoader(tmpDir)

	_, err := loader.LoadNodeState("nonexistent.example.com")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "no manifest file")
}

func TestStateLoader_ResolveComposeFiles(t *testing.T) {
	loader := NewStateLoader("/var/lib/medws/repo")

	deployment := Deployment{
		ComposeFiles: []string{
			"base-projects/myapp/docker-compose.yml",
			"base-projects/myapp/compose.review.yml",
		},
	}

	resolved := loader.ResolveComposeFiles(deployment)

	assert.Equal(t, "/var/lib/medws/repo/base-projects/myapp/docker-compose.yml", resolved[0])
	assert.Equal(t, "/var/lib/medws/repo/base-projects/myapp/compose.review.yml", resolved[1])
}

func TestController_Trigger(t *testing.T) {
	// Just test that trigger doesn't block
	cfg := DefaultControllerConfig()
	cfg.LocalRepoDir = t.TempDir()

	eng := &mockEngine{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	ctrl := &Controller{
		config:    cfg,
		engine:    eng,
		logger:    logger,
		triggerCh: make(chan struct{}, 1),
	}

	// First trigger should succeed
	ctrl.Trigger()

	// Second trigger should not block (buffer of 1)
	ctrl.Trigger()

	// Channel should have exactly one message
	select {
	case <-ctrl.triggerCh:
		// OK
	default:
		t.Fatal("expected trigger in channel")
	}
}
