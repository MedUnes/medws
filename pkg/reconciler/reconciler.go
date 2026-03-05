package reconciler

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/medunes/medws/pkg/config"
	"github.com/medunes/medws/pkg/engine"
	"github.com/medunes/medws/pkg/system"
)

// Reconciler orchestrates declarative deployments.
// It is the "controller" that drives state from manifest to reality.
type Reconciler struct {
	config      ReconcilerConfig
	engine      engine.Orchestrator
	compiler    *config.Compiler
	provisioner *system.VolumeProvisioner
	discovery   *FileDiscovery
	output      io.Writer
}

// New creates a new Reconciler with the given configuration.
func New(cfg ReconcilerConfig, eng engine.Orchestrator, output io.Writer) *Reconciler {
	return &Reconciler{
		config:      cfg,
		engine:      eng,
		compiler:    config.NewCompiler().WithBaseDir(cfg.BaseDir),
		provisioner: system.NewVolumeProvisioner().WithDryRun(cfg.DryRun),
		discovery:   NewFileDiscovery(cfg),
		output:      output,
	}
}

// Reconcile executes a declarative deployment.
// This is the main entry point - it takes a desired state and makes it real.
func (r *Reconciler) Reconcile(ctx context.Context, req DeployRequest) DeployResult {
	result := DeployResult{
		Request:   req,
		StartedAt: time.Now(),
		Phase:     PhaseInit,
	}

	defer func() {
		result.Duration = time.Since(result.StartedAt)
		if result.Error != nil {
			result.Phase = PhaseFailed
			result.Success = false
		}
	}()

	// Phase 1: Compute environment variables
	r.log("Computing environment for %s/%s", req.Project, req.Version)
	result.Phase = PhaseLoad

	// We need to discover files, but first we need the env to find overlays
	// Bootstrap: compute env from version to find the right overlays
	bootstrapEnv := r.compiler.CompileEnv(req.Project, req.Version, nil)
	result.ComputedEnv = bootstrapEnv

	// Phase 2: Discover and load compose files
	projectDir := r.discovery.DiscoverProjectDir(req.Project)
	composeFiles := req.ComposeFiles

	if len(composeFiles) == 0 {
		var err error
		composeFiles, err = r.discovery.DiscoverFiles(projectDir, bootstrapEnv.Env, bootstrapEnv.Node)
		if err != nil {
			result.Error = fmt.Errorf("file discovery failed: %w", err)
			return result
		}
	}
	r.log("Discovered compose files: %v", composeFiles)

	// Phase 3: Parse x-medws configuration
	result.Phase = PhaseParse
	medwsConfig, err := config.ParseFromFiles(composeFiles)
	if err != nil {
		result.Error = fmt.Errorf("config parse failed: %w", err)
		return result
	}
	result.Config = medwsConfig

	if medwsConfig != nil {
		if err := medwsConfig.Validate(); err != nil {
			result.Error = fmt.Errorf("config validation failed: %w", err)
			return result
		}
		r.log("Parsed x-medws config: %d volumes, %d post_start hooks",
			len(medwsConfig.HostVolumes), len(medwsConfig.Hooks.PostStart))

		// Re-compute env with registry info now that we have it
		result.ComputedEnv = r.compiler.CompileEnv(req.Project, req.Version, &medwsConfig.Registry)
	}

	// Phase 4: Provision host volumes
	result.Phase = PhaseProvision
	if medwsConfig != nil && len(medwsConfig.HostVolumes) > 0 {
		provisioned, err := r.provisionVolumes(result.ComputedEnv.DataDir, medwsConfig.HostVolumes)
		if err != nil {
			result.Error = fmt.Errorf("volume provisioning failed: %w", err)
			return result
		}
		result.VolumesProvisioned = provisioned
	}

	// Phase 5: Bring up the stack
	result.Phase = PhaseUp
	if req.DryRun {
		r.log("[DRY-RUN] Would execute: engine.Up(%s)", req.Project)
	} else {
		envMap := r.buildEnvMap(result.ComputedEnv, req.EnvOverrides)
		err := r.engine.Up(ctx, req.Project, projectDir, composeFiles, envMap, r.output)
		if err != nil {
			result.Error = fmt.Errorf("engine up failed: %w", err)
			return result
		}
	}

	// Phase 6: Execute post-start hooks
	result.Phase = PhaseHooks
	if medwsConfig != nil && len(medwsConfig.Hooks.PostStart) > 0 {
		executed, skipped, err := r.executeHooks(ctx, req, result.ComputedEnv, medwsConfig.Hooks.PostStart, projectDir)
		result.HooksExecuted = executed
		result.HooksSkipped = skipped
		if err != nil {
			result.Error = fmt.Errorf("hook execution failed: %w", err)
			return result
		}
	}

	// Success!
	result.Phase = PhaseComplete
	result.Success = true
	r.log("Reconciliation complete for %s/%s", req.Project, req.Version)

	return result
}

// provisionVolumes creates host directories for the declared volumes.
func (r *Reconciler) provisionVolumes(dataDir string, volumes []config.HostVolume) ([]string, error) {
	specs := make([]system.VolumeSpec, len(volumes))
	for i, v := range volumes {
		specs[i] = system.VolumeSpec{
			Name:  v.Name,
			Owner: v.Owner,
		}
	}

	results, err := r.provisioner.Provision(dataDir, specs)
	if err != nil {
		return nil, err
	}

	var provisioned []string
	for _, res := range results {
		if res.Created {
			r.log("Created volume directory: %s", res.Path)
		}
		provisioned = append(provisioned, res.Path)
	}

	return provisioned, nil
}

// executeHooks runs post-start hooks, filtering by conditions.
func (r *Reconciler) executeHooks(ctx context.Context, req DeployRequest, env config.ComputedEnv, hooks []config.Hook, projectDir string) (executed, skipped []string, err error) {
	matcher := config.NewConditionMatcher(env)
	filtered := matcher.FilterHooks(hooks)

	// Track which were skipped
	filteredNames := make(map[string]bool)
	for _, h := range filtered {
		filteredNames[h.Name] = true
	}
	for _, h := range hooks {
		if !filteredNames[h.Name] {
			skipped = append(skipped, h.Name)
			r.log("Skipping hook %q (conditions not met)", h.Name)
		}
	}

	// Execute filtered hooks
	for _, hook := range filtered {
		r.log("Executing hook: %s", hook.Name)

		if req.DryRun {
			r.log("[DRY-RUN] Would execute: %v in %s", hook.Command, hook.Container)
			executed = append(executed, hook.Name)
			continue
		}

		execOpts := engine.ExecOptions{
			Container: hook.Container,
			Command:   hook.Command,
			User:      hook.User,
		}

		if err := r.engine.Exec(ctx, req.Project, projectDir, execOpts, r.output); err != nil {
			return executed, skipped, fmt.Errorf("hook %q failed: %w", hook.Name, err)
		}

		executed = append(executed, hook.Name)
	}

	return executed, skipped, nil
}

// buildEnvMap combines computed env with overrides.
func (r *Reconciler) buildEnvMap(computed config.ComputedEnv, overrides map[string]string) map[string]string {
	return config.MergeEnvMaps(computed.ToMap(), overrides)
}

// log writes a message to the output.
func (r *Reconciler) log(format string, args ...any) {
	if r.output != nil {
		fmt.Fprintf(r.output, format+"\n", args...)
	}
}
