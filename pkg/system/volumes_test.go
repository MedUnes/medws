package system

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVolumeProvisioner_Provision(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")

	provisioner := NewVolumeProvisioner()

	volumes := []VolumeSpec{
		{Name: "public", Owner: ""},     // No owner specified
		{Name: "mysql_data", Owner: ""}, // No owner (can't test chown without root)
		{Name: "logs", Owner: ""},
	}

	results, err := provisioner.Provision(dataDir, volumes)
	require.NoError(t, err)
	assert.Len(t, results, 3)

	// Check all directories were created
	for _, vol := range volumes {
		path := filepath.Join(dataDir, vol.Name)
		info, err := os.Stat(path)
		require.NoError(t, err, "directory %s should exist", path)
		assert.True(t, info.IsDir())
	}

	// Check results
	for _, r := range results {
		assert.True(t, r.Created)
		assert.NoError(t, r.Error)
	}
}

func TestVolumeProvisioner_Provision_Idempotent(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")

	provisioner := NewVolumeProvisioner()

	volumes := []VolumeSpec{
		{Name: "public", Owner: ""},
	}

	// First run - creates directory
	results1, err := provisioner.Provision(dataDir, volumes)
	require.NoError(t, err)
	assert.True(t, results1[0].Created)

	// Second run - directory already exists
	results2, err := provisioner.Provision(dataDir, volumes)
	require.NoError(t, err)
	assert.False(t, results2[0].Created) // Not created, already existed
	assert.NoError(t, results2[0].Error)
}

func TestVolumeProvisioner_DryRun(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")

	provisioner := NewVolumeProvisioner().WithDryRun(true)

	volumes := []VolumeSpec{
		{Name: "public", Owner: "1000:1000"},
	}

	results, err := provisioner.Provision(dataDir, volumes)
	require.NoError(t, err)
	assert.True(t, results[0].Created) // Reports as would-be-created

	// But directory should NOT actually exist
	_, err = os.Stat(filepath.Join(dataDir, "public"))
	assert.True(t, os.IsNotExist(err), "directory should not exist in dry-run mode")
}

func TestVolumeProvisioner_InvalidOwner(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")

	provisioner := NewVolumeProvisioner()

	volumes := []VolumeSpec{
		{Name: "invalid", Owner: "not-a-number"},
	}

	results, err := provisioner.Provision(dataDir, volumes)
	assert.Error(t, err) // Should return error
	assert.Error(t, results[0].Error)
}

func TestParseOwner(t *testing.T) {
	tests := []struct {
		name    string
		owner   string
		wantUID int
		wantGID int
		wantErr bool
	}{
		{
			name:    "valid owner",
			owner:   "1000:1000",
			wantUID: 1000,
			wantGID: 1000,
		},
		{
			name:    "different uid/gid",
			owner:   "999:998",
			wantUID: 999,
			wantGID: 998,
		},
		{
			name:    "empty owner",
			owner:   "",
			wantUID: -1,
			wantGID: -1,
		},
		{
			name:    "with spaces",
			owner:   " 1000 : 1000 ",
			wantUID: 1000,
			wantGID: 1000,
		},
		{
			name:    "invalid format - no colon",
			owner:   "1000",
			wantErr: true,
		},
		{
			name:    "invalid uid",
			owner:   "abc:1000",
			wantErr: true,
		},
		{
			name:    "invalid gid",
			owner:   "1000:xyz",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uid, gid, err := parseOwner(tt.owner)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantUID, uid)
			assert.Equal(t, tt.wantGID, gid)
		})
	}
}

func TestVolumeProvisioner_Cleanup(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "opt", "myapp", "review-123", "data")

	// Create some test directories
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "public"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(dataDir, "mysql"), 0755))

	// Create a test file
	require.NoError(t, os.WriteFile(filepath.Join(dataDir, "public", "test.txt"), []byte("test"), 0644))

	provisioner := NewVolumeProvisioner()

	// Cleanup should fail for paths outside /opt or /tmp
	err := provisioner.Cleanup("/etc/passwd")
	assert.Error(t, err)

	// But work for our test path (which is under /tmp via t.TempDir())
	err = provisioner.Cleanup(dataDir)
	assert.NoError(t, err)

	// Verify cleanup
	_, err = os.Stat(dataDir)
	assert.True(t, os.IsNotExist(err))
}

func TestVolumeProvisioner_DirectoryPermissions(t *testing.T) {
	tmpDir := t.TempDir()
	dataDir := filepath.Join(tmpDir, "data")

	provisioner := NewVolumeProvisioner()

	volumes := []VolumeSpec{
		{Name: "secure", Owner: ""},
	}

	_, err := provisioner.Provision(dataDir, volumes)
	require.NoError(t, err)

	// Check permissions are 0755, NOT 0777
	path := filepath.Join(dataDir, "secure")
	info, err := os.Stat(path)
	require.NoError(t, err)

	// Get the actual permissions
	perm := info.Mode().Perm()

	// Should be 0755 or similar (not world-writable)
	// Check that "other" doesn't have write permission
	stat := info.Sys().(*syscall.Stat_t)
	_ = stat // We have the raw stat if needed

	assert.Equal(t, os.FileMode(0755), perm, "directory should have 0755 permissions, not 0777")
}
