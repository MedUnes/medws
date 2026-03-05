package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		want    *MedWSConfig
		wantErr bool
	}{
		{
			name: "full config",
			yaml: `
x-medws:
  api_version: "medws.core/v1alpha1"
  registry:
    host: "scm.example.com:5050"
    repository: "software-engineering/commiters/myapp/myapp"
  host_volumes:
    - name: "public"
      owner: "1000:1000"
    - name: "mysql_data"
      owner: "999:999"
  hooks:
    post_start:
      - name: "Migrate DB"
        container: "php-fpm"
        command: ["php", "artisan", "migrate:fresh", "--force"]
        user: "1000:1000"
        conditions:
          environment: "*review*"

services:
  php-fpm:
    image: "${MEDWS_APP_IMAGE}"
`,
			want: &MedWSConfig{
				APIVersion: "medws.core/v1alpha1",
				Registry: RegistryConfig{
					Host:       "scm.example.com:5050",
					Repository: "software-engineering/commiters/myapp/myapp",
				},
				HostVolumes: []HostVolume{
					{Name: "public", Owner: "1000:1000"},
					{Name: "mysql_data", Owner: "999:999"},
				},
				Hooks: HooksConfig{
					PostStart: []Hook{
						{
							Name:      "Migrate DB",
							Container: "php-fpm",
							Command:   []string{"php", "artisan", "migrate:fresh", "--force"},
							User:      "1000:1000",
							Conditions: Conditions{
								Environment: "*review*",
							},
						},
					},
				},
			},
		},
		{
			name: "no x-medws block",
			yaml: `
services:
  web:
    image: nginx
`,
			want: nil, // No error, just nil config
		},
		{
			name: "minimal config",
			yaml: `
x-medws:
  api_version: "v1"
`,
			want: &MedWSConfig{
				APIVersion: "v1",
			},
		},
		{
			name:    "invalid yaml",
			yaml:    `x-medws: [invalid`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.yaml))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseFromFile(t *testing.T) {
	// Create a temp file with valid config
	tmpDir := t.TempDir()
	composePath := filepath.Join(tmpDir, "docker-compose.yml")

	content := `
x-medws:
  api_version: "v1"
  registry:
    host: "registry.example.com"
    repository: "myorg/myapp"
`
	err := os.WriteFile(composePath, []byte(content), 0644)
	require.NoError(t, err)

	config, err := ParseFromFile(composePath)
	require.NoError(t, err)
	require.NotNil(t, config)
	assert.Equal(t, "v1", config.APIVersion)
	assert.Equal(t, "registry.example.com", config.Registry.Host)
}

func TestParseFromFiles_Merge(t *testing.T) {
	tmpDir := t.TempDir()

	// Base config
	basePath := filepath.Join(tmpDir, "docker-compose.yml")
	baseContent := `
x-medws:
  api_version: "v1"
  registry:
    host: "registry.example.com"
    repository: "myorg/myapp"
  host_volumes:
    - name: "public"
      owner: "1000:1000"
  hooks:
    post_start:
      - name: "Always run"
        container: "app"
        command: ["echo", "base"]
`
	require.NoError(t, os.WriteFile(basePath, []byte(baseContent), 0644))

	// Overlay config (adds review-specific hook)
	overlayPath := filepath.Join(tmpDir, "compose.review.yml")
	overlayContent := `
x-medws:
  host_volumes:
    - name: "mysql_data"
      owner: "999:999"
  hooks:
    post_start:
      - name: "Migrate for review"
        container: "app"
        command: ["php", "artisan", "migrate"]
        conditions:
          environment: "*review*"
`
	require.NoError(t, os.WriteFile(overlayPath, []byte(overlayContent), 0644))

	// Parse and merge
	config, err := ParseFromFiles([]string{basePath, overlayPath})
	require.NoError(t, err)
	require.NotNil(t, config)

	// Check merge results
	assert.Equal(t, "v1", config.APIVersion)
	assert.Equal(t, "registry.example.com", config.Registry.Host)
	assert.Len(t, config.HostVolumes, 2)
	assert.Len(t, config.Hooks.PostStart, 2) // Base + overlay
}

func TestRegistryConfig_FullImageURI(t *testing.T) {
	tests := []struct {
		name     string
		registry RegistryConfig
		version  string
		want     string
	}{
		{
			name: "full uri",
			registry: RegistryConfig{
				Host:       "scm.example.com:5050",
				Repository: "software-engineering/commiters/myapp/myapp",
			},
			version: "review-123",
			want:    "scm.example.com:5050/software-engineering/commiters/myapp/myapp:review-123",
		},
		{
			name:     "empty registry",
			registry: RegistryConfig{},
			version:  "v1.0.0",
			want:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.registry.FullImageURI(tt.version)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMedWSConfig_Validate(t *testing.T) {
	tests := []struct {
		name    string
		config  *MedWSConfig
		wantErr bool
	}{
		{
			name:    "nil config",
			config:  nil,
			wantErr: true,
		},
		{
			name: "valid config",
			config: &MedWSConfig{
				HostVolumes: []HostVolume{
					{Name: "data", Owner: "1000:1000"},
				},
				Hooks: HooksConfig{
					PostStart: []Hook{
						{Container: "app", Command: []string{"echo", "ok"}},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "volume without name",
			config: &MedWSConfig{
				HostVolumes: []HostVolume{
					{Owner: "1000:1000"},
				},
			},
			wantErr: true,
		},
		{
			name: "hook without container",
			config: &MedWSConfig{
				Hooks: HooksConfig{
					PostStart: []Hook{
						{Command: []string{"echo"}},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "hook without command",
			config: &MedWSConfig{
				Hooks: HooksConfig{
					PostStart: []Hook{
						{Container: "app"},
					},
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
