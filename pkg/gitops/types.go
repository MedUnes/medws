// Package gitops implements the GitOps reconciliation model.
// The git repository is the single source of truth.
package gitops

// NodeState defines what should run on a specific node.
// This is read from the infrastructure git repo: nodes/<hostname>/state.yaml
//
// Example state.yaml:
//
//	api_version: medws.gitops/v1
//	node: vm1.example.ag
//	deployments:
//	  - project: myapp
//	    environment: integration
//	    compose_files:
//	      - base-projects/myapp/docker-compose.yml
//	  - project: myapp
//	    environment: review-123
//	    compose_files:
//	      - base-projects/myapp/docker-compose.yml
//	      - base-projects/myapp/compose.review.yml
//	  - project: otherapp
//	    environment: staging
type NodeState struct {
	APIVersion  string       `yaml:"api_version"`
	Node        string       `yaml:"node"`
	Deployments []Deployment `yaml:"deployments"`
}

// Deployment represents a single project/environment that should run.
type Deployment struct {
	// Project is the project name (used for namespacing)
	Project string `yaml:"project"`

	// Environment identifies this deployment (e.g., "integration", "review-123", "staging")
	Environment string `yaml:"environment"`

	// ComposeFiles are paths relative to the git repo root
	ComposeFiles []string `yaml:"compose_files"`

	// ImageTag overrides the default image tag (optional)
	// If not set, defaults to Environment
	ImageTag string `yaml:"image_tag,omitempty"`

	// Enabled allows disabling a deployment without removing it
	Enabled *bool `yaml:"enabled,omitempty"`

	// EnvOverrides are additional environment variables
	EnvOverrides map[string]string `yaml:"env_overrides,omitempty"`
}

// IsEnabled returns whether this deployment is enabled (default: true)
func (d Deployment) IsEnabled() bool {
	if d.Enabled == nil {
		return true
	}
	return *d.Enabled
}

// GetImageTag returns the image tag to use (defaults to Environment)
func (d Deployment) GetImageTag() string {
	if d.ImageTag != "" {
		return d.ImageTag
	}
	return d.Environment
}

// DeploymentKey returns a unique identifier for this deployment
func (d Deployment) DeploymentKey() string {
	return d.Project + "/" + d.Environment
}

// SyncStatus represents the result of comparing desired vs actual state.
type SyncStatus string

const (
	SyncStatusSynced    SyncStatus = "synced"    // Desired == Actual
	SyncStatusOutOfSync SyncStatus = "outOfSync" // Needs reconciliation
	SyncStatusMissing   SyncStatus = "missing"   // Should exist but doesn't
	SyncStatusOrphaned  SyncStatus = "orphaned"  // Exists but shouldn't
	SyncStatusUnknown   SyncStatus = "unknown"   // Can't determine
)

// DeploymentStatus tracks the state of a single deployment.
type DeploymentStatus struct {
	Deployment  Deployment
	SyncStatus  SyncStatus
	ActualState string // "running", "stopped", "partial"
	Message     string
	LastSynced  string
}

// RepoConfig defines the git repository configuration.
type RepoConfig struct {
	// URL is the git repository URL
	URL string `yaml:"url"`

	// Branch to track (default: main)
	Branch string `yaml:"branch"`

	// SSHKeyPath for authentication (optional)
	SSHKeyPath string `yaml:"ssh_key_path,omitempty"`

	// Token for HTTPS authentication (optional)
	Token string `yaml:"token,omitempty"`
}
