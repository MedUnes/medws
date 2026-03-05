// Package system provides OS-level operations for MedWS.
package system

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// VolumeProvisioner handles pre-flight host volume setup.
// This replaces the dangerous:
//
//	mkdir -p /opt/myapp/"${VERSION}/data/public"
//	chmod -R 777 /opt/myapp/"${VERSION}/data"
//
// With secure, explicit ownership:
//
//	os.MkdirAll(path, 0755)
//	os.Chown(path, uid, gid)
type VolumeProvisioner struct {
	dryRun bool
}

// NewVolumeProvisioner creates a new provisioner.
func NewVolumeProvisioner() *VolumeProvisioner {
	return &VolumeProvisioner{}
}

// WithDryRun enables dry-run mode (logs actions without executing).
func (p *VolumeProvisioner) WithDryRun(dryRun bool) *VolumeProvisioner {
	p.dryRun = dryRun
	return p
}

// VolumeSpec represents a volume to provision.
type VolumeSpec struct {
	Name  string // Volume name (becomes subdirectory under dataDir)
	Owner string // UID:GID format, e.g., "1000:1000", "999:999"
}

// ProvisionResult contains the result of a provisioning operation.
type ProvisionResult struct {
	Path    string
	Created bool
	Error   error
}

// Provision creates directories for all specified volumes under dataDir.
// Each volume gets its own subdirectory with the specified ownership.
//
// Example:
//
//	provisioner.Provision("/opt/myapp/review-123/data", []VolumeSpec{
//	    {Name: "public", Owner: "1000:1000"},
//	    {Name: "mysql_data", Owner: "999:999"},
//	})
//
// Creates:
//
//	/opt/myapp/review-123/data/public     (owned by 1000:1000)
//	/opt/myapp/review-123/data/mysql_data (owned by 999:999)
func (p *VolumeProvisioner) Provision(dataDir string, volumes []VolumeSpec) ([]ProvisionResult, error) {
	results := make([]ProvisionResult, 0, len(volumes))

	// First, ensure the data directory exists
	if err := p.ensureDir(dataDir, -1, -1); err != nil {
		return nil, fmt.Errorf("failed to create data directory %s: %w", dataDir, err)
	}

	// Then create each volume directory
	for _, vol := range volumes {
		path := filepath.Join(dataDir, vol.Name)
		uid, gid, err := parseOwner(vol.Owner)
		if err != nil {
			results = append(results, ProvisionResult{
				Path:  path,
				Error: fmt.Errorf("invalid owner %q: %w", vol.Owner, err),
			})
			continue
		}

		created, err := p.provisionVolume(path, uid, gid)
		results = append(results, ProvisionResult{
			Path:    path,
			Created: created,
			Error:   err,
		})
	}

	// Check for any errors
	var errs []string
	for _, r := range results {
		if r.Error != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", r.Path, r.Error))
		}
	}
	if len(errs) > 0 {
		return results, fmt.Errorf("provisioning errors: %s", strings.Join(errs, "; "))
	}

	return results, nil
}

// provisionVolume creates a directory with the specified ownership.
// Returns true if the directory was created, false if it already existed.
func (p *VolumeProvisioner) provisionVolume(path string, uid, gid int) (bool, error) {
	// Check if directory exists
	info, err := os.Stat(path)
	if err == nil {
		if !info.IsDir() {
			return false, fmt.Errorf("path exists but is not a directory")
		}
		// Directory exists - ensure ownership is correct
		if !p.dryRun && uid >= 0 && gid >= 0 {
			if err := os.Chown(path, uid, gid); err != nil {
				return false, fmt.Errorf("failed to set ownership: %w", err)
			}
		}
		return false, nil
	}

	if !os.IsNotExist(err) {
		return false, fmt.Errorf("failed to stat path: %w", err)
	}

	// Create directory
	if !p.dryRun {
		// Use 0755 - secure default, owner has full access, others can read/execute
		if err := os.MkdirAll(path, 0755); err != nil {
			return false, fmt.Errorf("failed to create directory: %w", err)
		}

		// Set ownership if specified
		if uid >= 0 && gid >= 0 {
			if err := os.Chown(path, uid, gid); err != nil {
				return false, fmt.Errorf("failed to set ownership: %w", err)
			}
		}
	}

	return true, nil
}

// ensureDir creates a directory if it doesn't exist.
func (p *VolumeProvisioner) ensureDir(path string, uid, gid int) error {
	_, err := p.provisionVolume(path, uid, gid)
	return err
}

// parseOwner parses a "UID:GID" string into integer values.
// Returns -1, -1 if the owner string is empty (meaning: don't change ownership).
func parseOwner(owner string) (uid, gid int, err error) {
	if owner == "" {
		return -1, -1, nil
	}

	parts := strings.Split(owner, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("expected UID:GID format, got %q", owner)
	}

	uid, err = strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid UID %q: %w", parts[0], err)
	}

	gid, err = strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, fmt.Errorf("invalid GID %q: %w", parts[1], err)
	}

	return uid, gid, nil
}

// Cleanup removes a volume directory and all its contents.
// Use with caution - this is destructive!
func (p *VolumeProvisioner) Cleanup(dataDir string) error {
	if p.dryRun {
		return nil
	}

	// Safety check: don't allow cleanup of system directories
	if !strings.HasPrefix(dataDir, "/opt/") && !strings.HasPrefix(dataDir, "/tmp/") {
		return fmt.Errorf("refusing to cleanup path outside /opt or /tmp: %s", dataDir)
	}

	return os.RemoveAll(dataDir)
}
