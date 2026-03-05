// Package reconciler implements the declarative deployment workflow.
// It is the "heartbeat" of MedWS - orchestrating the full lifecycle
// from manifest to running containers.
package reconciler

import (
	"time"

	"github.com/medunes/medws/pkg/config"
)

// DeployRequest represents a declarative deployment intent.
// This is what the webhook or CLI submits - the "desired state".
type DeployRequest struct {
	// Project is the project name (maps to /opt/medws/<project>)
	Project string

	// Version is the image tag/version to deploy (e.g., "review-123", "v1.2.3")
	Version string

	// ComposeFiles optionally specifies which compose files to use.
	// If empty, the reconciler auto-discovers based on environment.
	ComposeFiles []string

	// EnvOverrides allows injecting additional environment variables.
	// These take precedence over computed MEDWS_* vars.
	EnvOverrides map[string]string

	// DryRun if true, validates and plans but doesn't execute.
	DryRun bool
}

// DeployResult captures the outcome of a reconciliation.
type DeployResult struct {
	// Request is the original request that was processed
	Request DeployRequest

	// Success indicates if the deployment completed without errors
	Success bool

	// Phase indicates how far the deployment progressed
	Phase DeployPhase

	// ComputedEnv contains all the MEDWS_* variables that were computed
	ComputedEnv config.ComputedEnv

	// Config is the parsed x-medws configuration (nil if not found)
	Config *config.MedWSConfig

	// VolumesProvisioned lists the host paths that were created
	VolumesProvisioned []string

	// HooksExecuted lists the hooks that ran successfully
	HooksExecuted []string

	// HooksSkipped lists hooks that were skipped due to conditions
	HooksSkipped []string

	// Error contains any error that occurred (nil on success)
	Error error

	// Duration is how long the deployment took
	Duration time.Duration

	// StartedAt is when the deployment began
	StartedAt time.Time
}

// DeployPhase indicates the stage of deployment
type DeployPhase string

const (
	PhaseInit      DeployPhase = "init"
	PhaseLoad      DeployPhase = "load"
	PhaseParse     DeployPhase = "parse"
	PhaseProvision DeployPhase = "provision"
	PhaseUp        DeployPhase = "up"
	PhaseHooks     DeployPhase = "hooks"
	PhaseComplete  DeployPhase = "complete"
	PhaseFailed    DeployPhase = "failed"
)

// ReconcilerConfig holds configuration for the Reconciler.
type ReconcilerConfig struct {
	// BaseDir is the root directory for all projects (default: /opt/medws)
	BaseDir string

	// DefaultComposeFile is the base compose file name (default: docker-compose.yml)
	DefaultComposeFile string

	// OverlayPattern is the pattern for environment overlays (default: compose.%s.yml)
	// %s is replaced with the environment name (e.g., "review", "staging")
	OverlayPattern string

	// DryRun if true, all operations are simulated
	DryRun bool
}

// DefaultConfig returns a ReconcilerConfig with sensible defaults.
func DefaultConfig() ReconcilerConfig {
	return ReconcilerConfig{
		BaseDir:            "/opt/medws",
		DefaultComposeFile: "docker-compose.yml",
		OverlayPattern:     "compose.%s.yml",
		DryRun:             false,
	}
}

// HookResult captures the outcome of a single hook execution.
type HookResult struct {
	Hook     config.Hook
	Executed bool
	Skipped  bool
	Error    error
	Duration time.Duration
}
