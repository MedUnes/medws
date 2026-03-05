// Package config provides types and parsing for the x-medws extension block
// in Docker Compose files. This is the declarative configuration that replaces
// imperative Makefile logic.
package config

// MedWSConfig represents the x-medws extension block in a docker-compose.yml
// This is the "brain" - all deployment intelligence lives here, not in Makefiles.
//
// Example usage in docker-compose.yml:
//
//	x-medws:
//	  api_version: "medws.core/v1alpha1"
//	  registry:
//	    host: "scm.example.com:5050"
//	    repository: "software-engineering/commiters/myapp/myapp"
//	  host_volumes:
//	    - name: "public"
//	      owner: "1000:1000"
//	    - name: "mysql_data"
//	      owner: "999:999"
//	  hooks:
//	    post_start:
//	      - name: "Migrate DB"
//	        container: "php-fpm"
//	        command: ["php", "artisan", "migrate:fresh", "--force"]
//	        conditions:
//	          environment: "*review*"
type MedWSConfig struct {
	APIVersion  string         `yaml:"api_version"`
	Registry    RegistryConfig `yaml:"registry"`
	HostVolumes []HostVolume   `yaml:"host_volumes"`
	Hooks       HooksConfig    `yaml:"hooks"`
}

// RegistryConfig defines the container registry for pulling images.
// Replaces: GITLAB_NAMESPACE=scm.example.com:5050/software-engineering/...
type RegistryConfig struct {
	Host       string `yaml:"host"`       // e.g., "scm.example.com:5050"
	Repository string `yaml:"repository"` // e.g., "software-engineering/commiters/myapp/myapp"
}

// FullImageURI returns the complete image URI for a given version tag.
// Replaces: "${GITLAB_NAMESPACE}-${VERSION}"
func (r RegistryConfig) FullImageURI(version string) string {
	if r.Host == "" || r.Repository == "" {
		return ""
	}
	return r.Host + "/" + r.Repository + ":" + version
}

// HostVolume represents a volume that must be provisioned on the host
// BEFORE docker compose up runs.
// Replaces:
//
//	mkdir -p /opt/myapp/"${VERSION}/data/public"
//	chmod -R 777 /opt/myapp/"${VERSION}/data"  <-- NO MORE 777!
type HostVolume struct {
	Name  string `yaml:"name"`  // Volume name (e.g., "public", "mysql_data")
	Owner string `yaml:"owner"` // UID:GID format (e.g., "1000:1000", "999:999")
}

// HooksConfig contains all lifecycle hooks.
// Replaces bash conditionals like:
//
//	[[ "${VERSION}" == *'review'* ]] && $(MAKE) db-migrate
type HooksConfig struct {
	PostStart []Hook `yaml:"post_start"` // Run after containers are healthy
	PreStop   []Hook `yaml:"pre_stop"`   // Run before containers stop
}

// Hook represents a command to execute in a container at a lifecycle point.
// Conditions allow environment-based filtering (e.g., only run migrations on review apps).
type Hook struct {
	Name       string     `yaml:"name"`       // Human-readable name for logging
	Container  string     `yaml:"container"`  // Service name to exec into
	Command    []string   `yaml:"command"`    // Command to execute
	User       string     `yaml:"user"`       // Optional user (e.g., "1000:1000")
	Conditions Conditions `yaml:"conditions"` // When to run this hook
}

// Conditions determines whether a hook should execute.
// Uses glob patterns for flexible matching.
type Conditions struct {
	// Environment is a glob pattern matched against MEDWS_ENV
	// Examples:
	//   "*review*"  - matches "review-123", "review-abc"
	//   "staging"   - exact match
	//   "*"         - always run
	//   ""          - always run (no condition)
	Environment string `yaml:"environment"`

	// Node is a glob pattern matched against the VM hostname
	// Useful for node-specific hooks (e.g., only run on vm1)
	Node string `yaml:"node"`
}

// ComputedEnv holds all the dynamically computed environment variables
// that get injected into Docker Compose. These replace sed templating.
//
// In your compose file, reference these as ${MEDWS_*}
type ComputedEnv struct {
	// Core identifiers
	Project string // MEDWS_PROJECT - e.g., "myapp"
	Env     string // MEDWS_ENV - e.g., "review-123" or "integration"
	Version string // MEDWS_VERSION - the raw version/tag string

	// Paths (replaces /opt/myapp/#VERSION#/data/...)
	BaseDir string // MEDWS_BASE_DIR - e.g., "/opt/myapp"
	EnvDir  string // MEDWS_ENV_DIR - e.g., "/opt/myapp/review-123"
	DataDir string // MEDWS_ENV_DATA_DIR - e.g., "/opt/myapp/review-123/data"

	// Image (replaces GITLAB_NAMESPACE-VERSION)
	AppImage string // MEDWS_APP_IMAGE - full registry URI with tag

	// Metadata
	Node string // MEDWS_NODE - hostname of current VM
}

// ToMap converts ComputedEnv to a map for injection into Docker Compose.
func (e ComputedEnv) ToMap() map[string]string {
	return map[string]string{
		"MEDWS_PROJECT":      e.Project,
		"MEDWS_ENV":          e.Env,
		"MEDWS_VERSION":      e.Version,
		"MEDWS_BASE_DIR":     e.BaseDir,
		"MEDWS_ENV_DIR":      e.EnvDir,
		"MEDWS_ENV_DATA_DIR": e.DataDir,
		"MEDWS_APP_IMAGE":    e.AppImage,
		"MEDWS_NODE":         e.Node,
	}
}
