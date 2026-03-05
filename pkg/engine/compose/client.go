package compose

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v2/pkg/api"
	"github.com/docker/compose/v2/pkg/compose"
	"github.com/docker/docker/api/types/volume"
	"github.com/medunes/medws/pkg/engine"
)

type Engine struct {
	dockerCli *command.DockerCli
}

func NewEngine() (*Engine, error) {
	dockerCli, err := command.NewDockerCli()
	if err != nil {
		return nil, fmt.Errorf("failed to create docker cli: %w", err)
	}

	opts := flags.NewClientOptions()
	if err := dockerCli.Initialize(opts); err != nil {
		return nil, fmt.Errorf("failed to initialize docker cli: %w", err)
	}

	return &Engine{
		dockerCli: dockerCli,
	}, nil
}

// loadProject loads a compose project and ensures proper labels are set.
//
// CRITICAL: When using compose-go/cli separately from the compose service,
// the CustomLabels on services are NOT automatically populated. The compose
// library's create() function expects these labels to exist in service.CustomLabels
// so it can apply them to containers. Without this, containers are created
// without com.docker.compose.project labels, causing all subsequent operations
// (start, ps, down) to fail because they query containers by project label.
//
// This is the root cause of the "service has no container to start" error.
func (e *Engine) loadProject(ctx context.Context, name string, workDir string, composeFiles []string, envs map[string]string) (*types.Project, error) {
	if len(composeFiles) == 0 {
		composeFiles = []string{"docker-compose.yml"}
	}

	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve working directory: %w", err)
	}

	var absolutePaths []string
	for _, file := range composeFiles {
		if !filepath.IsAbs(file) {
			file = filepath.Join(absWorkDir, file)
		}
		absolutePaths = append(absolutePaths, file)
	}

	var envList []string
	envList = append(envList, os.Environ()...)
	for k, v := range envs {
		envList = append(envList, fmt.Sprintf("%s=%s", k, v))
	}

	// Compose library lowercases project names internally
	normalizedName := strings.ToLower(name)

	options, err := cli.NewProjectOptions(
		absolutePaths,
		cli.WithWorkingDirectory(absWorkDir),
		cli.WithName(normalizedName),
		cli.WithEnv(envList),
		cli.WithResolvedPaths(true),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create project options: %w", err)
	}

	project, err := options.LoadProject(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load compose project: %w", err)
	}

	// CRITICAL FIX: Apply compose labels to all services.
	//
	// Looking at docker/compose/v2/pkg/compose/create.go:
	//   - prepareLabels() only adds ConfigHash, ContainerNumber, Dependencies
	//   - ProjectLabel, ServiceLabel, VersionLabel etc must already be in CustomLabels
	//   - These are normally set by the CLI loader but NOT when using compose-go/cli separately
	//
	// Without these labels, getContainers() returns empty results because it filters
	// by projectFilter() which uses: label=com.docker.compose.project=<name>
	for i, service := range project.Services {
		service.CustomLabels = service.CustomLabels.
			Add(api.ProjectLabel, project.Name).
			Add(api.ServiceLabel, service.Name).
			Add(api.VersionLabel, api.ComposeVersion).
			Add(api.WorkingDirLabel, project.WorkingDir).
			Add(api.ConfigFilesLabel, strings.Join(project.ComposeFiles, ",")).
			Add(api.OneoffLabel, "False") // Not a one-off container
		project.Services[i] = service
	}

	return project, nil
}

// Up implements engine.Orchestrator
func (e *Engine) Up(ctx context.Context, name string, workDir string, composeFiles []string, envs map[string]string, writer io.Writer) error {
	project, err := e.loadProject(ctx, name, workDir, composeFiles, envs)
	if err != nil {
		return err
	}

	fmt.Fprintf(writer, "Starting reconciliation for %s...\n", name)

	upOptions := api.UpOptions{
		Create: api.CreateOptions{
			RemoveOrphans:        true,
			Recreate:             api.RecreateDiverged,
			RecreateDependencies: api.RecreateDiverged,
			Inherit:              true,
		},
		Start: api.StartOptions{
			Project: project,
			Wait:    true,
		},
	}

	srv := compose.NewComposeService(e.dockerCli)
	if err := srv.Up(ctx, project, upOptions); err != nil {
		return fmt.Errorf("compose up failed: %w", err)
	}

	fmt.Fprintf(writer, "Reconciliation successful for %s\n", name)
	return nil
}

// Down implements engine.Orchestrator
func (e *Engine) Down(ctx context.Context, name string, workDir string, writer io.Writer) error {
	projectName := strings.ToLower(name)
	srv := compose.NewComposeService(e.dockerCli)

	// First, try to load project and do a proper compose down
	project, err := e.loadProject(ctx, name, workDir, nil, nil)
	if err != nil {
		fmt.Fprintf(writer, "Warning: couldn't load project, attempting force down: %v\n", err)
	} else {
		projectName = project.Name
		downOptions := api.DownOptions{
			RemoveOrphans: true,
			Volumes:       true,
			Project:       project,
		}
		if err := srv.Down(ctx, projectName, downOptions); err != nil {
			fmt.Fprintf(writer, "Warning: compose down failed: %v\n", err)
		}
	}

	// CRITICAL: Also do a name-only down to catch resources that the current
	// compose file doesn't know about (e.g., volumes from old compose definitions).
	// This ensures we clean up ALL resources with this project's labels.
	_ = srv.Down(ctx, projectName, api.DownOptions{
		RemoveOrphans: true,
		Volumes:       true,
	})

	// Finally, clean up any Docker volumes that match this project's naming pattern
	// but weren't caught by compose (truly orphaned volumes)
	e.cleanupOrphanedVolumes(ctx, projectName, writer)

	return nil
}

// cleanupOrphanedVolumes removes Docker volumes matching the project name pattern
// that weren't cleaned up by compose (e.g., from old compose file definitions)
func (e *Engine) cleanupOrphanedVolumes(ctx context.Context, projectName string, writer io.Writer) {
	cli := e.dockerCli.Client()

	volumes, err := cli.VolumeList(ctx, volume.ListOptions{})
	if err != nil {
		fmt.Fprintf(writer, "Warning: couldn't list volumes: %v\n", err)
		return
	}

	// Remove volumes that match project name pattern
	// Compose volumes are typically named: projectname_volumename
	prefix := strings.ReplaceAll(projectName, "-", "_") + "_"
	altPrefix := projectName + "_"

	for _, vol := range volumes.Volumes {
		if strings.HasPrefix(vol.Name, prefix) || strings.HasPrefix(vol.Name, altPrefix) {
			fmt.Fprintf(writer, "Removing orphaned volume: %s\n", vol.Name)
			if err := cli.VolumeRemove(ctx, vol.Name, true); err != nil {
				fmt.Fprintf(writer, "Warning: couldn't remove volume %s: %v\n", vol.Name, err)
			}
		}
	}
}

// Status implements engine.Orchestrator
func (e *Engine) Status(ctx context.Context, name string, workDir string) (engine.StackStatus, error) {
	// Normalize project name (compose uses lowercase)
	projectName := strings.ToLower(name)

	srv := compose.NewComposeService(e.dockerCli)

	// Try to get containers by project name (doesn't need compose files)
	containers, err := srv.Ps(ctx, projectName, api.PsOptions{All: true})
	if err != nil {
		// If no containers found, return stopped status (not an error)
		return engine.StackStatus{
			Name:     name,
			Services: 0,
			Running:  0,
			Status:   engine.StatusStopped,
		}, nil
	}

	if len(containers) == 0 {
		return engine.StackStatus{
			Name:     name,
			Services: 0,
			Running:  0,
			Status:   engine.StatusStopped,
		}, nil
	}

	runningCount := 0
	for _, c := range containers {
		if c.State == "running" {
			runningCount++
		}
	}

	stackStatus := engine.StackStatus{
		Name:     name,
		Services: len(containers),
		Running:  runningCount,
		Status:   engine.StatusStopped,
	}

	if runningCount == 0 {
		return stackStatus, nil
	}
	if runningCount == len(containers) {
		stackStatus.Status = engine.StatusRunning
		return stackStatus, nil
	}
	stackStatus.Status = engine.StatusPartial
	return stackStatus, nil
}

// Exec implements engine.Orchestrator - executes command in existing container
// This uses the compose Exec API which does a proper "docker exec" into a running container,
// NOT "docker compose run" which creates a new one-off container.
func (e *Engine) Exec(ctx context.Context, projectName string, workDir string, opts engine.ExecOptions, writer io.Writer) error {
	if opts.Container == "" {
		return fmt.Errorf("container/service name is required")
	}
	if len(opts.Command) == 0 {
		return fmt.Errorf("command is required")
	}

	// Set environment variables BEFORE any compose operations to avoid "variable not set" warnings
	// Compose may load the project file multiple times internally
	for key, value := range opts.Envs {
		os.Setenv(key, value)
	}

	// Load project with compose files and envs
	project, err := e.loadProject(ctx, projectName, workDir, opts.ComposeFiles, opts.Envs)
	if err != nil {
		return fmt.Errorf("failed to load project: %w", err)
	}

	fmt.Fprintf(writer, "Executing hook in service '%s': %v\n", opts.Container, opts.Command)

	// Use the compose Exec API which runs command in EXISTING container
	// (equivalent to docker exec, not docker run)
	execOpts := api.RunOptions{
		Service: opts.Container,
		Command: opts.Command,
		User:    opts.User,
		Index:   1, // First instance of the service
		Tty:     opts.Interactive,
		Project: project,
	}

	srv := compose.NewComposeService(e.dockerCli)
	exitCode, err := srv.Exec(ctx, project.Name, execOpts)
	if err != nil {
		return fmt.Errorf("exec failed: %w", err)
	}

	if exitCode != 0 {
		return fmt.Errorf("command exited with code %d", exitCode)
	}

	fmt.Fprintf(writer, "Hook execution completed successfully\n")
	return nil
}

// ListProjects returns all compose projects managed by medws on this host.
// It queries Docker for containers with compose labels and groups them by project.
func (e *Engine) ListProjects(ctx context.Context) ([]engine.ProjectInfo, error) {
	srv := compose.NewComposeService(e.dockerCli)

	// List all compose stacks
	stacks, err := srv.List(ctx, api.ListOptions{All: true})
	if err != nil {
		return nil, fmt.Errorf("failed to list projects: %w", err)
	}

	projects := make([]engine.ProjectInfo, 0, len(stacks))
	for _, stack := range stacks {
		// Get detailed status for each project
		containers, err := srv.Ps(ctx, stack.Name, api.PsOptions{All: true})
		if err != nil {
			// Skip projects we can't query
			continue
		}

		services := make([]engine.ServiceInfo, 0, len(containers))
		for _, c := range containers {
			ports := make([]string, 0, len(c.Publishers))
			for _, p := range c.Publishers {
				if p.PublishedPort > 0 {
					ports = append(ports, fmt.Sprintf("%s:%d->%d/%s",
						p.URL, p.PublishedPort, p.TargetPort, p.Protocol))
				}
			}

			services = append(services, engine.ServiceInfo{
				Name:      c.Service,
				Container: c.Name,
				State:     c.State,
				Health:    c.Health,
				Ports:     ports,
			})
		}

		projects = append(projects, engine.ProjectInfo{
			Name:       stack.Name,
			Status:     stack.Status,
			ConfigFile: stack.ConfigFiles,
			Services:   services,
		})
	}

	return projects, nil
}

// Logs streams logs from a project's services.
func (e *Engine) Logs(ctx context.Context, projectName string, services []string, follow bool, tail int, writer io.Writer) error {
	srv := compose.NewComposeService(e.dockerCli)

	// Build tail string
	tailStr := "all"
	if tail > 0 {
		tailStr = fmt.Sprintf("%d", tail)
	}

	consumer := &logConsumer{writer: writer}

	return srv.Logs(ctx, projectName, consumer, api.LogOptions{
		Services: services,
		Follow:   follow,
		Tail:     tailStr,
	})
}

// logConsumer implements the compose log consumer interface
type logConsumer struct {
	writer io.Writer
}

func (c *logConsumer) Log(containerName, message string) {
	fmt.Fprintf(c.writer, "%s | %s\n", containerName, message)
}

func (c *logConsumer) Err(containerName, message string) {
	fmt.Fprintf(c.writer, "%s | %s\n", containerName, message)
}

func (c *logConsumer) Status(containerName, message string) {
	// Optionally log status messages
}

func (c *logConsumer) Register(containerName string) {
	// Called when a new container starts being logged
}
