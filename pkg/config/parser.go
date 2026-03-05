package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// ExtensionKey is the key used in docker-compose.yml for MedWS configuration
const ExtensionKey = "x-medws"

// composeFile represents the minimal structure needed to extract x-medws
type composeFile struct {
	Extensions map[string]any `yaml:",inline"`
}

// ParseFromFile extracts the x-medws configuration from a docker-compose.yml file.
// Returns nil config (not error) if x-medws block is not present.
func ParseFromFile(path string) (*MedWSConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read compose file %s: %w", path, err)
	}

	return Parse(data)
}

// Parse extracts the x-medws configuration from compose file content.
// Returns nil config (not error) if x-medws block is not present.
func Parse(data []byte) (*MedWSConfig, error) {
	// First, unmarshal to get the raw x-medws block
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	// Check if x-medws exists
	extRaw, exists := raw[ExtensionKey]
	if !exists {
		return nil, nil // No x-medws block - this is valid, just means no MedWS config
	}

	// Re-marshal the x-medws block and unmarshal into our struct
	extData, err := yaml.Marshal(extRaw)
	if err != nil {
		return nil, fmt.Errorf("failed to re-marshal %s block: %w", ExtensionKey, err)
	}

	var config MedWSConfig
	if err := yaml.Unmarshal(extData, &config); err != nil {
		return nil, fmt.Errorf("failed to parse %s block: %w", ExtensionKey, err)
	}

	return &config, nil
}

// ParseFromFiles extracts and merges x-medws configuration from multiple compose files.
// Later files override earlier ones (matching Docker Compose merge behavior).
// This supports the base + overlay pattern.
func ParseFromFiles(paths []string) (*MedWSConfig, error) {
	var merged *MedWSConfig

	for _, path := range paths {
		config, err := ParseFromFile(path)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}

		if config == nil {
			continue // No x-medws in this file
		}

		if merged == nil {
			merged = config
		} else {
			merged = mergeConfigs(merged, config)
		}
	}

	return merged, nil
}

// mergeConfigs merges two MedWSConfig, with 'overlay' taking precedence.
// This follows Docker Compose merge semantics.
func mergeConfigs(base, overlay *MedWSConfig) *MedWSConfig {
	result := *base // Start with a copy of base

	// Override API version if specified
	if overlay.APIVersion != "" {
		result.APIVersion = overlay.APIVersion
	}

	// Override registry if specified
	if overlay.Registry.Host != "" {
		result.Registry.Host = overlay.Registry.Host
	}
	if overlay.Registry.Repository != "" {
		result.Registry.Repository = overlay.Registry.Repository
	}

	// Merge host volumes (overlay adds/overrides by name)
	volumeMap := make(map[string]HostVolume)
	for _, v := range base.HostVolumes {
		volumeMap[v.Name] = v
	}
	for _, v := range overlay.HostVolumes {
		volumeMap[v.Name] = v
	}
	result.HostVolumes = make([]HostVolume, 0, len(volumeMap))
	for _, v := range volumeMap {
		result.HostVolumes = append(result.HostVolumes, v)
	}

	// Merge hooks (append, don't replace - allows adding env-specific hooks)
	result.Hooks.PostStart = append(result.Hooks.PostStart, overlay.Hooks.PostStart...)
	result.Hooks.PreStop = append(result.Hooks.PreStop, overlay.Hooks.PreStop...)

	return &result
}

// Validate checks that the MedWSConfig is valid and complete.
func (c *MedWSConfig) Validate() error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}

	// API version is recommended but not required
	// Registry is optional (some projects don't need dynamic image injection)

	// Validate host volumes
	for i, v := range c.HostVolumes {
		if v.Name == "" {
			return fmt.Errorf("host_volumes[%d]: name is required", i)
		}
		// Owner is optional - if not specified, we'll use current user
	}

	// Validate hooks
	for i, h := range c.Hooks.PostStart {
		if err := validateHook(h, fmt.Sprintf("hooks.post_start[%d]", i)); err != nil {
			return err
		}
	}
	for i, h := range c.Hooks.PreStop {
		if err := validateHook(h, fmt.Sprintf("hooks.pre_stop[%d]", i)); err != nil {
			return err
		}
	}

	return nil
}

func validateHook(h Hook, path string) error {
	if h.Container == "" {
		return fmt.Errorf("%s: container is required", path)
	}
	if len(h.Command) == 0 {
		return fmt.Errorf("%s: command is required", path)
	}
	return nil
}
