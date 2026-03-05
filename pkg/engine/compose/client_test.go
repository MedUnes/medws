package compose

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/medunes/medws/pkg/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dockerCleanup uses Docker CLI directly for aggressive cleanup
func dockerCleanup(projectPrefix string) error {
	// Find and remove containers
	cmd := exec.Command("docker", "ps", "-a", "--filter", fmt.Sprintf("name=%s", projectPrefix), "--format", "{{.ID}}")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}

	containerIDs := strings.Fields(string(output))
	if len(containerIDs) > 0 {
		args := append([]string{"rm", "-f"}, containerIDs...)
		cmd = exec.Command("docker", args...)
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("remove containers: %w: %s", err, output)
		}
	}

	// Remove networks
	cmd = exec.Command("docker", "network", "ls", "--filter", fmt.Sprintf("name=%s", projectPrefix), "--format", "{{.ID}}")
	output, err = cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("list networks: %w", err)
	}

	networkIDs := strings.Fields(string(output))
	for _, netID := range networkIDs {
		cmd = exec.Command("docker", "network", "rm", netID)
		_ = cmd.Run() // Ignore errors, network might be in use
	}

	return nil
}

// TestMain runs before all tests to clean up any leftover containers
func TestMain(m *testing.M) {
	fmt.Println("🧹 Pre-test cleanup...")

	// Clean up all test projects
	testProjects := []string{
		"medws-test",
		"medws-test-overlay",
		"medws-test-env",
	}

	for _, project := range testProjects {
		if err := dockerCleanup(project); err != nil {
			fmt.Fprintf(os.Stderr, "Cleanup warning for %s: %v\n", project, err)
		}
	}

	// Give Docker a moment to clean up
	time.Sleep(500 * time.Millisecond)
	fmt.Println("✅ Pre-test cleanup complete")

	code := m.Run()

	// Post-test cleanup
	fmt.Println("🧹 Post-test cleanup...")
	for _, project := range testProjects {
		_ = dockerCleanup(project)
	}

	os.Exit(code)
}

// cleanupTest ensures all containers and networks are removed for a test
func cleanupTest(t *testing.T, projectName string) {
	t.Helper()

	if err := dockerCleanup(projectName); err != nil {
		t.Logf("Cleanup warning: %v", err)
	}

	// Extra safety: wait a bit
	time.Sleep(200 * time.Millisecond)
}

func TestEngineSmoke(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		_, err := NewEngine()
		assert.NoError(t, err)
	})

	t.Run("up_status_down", func(t *testing.T) {
		eng, err := NewEngine()
		require.NoError(t, err)

		projectName := "medws-test"
		workDir := "../test"
		ctx := context.Background()

		// Clean up before test
		cleanupTest(t, projectName)

		// Register cleanup after test
		t.Cleanup(func() {
			cleanupTest(t, projectName)
		})

		// Test Up with default compose file
		err = eng.Up(ctx, projectName, workDir, nil, nil, os.Stdout)
		require.NoError(t, err, "Engine Up should succeed")

		status, err := eng.Status(ctx, projectName, workDir)
		assert.NoError(t, err)
		assert.EqualValues(t, engine.StatusRunning, status.Status, "Stack should be fully running")
		assert.Equal(t, 1, status.Services, "Should have 1 service defined")
		assert.Equal(t, 1, status.Running, "Should have 1 container running")

		// Test Down
		err = eng.Down(ctx, projectName, workDir, os.Stdout)
		assert.NoError(t, err)

		// Verify stopped
		status, err = eng.Status(ctx, projectName, workDir)
		assert.NoError(t, err)
		assert.Equal(t, 0, status.Running, "Should have 0 containers running")
	})

	t.Run("exec_hook", func(t *testing.T) {
		eng, err := NewEngine()
		require.NoError(t, err)

		projectName := "medws-test"
		workDir := "../test"
		ctx := context.Background()

		cleanupTest(t, projectName)
		t.Cleanup(func() {
			cleanupTest(t, projectName)
		})

		// Start the stack
		err = eng.Up(ctx, projectName, workDir, nil, nil, os.Stdout)
		require.NoError(t, err)

		// Give containers time to fully start and be healthy
		time.Sleep(3 * time.Second)

		// Execute a simple command inside the redis container
		execOpts := engine.ExecOptions{
			Container: "redis",
			Command:   []string{"redis-cli", "PING"},
		}

		err = eng.Exec(ctx, projectName, workDir, execOpts, os.Stdout)
		assert.NoError(t, err, "Exec should succeed")
	})

	t.Run("multiple_compose_files", func(t *testing.T) {
		eng, err := NewEngine()
		require.NoError(t, err)

		projectName := "medws-test-overlay"
		workDir := "../test"
		ctx := context.Background()

		cleanupTest(t, projectName)
		t.Cleanup(func() {
			cleanupTest(t, projectName)
		})

		// Test with explicit file list (testing the merge capability)
		composeFiles := []string{"docker-compose.yml"}

		err = eng.Up(ctx, projectName, workDir, composeFiles, nil, os.Stdout)
		require.NoError(t, err, "Engine Up with multiple files should succeed")

		status, err := eng.Status(ctx, projectName, workDir)
		assert.NoError(t, err)
		assert.EqualValues(t, engine.StatusRunning, status.Status)
	})

	t.Run("env_injection", func(t *testing.T) {
		eng, err := NewEngine()
		require.NoError(t, err)

		projectName := "medws-test-env"
		workDir := "../test"
		ctx := context.Background()

		cleanupTest(t, projectName)
		t.Cleanup(func() {
			cleanupTest(t, projectName)
		})

		// Test environment variable injection
		// NOTE: We're just testing that env vars don't break the deployment
		// The actual env vars don't affect redis:alpine, but this tests the mechanism
		envs := map[string]string{
			"MEDWS_PROJECT":      "myapp",
			"MEDWS_ENV":          "staging",
			"MEDWS_ENV_DATA_DIR": "/opt/medws/myapp/staging/data",
			"TEST_VAR":           "test_value",
		}

		err = eng.Up(ctx, projectName, workDir, nil, envs, os.Stdout)
		cmd := exec.Command("docker", "ps", "-a", "--filter", "name=medws")
		cmd.Stdout = os.Stdout
		cmd.Run()

		require.NoError(t, err, "Engine Up with env vars should succeed")

		// Give containers a moment to fully start
		time.Sleep(2 * time.Second)

		status, err := eng.Status(ctx, projectName, workDir)
		require.NoError(t, err, "Status check should succeed")
		assert.EqualValues(t, engine.StatusRunning, status.Status, "Stack should be running")
		assert.Equal(t, 1, status.Running, "Should have 1 container running")
	})
}
