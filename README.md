# MedWS

**GitOps for Docker Compose** - Declarative, git-driven deployments for Docker Compose stacks.

MedWS continuously syncs your infrastructure repository with running containers. Push to git, containers update automatically.

## Overview

```
┌─────────────────────────────────────────────────────────────────┐
│                    GIT REPOSITORY                               │
│           (Single Source of Truth)                              │
│                                                                 │
│  base-projects/myapp/docker-compose.yml   # What to deploy      │
│  nodes/vm1/deployments.yaml               # Where to deploy     │
└─────────────────────────────────────────────────────────────────┘
                              │
                              │ git pull (every 30s or webhook)
                              ▼
┌─────────────────────────────────────────────────────────────────┐
│                      medwsd (daemon)                            │
│                                                                 │
│   1. Pull latest from git                                       │
│   2. Read deployments.yaml for this node                        │
│   3. Reconcile: bring actual state to match desired state       │
│   4. Remove orphaned deployments                                │
└─────────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─────────────────────────────────────────────────────────────────┐
│                    DOCKER CONTAINERS                            │
└─────────────────────────────────────────────────────────────────┘
```

## Installation

```bash
# Clone the repository
git clone https://github.com/medunes/medws.git
cd medws

# Build both binaries
make build

# Or manually:
go build -o medwsd ./cmd/medwsd   # Daemon
go build -o medws ./cmd/medws     # CLI
```

## Quick Start

### 1. Create an Infrastructure Repository

```
infrastructure-repo/
├── base-projects/
│   └── myapp/
│       ├── docker-compose.yml      # Your application
│       └── compose.staging.yml     # Environment overlay
└── nodes/
    └── localhost/
        └── deployments.yaml        # What runs on this node
```

**nodes/localhost/deployments.yaml:**
```yaml
api_version: medws.gitops/v1
node: localhost

deployments:
  - project: myapp
    environment: staging
    compose_files:
      - base-projects/myapp/docker-compose.yml
      - base-projects/myapp/compose.staging.yml
    env_overrides:
      APP_PORT: "8080"
```

### 2. Start the Daemon

```bash
medwsd \
  -repo-url git@github.com:yourorg/infrastructure.git \
  -repo-branch main \
  -hostname localhost \
  -sync-interval 30s \
  -data-dir /opt/medws
```

### 3. Use the CLI

```bash
# List all deployments
medws stacks

# View logs
medws logs myapp/staging

# Execute command in container
medws exec myapp/staging api -- sh

# Trigger immediate sync
medws sync
```

## Architecture

MedWS consists of two binaries:

| Binary | Purpose | Runs as |
|--------|---------|---------|
| `medwsd` | GitOps daemon - pulls git, reconciles state | Systemd service |
| `medws` | CLI for operators - logs, exec, status | Interactive |

### Why Two Binaries?

- **CLI talks directly to Docker** - Works even if daemon is down
- **Daemon focuses on GitOps** - Minimal API surface, just sync triggers
- **No lock-in** - Standard compose files, escape to raw `docker compose` anytime

## CLI Commands

```bash
medws stacks                    # List all deployments
medws status [deployment]       # Detailed status
medws logs <dep> [service...]   # Stream logs (-f to follow)
medws exec <dep> <svc> -- cmd   # Execute command in container
medws restart <deployment>      # Restart all services
medws stop <deployment>         # Stop without removing
medws down <deployment>         # Remove completely
medws sync                      # Trigger immediate reconciliation
medws compose <dep> -- <args>   # Passthrough to docker compose
```

### Examples

```bash
# Stream API logs
medws logs acme-stack/production api -f

# Rails console
medws exec acme-stack/staging api -- rails console

# Database shell
medws exec acme-stack/production db -- mysql -u root -p

# Raw compose access (escape hatch)
medws compose acme-stack/production -- ps
medws compose acme-stack/production -- pull
```

## Daemon Configuration

```bash
medwsd [flags]

Flags:
  -repo-url string        Git repository URL (required)
  -repo-branch string     Git branch to track (default "main")
  -repo-dir string        Local directory for git clone (default "/var/lib/medws/repo")
  -data-dir string        Base directory for deployment data (default "/opt/medws")
  -hostname string        This node's identifier (default: system hostname)
  -sync-interval duration How often to sync (default 30s)
  -addr string            HTTP server address (default ":8080")
  -ssh-key string         Path to SSH key for git auth
  -git-token string       Token for git HTTPS auth
  -webhook-secret string  Secret for webhook validation
  -dry-run                Enable dry-run mode
  -debug                  Enable debug logging
```

### Systemd Service

```ini
# /etc/systemd/system/medwsd.service
[Unit]
Description=MedWS GitOps Daemon
After=network.target docker.service
Requires=docker.service

[Service]
Type=simple
ExecStart=/usr/local/bin/medwsd \
  -repo-url git@github.com:yourorg/infrastructure.git \
  -hostname %H \
  -sync-interval 30s
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
```

## Infrastructure Repository Structure

```
infrastructure-repo/
├── README.md
├── base-projects/           # Application definitions
│   └── acme-stack/
│       ├── docker-compose.yml      # Base services
│       ├── compose.local.yml       # Local: SQLite
│       ├── compose.review.yml      # Review: + MySQL
│       ├── compose.staging.yml     # Staging: external DB
│       └── compose.prod.yml        # Prod: + MariaDB, resources
└── nodes/                   # Per-node deployment manifests
    ├── localhost/
    │   └── deployments.yaml
    ├── vm-review-01/
    │   └── deployments.yaml
    └── vm-prod-01/
        └── deployments.yaml
```

### deployments.yaml Format

```yaml
api_version: medws.gitops/v1
node: vm-prod-01

deployments:
  - project: acme-stack
    environment: production
    image_tag: v2.1.0              # Optional: explicit version
    enabled: true                   # Optional: disable without removing
    compose_files:
      - base-projects/acme-stack/docker-compose.yml
      - base-projects/acme-stack/compose.prod.yml
    env_overrides:
      APP_PORT: "80"
      LOG_LEVEL: "warn"
```

## x-medws Extension

Add MedWS-specific configuration to your compose files:

```yaml
x-medws:
  api_version: "medws.core/v1"
  
  # Provision host directories for bind mounts
  host_volumes:
    - name: "db-data"
      owner: "999:999"    # MySQL UID:GID
  
  # Post-deployment hooks
  hooks:
    post_start:
      - name: "Run Migrations"
        container: "api"
        command: ["./migrate", "up"]
        conditions:
          environment: "*review*"   # Glob pattern
```

### Auto-Injected Environment Variables

These are automatically available in your compose files:

| Variable | Example | Description |
|----------|---------|-------------|
| `MEDWS_PROJECT` | `acme-stack` | Project name |
| `MEDWS_ENV` | `production` | Environment name |
| `MEDWS_VERSION` | `v2.1.0` | Image tag |
| `MEDWS_BASE_DIR` | `/opt/medws/acme-stack` | Project directory |
| `MEDWS_ENV_DATA_DIR` | `.../production/data` | Data directory |

## Emergency Manual Control

If medwsd is unavailable, you can control deployments directly:

### Option 1: Use medws compose (recommended)

```bash
medws compose acme-stack/production -- logs -f
medws compose acme-stack/production -- restart api
```

### Option 2: Raw docker compose

```bash
cd /var/lib/medws/repo
export MEDWS_PROJECT=acme-stack
export MEDWS_ENV=production
docker compose \
    -f base-projects/acme-stack/docker-compose.yml \
    -f base-projects/acme-stack/compose.prod.yml \
    -p acme-stack-production \
    logs -f
```

## Webhooks

Configure your git provider to POST to `/api/webhook` for immediate sync on push:

**GitLab:**
- URL: `https://your-server:8080/api/webhook`
- Secret Token: (your webhook secret)
- Trigger: Push events

**GitHub:**
- Payload URL: `https://your-server:8080/api/webhook`
- Secret: (your webhook secret)
- Events: Just the push event

## Development

```bash
# Run tests
make test

# Build
make build

# Run daemon locally
make run

# Format code
make fmt
```

## License

MIT License - see LICENSE file.

## Contributing

Contributions welcome! Please read CONTRIBUTING.md first.