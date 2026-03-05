// Package engine defines the interface for container orchestration.
package engine

import (
	"context"
	"io"
)

// Orchestrator defines the interface for container orchestration backends.
type Orchestrator interface {
	// Up brings up a compose stack, creating/updating containers as needed.
	Up(ctx context.Context, name string, workDir string, composeFiles []string, envs map[string]string, writer io.Writer) error

	// Down stops and removes a compose stack.
	Down(ctx context.Context, name string, workDir string, writer io.Writer) error

	// Status returns the current status of a compose stack.
	Status(ctx context.Context, name string, workDir string) (StackStatus, error)

	// Exec executes a command in a running container.
	Exec(ctx context.Context, projectName string, workDir string, opts ExecOptions, writer io.Writer) error

	// ListProjects returns all compose projects managed by medws on this host.
	ListProjects(ctx context.Context) ([]ProjectInfo, error)

	// Logs streams logs from a project's services.
	Logs(ctx context.Context, projectName string, services []string, follow bool, tail int, writer io.Writer) error
}

// ProjectInfo represents a running compose project.
type ProjectInfo struct {
	Name       string
	Status     string
	ConfigFile string
	Services   []ServiceInfo
}

// ServiceInfo represents a service within a project.
type ServiceInfo struct {
	Name      string
	Container string
	State     string
	Health    string
	Ports     []string
}

// ExecOptions configures command execution in a container.
type ExecOptions struct {
	// Container is the service name to exec into
	Container string

	// Command is the command to execute
	Command []string

	// User to run the command as (optional, e.g., "1000:1000")
	User string

	// WorkDir inside the container (optional)
	WorkDir string

	// ComposeFiles for loading the project (needed to resolve service names)
	ComposeFiles []string

	// Envs for variable substitution in compose files
	Envs map[string]string

	// Interactive enables TTY allocation
	Interactive bool
}

// StackStatus represents the current state of a compose stack.
type StackStatus struct {
	Name     string
	Status   StackStatusValue
	Services int
	Running  int
}

// StackStatusValue represents possible stack states.
type StackStatusValue int

//go:generate stringer -type=StackStatusValue
const (
	StatusUnknown StackStatusValue = iota
	StatusRunning
	StatusStopped
	StatusPartial
)
