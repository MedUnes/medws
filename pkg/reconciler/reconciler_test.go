package reconciler

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/medunes/medws/pkg/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MockEngine implements engine.Orchestrator for testing
type MockEngine struct {
	UpCalls   []UpCall
	DownCalls []DownCall
	ExecCalls []ExecCall
	UpError   error
	DownError error
	ExecError error
}

type UpCall struct {
	Name         string
	WorkDir      string
	ComposeFiles []string
	Envs         map[string]string
}

type DownCall struct {
	Name    string
	WorkDir string
}

type ExecCall struct {
	ProjectName string
	WorkDir     string
	Opts        engine.ExecOptions
}

func (m *MockEngine) Up(ctx context.Context, name, workDir string, composeFiles []string, envs map[string]string, writer io.Writer) error {
	m.UpCalls = append(m.UpCalls, UpCall{
		Name:         name,
		WorkDir:      workDir,
		ComposeFiles: composeFiles,
		Envs:         envs,
	})
	return m.UpError
}

func (m *MockEngine) Down(ctx context.Context, name, workDir string, writer io.Writer) error {
	m.DownCalls = append(m.DownCalls, DownCall{Name: name, WorkDir: workDir})
	return m.DownError
}

func (m *MockEngine) Status(ctx context.Context, name, workDir string) (engine.StackStatus, error) {
	return engine.StackStatus{Name: name, Status: engine.StatusRunning}, nil
}

func (m *MockEngine) Exec(ctx context.Context, projectName, workDir string, opts engine.ExecOptions, writer io.Writer) error {
	m.ExecCalls = append(m.ExecCalls, ExecCall{
		ProjectName: projectName,
		WorkDir:     workDir,
		Opts:        opts,
	})
	return m.ExecError
}

func (m *MockEngine) ListProjects(ctx context.Context) ([]engine.ProjectInfo, error) {
	return nil, nil
}

func (m *MockEngine) Logs(ctx context.Context, projectName string, services []string, follow bool, tail int, writer io.Writer) error {
	return nil
}

func setupTestProject(t *testing.T, baseDir string) string {
	t.Helper()

	projectDir := filepath.Join(baseDir, "myapp")
	require.NoError(t, os.MkdirAll(projectDir, 0755))

	// Create base compose file with x-medws
	// Note: owner is omitted in tests because chown requires root privileges
	composeContent := `
x-medws:
  api_version: "medws.core/v1alpha1"
  registry:
    host: "registry.example.com"
    repository: "myorg/myapp"
  host_volumes:
    - name: "public"
    - name: "data"
  hooks:
    post_start:
      - name: "Always Run"
        container: "app"
        command: ["echo", "hello"]
      - name: "Review Only"
        container: "app"
        command: ["php", "artisan", "migrate"]
        conditions:
          environment: "*review*"

services:
  app:
    image: "${MEDWS_APP_IMAGE}"
    volumes:
      - public:/var/www/public
`
	require.NoError(t, os.WriteFile(
		filepath.Join(projectDir, "docker-compose.yml"),
		[]byte(composeContent),
		0644,
	))

	return projectDir
}

func TestReconciler_Reconcile_FullWorkflow(t *testing.T) {
	tmpDir := t.TempDir()
	projectDir := setupTestProject(t, tmpDir)

	mockEngine := &MockEngine{}
	output := &bytes.Buffer{}

	cfg := ReconcilerConfig{
		BaseDir:            tmpDir,
		DefaultComposeFile: "docker-compose.yml",
		OverlayPattern:     "compose.%s.yml",
	}

	reconciler := New(cfg, mockEngine, output)

	result := reconciler.Reconcile(context.Background(), DeployRequest{
		Project: "myapp",
		Version: "review-123",
	})

	// Should succeed
	require.NoError(t, result.Error)
	assert.True(t, result.Success)
	assert.Equal(t, PhaseComplete, result.Phase)

	// Should have computed env correctly
	assert.Equal(t, "myapp", result.ComputedEnv.Project)
	assert.Equal(t, "review-123", result.ComputedEnv.Version)
	assert.Equal(t, "review", result.ComputedEnv.Env)
	assert.Equal(t, "registry.example.com/myorg/myapp:review-123", result.ComputedEnv.AppImage)

	// Should have provisioned volumes
	assert.Len(t, result.VolumesProvisioned, 2)

	// Verify volume directories were created
	publicDir := filepath.Join(projectDir, "review-123", "data", "public")
	dataDir := filepath.Join(projectDir, "review-123", "data", "data")
	assert.DirExists(t, publicDir)
	assert.DirExists(t, dataDir)

	// Should have called engine.Up
	require.Len(t, mockEngine.UpCalls, 1)
	assert.Equal(t, "myapp", mockEngine.UpCalls[0].Name)
	assert.Equal(t, "registry.example.com/myorg/myapp:review-123", mockEngine.UpCalls[0].Envs["MEDWS_APP_IMAGE"])

	// Should have executed hooks
	// "Always Run" + "Review Only" (because env is "review")
	assert.Len(t, result.HooksExecuted, 2)
	assert.Contains(t, result.HooksExecuted, "Always Run")
	assert.Contains(t, result.HooksExecuted, "Review Only")
	assert.Empty(t, result.HooksSkipped)

	// Should have called engine.Exec twice
	require.Len(t, mockEngine.ExecCalls, 2)
}

func TestReconciler_Reconcile_ProductionSkipsReviewHooks(t *testing.T) {
	tmpDir := t.TempDir()
	setupTestProject(t, tmpDir)

	mockEngine := &MockEngine{}
	output := &bytes.Buffer{}

	cfg := ReconcilerConfig{
		BaseDir:            tmpDir,
		DefaultComposeFile: "docker-compose.yml",
		OverlayPattern:     "compose.%s.yml",
	}

	reconciler := New(cfg, mockEngine, output)

	// Deploy a production version (semver tag)
	result := reconciler.Reconcile(context.Background(), DeployRequest{
		Project: "myapp",
		Version: "v1.2.3",
	})

	require.NoError(t, result.Error)
	assert.True(t, result.Success)

	// Env should be "production"
	assert.Equal(t, "production", result.ComputedEnv.Env)

	// Only "Always Run" should execute, "Review Only" should be skipped
	assert.Len(t, result.HooksExecuted, 1)
	assert.Contains(t, result.HooksExecuted, "Always Run")
	assert.Len(t, result.HooksSkipped, 1)
	assert.Contains(t, result.HooksSkipped, "Review Only")
}

func TestReconciler_Reconcile_DryRun(t *testing.T) {
	tmpDir := t.TempDir()
	setupTestProject(t, tmpDir)

	mockEngine := &MockEngine{}
	output := &bytes.Buffer{}

	cfg := ReconcilerConfig{
		BaseDir:            tmpDir,
		DefaultComposeFile: "docker-compose.yml",
		OverlayPattern:     "compose.%s.yml",
		DryRun:             true,
	}

	reconciler := New(cfg, mockEngine, output)

	result := reconciler.Reconcile(context.Background(), DeployRequest{
		Project: "myapp",
		Version: "review-456",
		DryRun:  true,
	})

	require.NoError(t, result.Error)
	assert.True(t, result.Success)

	// Engine should NOT have been called in dry-run mode
	assert.Empty(t, mockEngine.UpCalls)
	assert.Empty(t, mockEngine.ExecCalls)

	// But hooks should be reported as "executed" (simulated)
	assert.Len(t, result.HooksExecuted, 2)

	// Output should contain dry-run messages
	assert.Contains(t, output.String(), "[DRY-RUN]")
}

func TestReconciler_Reconcile_MissingComposeFile(t *testing.T) {
	tmpDir := t.TempDir()
	// Don't create any files

	mockEngine := &MockEngine{}
	output := &bytes.Buffer{}

	cfg := ReconcilerConfig{
		BaseDir:            tmpDir,
		DefaultComposeFile: "docker-compose.yml",
	}

	reconciler := New(cfg, mockEngine, output)

	result := reconciler.Reconcile(context.Background(), DeployRequest{
		Project: "nonexistent",
		Version: "v1.0.0",
	})

	assert.False(t, result.Success)
	assert.Error(t, result.Error)
	assert.Contains(t, result.Error.Error(), "not found")
}

func TestReconciler_Reconcile_WithEnvOverrides(t *testing.T) {
	tmpDir := t.TempDir()
	setupTestProject(t, tmpDir)

	mockEngine := &MockEngine{}
	output := &bytes.Buffer{}

	cfg := ReconcilerConfig{
		BaseDir:            tmpDir,
		DefaultComposeFile: "docker-compose.yml",
	}

	reconciler := New(cfg, mockEngine, output)

	result := reconciler.Reconcile(context.Background(), DeployRequest{
		Project: "myapp",
		Version: "review-789",
		EnvOverrides: map[string]string{
			"CUSTOM_VAR":      "custom_value",
			"MEDWS_APP_IMAGE": "override-image:latest", // Override computed value
		},
	})

	require.NoError(t, result.Error)

	// Engine should receive merged env with overrides taking precedence
	require.Len(t, mockEngine.UpCalls, 1)
	assert.Equal(t, "custom_value", mockEngine.UpCalls[0].Envs["CUSTOM_VAR"])
	assert.Equal(t, "override-image:latest", mockEngine.UpCalls[0].Envs["MEDWS_APP_IMAGE"])
}

func TestReconciler_Reconcile_NoMedWSConfig(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a simple compose file WITHOUT x-medws
	projectDir := filepath.Join(tmpDir, "simple")
	require.NoError(t, os.MkdirAll(projectDir, 0755))

	composeContent := `
services:
  web:
    image: nginx:latest
`
	require.NoError(t, os.WriteFile(
		filepath.Join(projectDir, "docker-compose.yml"),
		[]byte(composeContent),
		0644,
	))

	mockEngine := &MockEngine{}
	output := &bytes.Buffer{}

	cfg := ReconcilerConfig{
		BaseDir:            tmpDir,
		DefaultComposeFile: "docker-compose.yml",
	}

	reconciler := New(cfg, mockEngine, output)

	result := reconciler.Reconcile(context.Background(), DeployRequest{
		Project: "simple",
		Version: "latest",
	})

	// Should still succeed - x-medws is optional
	require.NoError(t, result.Error)
	assert.True(t, result.Success)
	assert.Nil(t, result.Config) // No x-medws config

	// Engine should still be called
	require.Len(t, mockEngine.UpCalls, 1)
}

func TestFileDiscovery_DiscoverFiles(t *testing.T) {
	tmpDir := t.TempDir()

	// Create test files
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "docker-compose.yml"), []byte("services: {}"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "compose.review.yml"), []byte("services: {}"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "compose.staging.yml"), []byte("services: {}"), 0644))

	cfg := ReconcilerConfig{
		DefaultComposeFile: "docker-compose.yml",
		OverlayPattern:     "compose.%s.yml",
	}
	discovery := NewFileDiscovery(cfg)

	t.Run("base only", func(t *testing.T) {
		files, err := discovery.DiscoverFiles(tmpDir, "production", "")
		require.NoError(t, err)
		assert.Len(t, files, 1)
		assert.Contains(t, files[0], "docker-compose.yml")
	})

	t.Run("base + env overlay", func(t *testing.T) {
		files, err := discovery.DiscoverFiles(tmpDir, "review", "")
		require.NoError(t, err)
		assert.Len(t, files, 2)
		assert.Contains(t, files[1], "compose.review.yml")
	})

	t.Run("base + env + node overlay", func(t *testing.T) {
		// Create node overlay
		require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "compose.vm1.yml"), []byte("services: {}"), 0644))

		files, err := discovery.DiscoverFiles(tmpDir, "staging", "vm1")
		require.NoError(t, err)
		assert.Len(t, files, 3)
	})
}
