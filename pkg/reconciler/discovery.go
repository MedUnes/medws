package reconciler

import (
	"fmt"
	"os"
	"path/filepath"
)

// FileDiscovery handles locating compose files for a deployment.
type FileDiscovery struct {
	config ReconcilerConfig
}

// NewFileDiscovery creates a new file discovery instance.
func NewFileDiscovery(cfg ReconcilerConfig) *FileDiscovery {
	return &FileDiscovery{config: cfg}
}

// DiscoverFiles returns the ordered list of compose files to load.
// Files are returned in merge order: base first, then overlays.
//
// Discovery rules:
// 1. Always include the base compose file if it exists
// 2. Add environment overlay if it exists (compose.<env>.yml)
// 3. Add node-specific overlay if it exists (compose.<node>.yml)
//
// The environment is extracted from the version string using the compiler.
func (d *FileDiscovery) DiscoverFiles(projectDir, env, node string) ([]string, error) {
	var files []string

	// Base compose file (required)
	baseFile := filepath.Join(projectDir, d.config.DefaultComposeFile)
	if !fileExists(baseFile) {
		return nil, fmt.Errorf("base compose file not found: %s", baseFile)
	}
	files = append(files, baseFile)

	// Environment overlay (optional)
	if env != "" {
		envOverlay := filepath.Join(projectDir, fmt.Sprintf(d.config.OverlayPattern, env))
		if fileExists(envOverlay) {
			files = append(files, envOverlay)
		}
	}

	// Node-specific overlay (optional)
	if node != "" {
		nodeOverlay := filepath.Join(projectDir, fmt.Sprintf(d.config.OverlayPattern, node))
		if fileExists(nodeOverlay) {
			files = append(files, nodeOverlay)
		}
	}

	return files, nil
}

// DiscoverProjectDir returns the project directory path.
// For now this is simple: baseDir/project
// Future: could support infrastructure repo structure.
func (d *FileDiscovery) DiscoverProjectDir(project string) string {
	return filepath.Join(d.config.BaseDir, project)
}

// fileExists checks if a file exists and is not a directory.
func fileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}
