package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DefaultBaseDir is the root directory for all MedWS projects
const DefaultBaseDir = "/opt/medws"

// Compiler computes dynamic environment variables based on deployment context.
// This replaces all the sed/bash variable substitution logic.
type Compiler struct {
	baseDir string
}

// NewCompiler creates a new environment compiler.
func NewCompiler() *Compiler {
	return &Compiler{
		baseDir: DefaultBaseDir,
	}
}

// WithBaseDir sets a custom base directory (useful for testing).
func (c *Compiler) WithBaseDir(dir string) *Compiler {
	c.baseDir = dir
	return c
}

// CompileEnv computes all MEDWS_* environment variables.
//
// Parameters:
//   - project: The project name (e.g., "myapp")
//   - version: The image tag/version (e.g., "review-123-abc", "master-integration")
//   - registry: Optional registry config for computing MEDWS_APP_IMAGE
//
// This replaces logic like:
//
//	sed -i "s,#VERSION#,${VERSION},g" /opt/myapp/"${VERSION}/docker-compose.yml"
func (c *Compiler) CompileEnv(project, version string, registry *RegistryConfig) ComputedEnv {
	env := ComputedEnv{
		Project: project,
		Version: version,
		Env:     c.extractEnv(version),
		BaseDir: filepath.Join(c.baseDir, project),
		Node:    c.getHostname(),
	}

	// Compute paths
	env.EnvDir = filepath.Join(env.BaseDir, version)
	env.DataDir = filepath.Join(env.EnvDir, "data")

	// Compute image URI if registry is provided
	if registry != nil {
		env.AppImage = registry.FullImageURI(version)
	}

	return env
}

// extractEnv extracts the environment type from a version string.
// This replaces bash pattern matching like: [[ "${VERSION}" == *'review'* ]]
//
// Examples:
//   - "review-123-abc" → "review"
//   - "master-integration" → "integration"
//   - "staging" → "staging"
//   - "v1.2.3" → "production" (default for semver tags)
func (c *Compiler) extractEnv(version string) string {
	version = strings.ToLower(version)

	// Check for known patterns
	patterns := []struct {
		regex string
		env   string
	}{
		{`review`, "review"},
		{`integration`, "integration"},
		{`staging`, "staging"},
		{`^v?\d+\.\d+`, "production"}, // semver-like tags
	}

	for _, p := range patterns {
		matched, _ := regexp.MatchString(p.regex, version)
		if matched {
			return p.env
		}
	}

	// Default: use the version as-is for the env name
	return version
}

// getHostname returns the current machine's hostname.
func (c *Compiler) getHostname() string {
	hostname, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return hostname
}

// MergeEnvMaps merges multiple environment maps, later maps override earlier ones.
func MergeEnvMaps(maps ...map[string]string) map[string]string {
	result := make(map[string]string)
	for _, m := range maps {
		for k, v := range m {
			result[k] = v
		}
	}
	return result
}
