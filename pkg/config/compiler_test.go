package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCompiler_CompileEnv(t *testing.T) {
	compiler := NewCompiler().WithBaseDir("/opt/medws")

	tests := []struct {
		name     string
		project  string
		version  string
		registry *RegistryConfig
		want     ComputedEnv
	}{
		{
			name:    "review app",
			project: "myapp",
			version: "review-123-abc",
			registry: &RegistryConfig{
				Host:       "scm.example.com:5050",
				Repository: "software-engineering/myapp",
			},
			want: ComputedEnv{
				Project:  "myapp",
				Version:  "review-123-abc",
				Env:      "review",
				BaseDir:  "/opt/medws/myapp",
				EnvDir:   "/opt/medws/myapp/review-123-abc",
				DataDir:  "/opt/medws/myapp/review-123-abc/data",
				AppImage: "scm.example.com:5050/software-engineering/myapp:review-123-abc",
			},
		},
		{
			name:    "integration",
			project: "myapp",
			version: "master-integration",
			registry: &RegistryConfig{
				Host:       "registry.example.com",
				Repository: "myorg/myapp",
			},
			want: ComputedEnv{
				Project:  "myapp",
				Version:  "master-integration",
				Env:      "integration",
				BaseDir:  "/opt/medws/myapp",
				EnvDir:   "/opt/medws/myapp/master-integration",
				DataDir:  "/opt/medws/myapp/master-integration/data",
				AppImage: "registry.example.com/myorg/myapp:master-integration",
			},
		},
		{
			name:     "production semver",
			project:  "myapp",
			version:  "v1.2.3",
			registry: nil, // No registry
			want: ComputedEnv{
				Project:  "myapp",
				Version:  "v1.2.3",
				Env:      "production",
				BaseDir:  "/opt/medws/myapp",
				EnvDir:   "/opt/medws/myapp/v1.2.3",
				DataDir:  "/opt/medws/myapp/v1.2.3/data",
				AppImage: "",
			},
		},
		{
			name:    "staging",
			project: "myapp",
			version: "staging",
			want: ComputedEnv{
				Project: "myapp",
				Version: "staging",
				Env:     "staging",
				BaseDir: "/opt/medws/myapp",
				EnvDir:  "/opt/medws/myapp/staging",
				DataDir: "/opt/medws/myapp/staging/data",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := compiler.CompileEnv(tt.project, tt.version, tt.registry)

			// Check all fields except Node (which is dynamic)
			assert.Equal(t, tt.want.Project, got.Project)
			assert.Equal(t, tt.want.Version, got.Version)
			assert.Equal(t, tt.want.Env, got.Env)
			assert.Equal(t, tt.want.BaseDir, got.BaseDir)
			assert.Equal(t, tt.want.EnvDir, got.EnvDir)
			assert.Equal(t, tt.want.DataDir, got.DataDir)
			assert.Equal(t, tt.want.AppImage, got.AppImage)
			assert.NotEmpty(t, got.Node) // Node should be set to hostname
		})
	}
}

func TestComputedEnv_ToMap(t *testing.T) {
	env := ComputedEnv{
		Project:  "myapp",
		Env:      "review",
		Version:  "review-123",
		BaseDir:  "/opt/medws/myapp",
		EnvDir:   "/opt/medws/myapp/review-123",
		DataDir:  "/opt/medws/myapp/review-123/data",
		AppImage: "registry.example.com/myapp:review-123",
		Node:     "vm1.example.com",
	}

	m := env.ToMap()

	assert.Equal(t, "myapp", m["MEDWS_PROJECT"])
	assert.Equal(t, "review", m["MEDWS_ENV"])
	assert.Equal(t, "review-123", m["MEDWS_VERSION"])
	assert.Equal(t, "/opt/medws/myapp", m["MEDWS_BASE_DIR"])
	assert.Equal(t, "/opt/medws/myapp/review-123", m["MEDWS_ENV_DIR"])
	assert.Equal(t, "/opt/medws/myapp/review-123/data", m["MEDWS_ENV_DATA_DIR"])
	assert.Equal(t, "registry.example.com/myapp:review-123", m["MEDWS_APP_IMAGE"])
	assert.Equal(t, "vm1.example.com", m["MEDWS_NODE"])
}

func TestMergeEnvMaps(t *testing.T) {
	base := map[string]string{
		"A": "1",
		"B": "2",
	}
	overlay := map[string]string{
		"B": "override",
		"C": "3",
	}

	result := MergeEnvMaps(base, overlay)

	assert.Equal(t, "1", result["A"])
	assert.Equal(t, "override", result["B"])
	assert.Equal(t, "3", result["C"])
}
