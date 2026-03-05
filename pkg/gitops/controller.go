package gitops

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/medunes/medws/pkg/config"
	"github.com/medunes/medws/pkg/engine"
	"github.com/medunes/medws/pkg/system"
)

// Controller implements the GitOps reconciliation loop.
// It continuously syncs desired state (from git) with actual state (running containers).
type Controller struct {
	config      ControllerConfig
	repo        *GitRepo
	stateLoader *StateLoader
	engine      engine.Orchestrator
	compiler    *config.Compiler
	provisioner *system.VolumeProvisioner
	logger      *slog.Logger
	output      io.Writer

	// Trigger channel for immediate sync (e.g., from webhook)
	triggerCh chan struct{}

	// Mutex to prevent concurrent reconciliation
	reconcileMu sync.Mutex

	// State tracking - only reconcile when something actually changed
	lastCommit       string            // Last git commit we reconciled
	deploymentHashes map[string]string // deployment key → hash of compose files + config
	deploymentHashMu sync.RWMutex
}

// ControllerConfig configures the GitOps controller.
type ControllerConfig struct {
	// RepoConfig is the git repository configuration
	RepoConfig RepoConfig

	// LocalRepoDir is where the git repo is cloned locally
	LocalRepoDir string

	// Hostname is this node's identifier (used to find state.yaml)
	Hostname string

	// SyncInterval is how often to check for changes (default: 30s)
	SyncInterval time.Duration

	// DataBaseDir is where deployment data is stored (default: /opt/medws)
	DataBaseDir string

	// DryRun if true, don't actually apply changes
	DryRun bool
}

// DefaultControllerConfig returns sensible defaults.
func DefaultControllerConfig() ControllerConfig {
	hostname, _ := os.Hostname()
	return ControllerConfig{
		LocalRepoDir: "/var/lib/medws/repo",
		Hostname:     hostname,
		SyncInterval: 30 * time.Second,
		DataBaseDir:  "/opt/medws",
		DryRun:       false,
	}
}

// NewController creates a new GitOps controller.
func NewController(cfg ControllerConfig, eng engine.Orchestrator, logger *slog.Logger, output io.Writer) (*Controller, error) {
	repo, err := NewGitRepo(cfg.RepoConfig, cfg.LocalRepoDir)
	if err != nil {
		return nil, fmt.Errorf("failed to create git repo: %w", err)
	}

	return &Controller{
		config:           cfg,
		repo:             repo,
		stateLoader:      NewStateLoader(cfg.LocalRepoDir),
		engine:           eng,
		compiler:         config.NewCompiler().WithBaseDir(cfg.DataBaseDir),
		provisioner:      system.NewVolumeProvisioner().WithDryRun(cfg.DryRun),
		logger:           logger,
		output:           output,
		triggerCh:        make(chan struct{}, 1),
		deploymentHashes: make(map[string]string),
	}, nil
}

// Start begins the continuous reconciliation loop.
func (c *Controller) Start(ctx context.Context) error {
	// Initial clone
	c.logger.Info("cloning infrastructure repository", "url", c.config.RepoConfig.URL)
	if err := c.repo.EnsureCloned(ctx); err != nil {
		return fmt.Errorf("initial clone failed: %w", err)
	}

	commit, _ := c.repo.HeadCommit()
	c.logger.Info("repository cloned", "commit", commit)

	// Initial sync
	if err := c.sync(ctx); err != nil {
		c.logger.Error("initial sync failed", "error", err)
		// Don't return error - continue running and retry
	}

	// Start reconciliation loop
	ticker := time.NewTicker(c.config.SyncInterval)
	defer ticker.Stop()

	c.logger.Info("starting GitOps reconciliation loop", "interval", c.config.SyncInterval)

	for {
		select {
		case <-ctx.Done():
			c.logger.Info("stopping GitOps controller")
			return nil

		case <-ticker.C:
			c.logger.Debug("periodic sync triggered")
			if err := c.sync(ctx); err != nil {
				c.logger.Error("sync failed", "error", err)
			}

		case <-c.triggerCh:
			c.logger.Info("manual sync triggered")
			if err := c.sync(ctx); err != nil {
				c.logger.Error("triggered sync failed", "error", err)
			}
		}
	}
}

// Trigger requests an immediate sync (non-blocking).
// Called by webhook handler.
func (c *Controller) Trigger() {
	select {
	case c.triggerCh <- struct{}{}:
	default:
		// Already triggered, skip
	}
}

// sync performs a single reconciliation cycle.
func (c *Controller) sync(ctx context.Context) error {
	c.reconcileMu.Lock()
	defer c.reconcileMu.Unlock()

	// 1. Pull latest from git
	changed, err := c.repo.Pull(ctx)
	if err != nil {
		return fmt.Errorf("git pull failed: %w", err)
	}

	commit, _ := c.repo.HeadCommit()

	if changed {
		c.logger.Info("new changes pulled", "commit", commit)
	}

	// 2. Load desired state for this node
	state, err := c.stateLoader.LoadNodeState(c.config.Hostname)
	if err != nil {
		return fmt.Errorf("failed to load node state: %w", err)
	}

	c.logger.Debug("loaded node state",
		"node", state.Node,
		"deployments", len(state.Deployments),
	)

	// 3. Reconcile each deployment
	// We always check each deployment - even if git hasn't changed,
	// containers might have been stopped/removed externally
	for _, deployment := range state.Deployments {
		if !deployment.IsEnabled() {
			c.logger.Debug("skipping disabled deployment", "deployment", deployment.DeploymentKey())
			continue
		}

		if err := c.reconcileDeployment(ctx, deployment); err != nil {
			c.logger.Error("deployment reconciliation failed",
				"deployment", deployment.DeploymentKey(),
				"error", err,
			)
			// Continue with other deployments
		}
	}

	// 4. Clean up orphaned deployments (running but not in deployments.yaml)
	if err := c.cleanupOrphans(ctx, state.Deployments); err != nil {
		c.logger.Error("orphan cleanup failed", "error", err)
		// Don't fail the whole sync for orphan cleanup issues
	}

	// 5. Update last commit
	c.lastCommit = commit

	return nil
}

// cleanupOrphans removes deployments that are running but not in the desired state.
// This is critical for GitOps: removing a deployment from deployments.yaml should remove it.
func (c *Controller) cleanupOrphans(ctx context.Context, desiredDeployments []Deployment) error {
	// Build set of desired project names
	desired := make(map[string]bool)
	for _, d := range desiredDeployments {
		if d.IsEnabled() {
			projectName := fmt.Sprintf("%s-%s", d.Project, d.Environment)
			desired[projectName] = true
		}
	}

	// List all running compose projects
	projects, err := c.engine.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("failed to list projects: %w", err)
	}

	// Find and remove orphans
	for _, project := range projects {
		// Skip projects not managed by medws (don't have our naming pattern)
		// Our projects are named: project-environment
		if !c.isMedwsProject(project.Name) {
			continue
		}

		if !desired[project.Name] {
			c.logger.Warn("removing orphaned deployment",
				"project", project.Name,
				"reason", "not in deployments.yaml",
			)

			if err := c.engine.Down(ctx, project.Name, "", c.output); err != nil {
				c.logger.Error("failed to remove orphan",
					"project", project.Name,
					"error", err,
				)
				// Continue trying to remove other orphans
			} else {
				c.logger.Info("orphaned deployment removed", "project", project.Name)
			}

			// Also clean up our hash tracking
			c.deploymentHashMu.Lock()
			// Find and delete any hash entries for this project
			for key := range c.deploymentHashes {
				if fmt.Sprintf("%s", key) == project.Name ||
					strings.Replace(key, "/", "-", 1) == project.Name {
					delete(c.deploymentHashes, key)
				}
			}
			c.deploymentHashMu.Unlock()
		}
	}

	return nil
}

// isMedwsProject checks if a project name looks like a medws-managed project.
// We use a simple heuristic: project names contain at least one hyphen (project-environment).
func (c *Controller) isMedwsProject(name string) bool {
	// Must contain a hyphen (project-environment format)
	if !strings.Contains(name, "-") {
		return false
	}

	// Could add more checks here, like looking for specific labels
	// For now, we're conservative and only clean up obvious medws projects
	return true
}

// reconcileDeployment reconciles a single deployment.
func (c *Controller) reconcileDeployment(ctx context.Context, deployment Deployment) error {
	key := deployment.DeploymentKey()

	// Resolve compose files to absolute paths
	composeFiles := c.stateLoader.ResolveComposeFiles(deployment)
	workDir := c.stateLoader.GetWorkDir(deployment)

	// Compute deployment hash (compose files content + env overrides + image tag)
	deploymentHash, err := c.computeDeploymentHash(deployment, composeFiles)
	if err != nil {
		return fmt.Errorf("failed to compute deployment hash: %w", err)
	}

	// Project name for compose
	projectName := fmt.Sprintf("%s-%s", deployment.Project, deployment.Environment)

	// Check if deployment has changed OR if containers are not running
	c.deploymentHashMu.RLock()
	lastHash := c.deploymentHashes[key]
	c.deploymentHashMu.RUnlock()

	configChanged := lastHash != deploymentHash

	// Always check actual running state - containers might have been stopped/removed
	needsReconcile := configChanged
	if !configChanged {
		status, err := c.engine.Status(ctx, projectName, workDir)
		if err != nil || status.Status != engine.StatusRunning {
			needsReconcile = true
			c.logger.Debug("deployment needs reconcile - not running",
				"deployment", key,
				"status", status.Status,
				"running", status.Running,
				"services", status.Services,
			)
		}
	}

	if !needsReconcile {
		c.logger.Debug("deployment unchanged and running, skipping", "deployment", key)
		return nil
	}

	reason := "config changed"
	if !configChanged {
		reason = "containers not running"
	}
	c.logger.Info("reconciling deployment", "deployment", key, "reason", reason)

	// Parse x-medws config from compose files
	medwsConfig, err := config.ParseFromFiles(composeFiles)
	if err != nil {
		return fmt.Errorf("failed to parse config: %w", err)
	}

	// Compute environment variables
	imageTag := deployment.GetImageTag()
	var registry *config.RegistryConfig
	if medwsConfig != nil {
		registry = &medwsConfig.Registry
	}
	computedEnv := c.compiler.CompileEnv(deployment.Project, imageTag, registry)

	// Merge with deployment overrides
	envMap := config.MergeEnvMaps(computedEnv.ToMap(), deployment.EnvOverrides)

	// Provision volumes if configured
	if medwsConfig != nil && len(medwsConfig.HostVolumes) > 0 {
		specs := make([]system.VolumeSpec, len(medwsConfig.HostVolumes))
		for i, v := range medwsConfig.HostVolumes {
			specs[i] = system.VolumeSpec{Name: v.Name, Owner: v.Owner}
		}

		if _, err := c.provisioner.Provision(computedEnv.DataDir, specs); err != nil {
			return fmt.Errorf("volume provisioning failed: %w", err)
		}
	}

	// Create reconciler request
	// We use project-environment as the compose project name for isolation
	projectName = fmt.Sprintf("%s-%s", deployment.Project, deployment.Environment)

	if c.config.DryRun {
		c.logger.Info("[DRY-RUN] would reconcile",
			"project", projectName,
			"compose_files", composeFiles,
			"image_tag", imageTag,
		)
		return nil
	}

	// Bring up the stack - with self-healing retry on failure
	err = c.engine.Up(ctx, projectName, workDir, composeFiles, envMap, c.output)
	if err != nil {
		// SELF-HEALING: If Up() fails (stale volumes, bad state, etc.),
		// do a full cleanup and retry. A GitOps controller must always
		// converge to desired state without manual intervention.
		c.logger.Warn("up failed, attempting self-healing cleanup and retry",
			"project", projectName,
			"error", err,
		)

		// Full cleanup: remove containers, networks, AND volumes
		if downErr := c.engine.Down(ctx, projectName, workDir, c.output); downErr != nil {
			c.logger.Debug("cleanup during self-healing", "result", downErr)
		}

		// Retry Up() after cleanup
		err = c.engine.Up(ctx, projectName, workDir, composeFiles, envMap, c.output)
		if err != nil {
			return fmt.Errorf("engine up failed after self-healing attempt: %w", err)
		}
		c.logger.Info("self-healing successful", "project", projectName)
	}

	// Execute post-start hooks (only when deployment changed)
	if medwsConfig != nil && len(medwsConfig.Hooks.PostStart) > 0 {
		matcher := config.NewConditionMatcher(computedEnv)
		hooks := matcher.FilterHooks(medwsConfig.Hooks.PostStart)

		for _, hook := range hooks {
			c.logger.Info("executing hook", "name", hook.Name, "container", hook.Container)
			execOpts := engine.ExecOptions{
				Container:    hook.Container,
				Command:      hook.Command,
				User:         hook.User,
				ComposeFiles: composeFiles,
				Envs:         envMap,
			}
			if err := c.engine.Exec(ctx, projectName, workDir, execOpts, c.output); err != nil {
				return fmt.Errorf("hook %q failed: %w", hook.Name, err)
			}
		}
	}

	// Update hash after successful reconciliation
	c.deploymentHashMu.Lock()
	c.deploymentHashes[key] = deploymentHash
	c.deploymentHashMu.Unlock()

	c.logger.Info("deployment reconciled", "deployment", key)
	return nil
}

// computeDeploymentHash computes a hash of deployment config to detect changes.
func (c *Controller) computeDeploymentHash(deployment Deployment, composeFiles []string) (string, error) {
	h := sha256.New()

	// Hash the deployment config
	h.Write([]byte(deployment.Project))
	h.Write([]byte(deployment.Environment))
	h.Write([]byte(deployment.GetImageTag()))

	// Hash env overrides (sorted for consistency)
	keys := make([]string, 0, len(deployment.EnvOverrides))
	for k := range deployment.EnvOverrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte(deployment.EnvOverrides[k]))
	}

	// Hash compose file contents
	for _, f := range composeFiles {
		content, err := os.ReadFile(f)
		if err != nil {
			return "", fmt.Errorf("failed to read %s: %w", f, err)
		}
		h.Write(content)
	}

	return fmt.Sprintf("%x", h.Sum(nil))[:16], nil
}

// Status returns the current sync status.
func (c *Controller) Status() SyncControllerStatus {
	commit, _ := c.repo.HeadCommit()
	return SyncControllerStatus{
		Hostname:      c.config.Hostname,
		RepoURL:       c.config.RepoConfig.URL,
		CurrentCommit: commit,
		LastFetch:     c.repo.LastFetchTime(),
	}
}

// SyncControllerStatus represents the controller's current state.
type SyncControllerStatus struct {
	Hostname      string
	RepoURL       string
	CurrentCommit string
	LastFetch     time.Time
}
