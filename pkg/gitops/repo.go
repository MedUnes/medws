package gitops

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/plumbing/transport/ssh"
)

// GitRepo manages a local clone of the infrastructure repository.
type GitRepo struct {
	config   RepoConfig
	localDir string
	repo     *git.Repository
	auth     transport.AuthMethod
}

// NewGitRepo creates a new git repository manager.
func NewGitRepo(config RepoConfig, localDir string) (*GitRepo, error) {
	g := &GitRepo{
		config:   config,
		localDir: localDir,
	}

	// Setup authentication
	if err := g.setupAuth(); err != nil {
		return nil, fmt.Errorf("failed to setup auth: %w", err)
	}

	return g, nil
}

// setupAuth configures authentication based on config.
func (g *GitRepo) setupAuth() error {
	if g.config.SSHKeyPath != "" {
		// SSH key authentication
		publicKeys, err := ssh.NewPublicKeysFromFile("git", g.config.SSHKeyPath, "")
		if err != nil {
			return fmt.Errorf("failed to load SSH key: %w", err)
		}
		g.auth = publicKeys
	} else if g.config.Token != "" {
		// Token authentication (HTTPS)
		g.auth = &http.BasicAuth{
			Username: "git", // Can be anything for token auth
			Password: g.config.Token,
		}
	}
	// If neither is set, auth is nil (public repo)
	return nil
}

// EnsureCloned makes sure the repo is cloned locally.
// If already cloned, does nothing. If not, clones it.
func (g *GitRepo) EnsureCloned(ctx context.Context) error {
	// Check if already cloned
	if g.repo != nil {
		return nil
	}

	// Check if directory exists with a valid repo
	if _, err := os.Stat(filepath.Join(g.localDir, ".git")); err == nil {
		repo, err := git.PlainOpen(g.localDir)
		if err != nil {
			return fmt.Errorf("failed to open existing repo: %w", err)
		}
		g.repo = repo
		return nil
	}

	// Clone fresh
	branch := g.config.Branch
	if branch == "" {
		branch = "main"
	}

	cloneOpts := &git.CloneOptions{
		URL:           g.config.URL,
		Auth:          g.auth,
		ReferenceName: plumbing.NewBranchReferenceName(branch),
		SingleBranch:  true,
		Depth:         1, // Shallow clone for efficiency
	}

	repo, err := git.PlainCloneContext(ctx, g.localDir, false, cloneOpts)
	if err != nil {
		return fmt.Errorf("failed to clone: %w", err)
	}

	g.repo = repo
	return nil
}

// Fetch fetches latest changes from remote without applying them.
func (g *GitRepo) Fetch(ctx context.Context) error {
	if g.repo == nil {
		return fmt.Errorf("repo not initialized, call EnsureCloned first")
	}

	err := g.repo.FetchContext(ctx, &git.FetchOptions{
		Auth:  g.auth,
		Depth: 1,
	})
	if err != nil && err != git.NoErrAlreadyUpToDate {
		return fmt.Errorf("fetch failed: %w", err)
	}

	return nil
}

// Pull fetches and applies latest changes (hard reset to origin/branch).
// Returns true if there were changes, false if already up to date.
func (g *GitRepo) Pull(ctx context.Context) (bool, error) {
	if g.repo == nil {
		return false, fmt.Errorf("repo not initialized, call EnsureCloned first")
	}

	// Get current HEAD
	headBefore, err := g.repo.Head()
	if err != nil {
		return false, fmt.Errorf("failed to get HEAD: %w", err)
	}

	// Fetch latest
	if err := g.Fetch(ctx); err != nil {
		return false, err
	}

	// Get worktree
	wt, err := g.repo.Worktree()
	if err != nil {
		return false, fmt.Errorf("failed to get worktree: %w", err)
	}

	// Hard reset to origin/branch
	branch := g.config.Branch
	if branch == "" {
		branch = "main"
	}
	remoteBranch := plumbing.NewRemoteReferenceName("origin", branch)

	ref, err := g.repo.Reference(remoteBranch, true)
	if err != nil {
		return false, fmt.Errorf("failed to get remote ref: %w", err)
	}

	err = wt.Reset(&git.ResetOptions{
		Commit: ref.Hash(),
		Mode:   git.HardReset,
	})
	if err != nil {
		return false, fmt.Errorf("failed to reset: %w", err)
	}

	// Check if HEAD changed
	headAfter, err := g.repo.Head()
	if err != nil {
		return false, fmt.Errorf("failed to get HEAD after reset: %w", err)
	}

	return headBefore.Hash() != headAfter.Hash(), nil
}

// HeadCommit returns the current HEAD commit hash.
func (g *GitRepo) HeadCommit() (string, error) {
	if g.repo == nil {
		return "", fmt.Errorf("repo not initialized")
	}

	head, err := g.repo.Head()
	if err != nil {
		return "", err
	}

	return head.Hash().String()[:12], nil
}

// LocalDir returns the local directory path.
func (g *GitRepo) LocalDir() string {
	return g.localDir
}

// LastFetchTime returns when the repo was last fetched.
// This is approximated by the mtime of .git/FETCH_HEAD
func (g *GitRepo) LastFetchTime() time.Time {
	fetchHead := filepath.Join(g.localDir, ".git", "FETCH_HEAD")
	info, err := os.Stat(fetchHead)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
