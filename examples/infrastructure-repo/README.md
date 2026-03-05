# Acme Corp Infrastructure

This repository is the **single source of truth** for all Acme Corp deployments. MedWS controllers on each node continuously sync this desired state with running containers.

## Architecture

```
┌─────────────────────────────────────────────────────────────────┐
│                    INFRASTRUCTURE REPO                          │
│                                                                 │
│  base-projects/           # Application definitions             │
│  └── acme-stack/          # Our full-stack app                  │
│      ├── docker-compose.yml    # Core services                  │
│      ├── compose.local.yml     # Local: SQLite                  │
│      ├── compose.review.yml    # Review: MySQL (ephemeral)      │
│      ├── compose.staging.yml   # Staging: External DB           │
│      └── compose.prod.yml      # Prod: MariaDB + resources      │
│                                                                 │
│  nodes/                   # Deployment topology                 │
│  ├── localhost/           # Dev machine                         │
│  │   └── deployments.yaml      # 1 local instance               │
│  ├── vm-review-01/        # Review apps server                  │
│  │   └── deployments.yaml      # N review apps                  │
│  ├── vm-staging-01/       # Staging server                      │
│  │   └── deployments.yaml      # 1 staging instance             │
│  └── vm-prod-01/          # Production server                   │
│      └── deployments.yaml      # 1 production instance          │
└─────────────────────────────────────────────────────────────────┘
```

## The Stack

```
┌─────────────────────────────────────────────────────────────────┐
│                        acme-stack                               │
│                                                                 │
│  ┌─────────────────┐                                           │
│  │  proxy (nginx)  │ :${PROXY_PORT}                            │
│  │  Routes:        │                                           │
│  │  / → frontend   │                                           │
│  │  /api → api     │                                           │
│  └────────┬────────┘                                           │
│      ┌────┴────┐                                               │
│      ▼         ▼                                               │
│  ┌────────┐ ┌────────┐                                         │
│  │frontend│ │  api   │                                         │
│  │(nginx) │ │ (Go)   │                                         │
│  └────────┘ └───┬────┘                                         │
│                 │                                               │
│           ┌─────┴─────┐                                         │
│           ▼           ▼                                         │
│      ┌────────┐  ┌────────┐                                     │
│      │ cache  │  │   db   │                                     │
│      │(redis) │  │(varies)│                                     │
│      └────────┘  └────────┘                                     │
└─────────────────────────────────────────────────────────────────┘
```

## Environment Differences

| Aspect | Local | Review | Staging | Production |
|--------|-------|--------|---------|------------|
| Database | SQLite (embedded) | MySQL 8 (ephemeral) | External MySQL (shared) | MariaDB 11 (dedicated) |
| Memory (API) | 256M | 512M | 512M | 1G |
| Memory (DB) | - | 512M | External | 2G |
| Port | 8080 | 8000-8003 | 80 | 80 |
| Logging | debug | info | info | warn |
| Instances | 1 | Many (per MR) | 1 | 1 |
| Image Tag | latest | branch | v2.1.0-rc1 | v2.1.0 |

## Key Concepts

### 1. Separation of Concerns

**Application Repo** (owned by developers):
- `docker-compose.yml` - "What does my app look like?"
- `compose.*.yml` - "What's different per environment?"

**Infrastructure Repo** (owned by platform team):
- `deployments.yaml` - "What should run where?"

### 2. Compose File Layering

```yaml
# Base: Core services everyone needs
docker-compose.yml:
  services: [proxy, frontend, api, cache]

# Local overlay: SQLite, no DB container
compose.local.yml:
  api.environment.DB_TYPE: sqlite

# Review overlay: Add ephemeral MySQL
compose.review.yml:
  services: [db]  # MySQL 8
  api.environment.DB_TYPE: mysql

# Staging overlay: External shared DB
compose.staging.yml:
  api.environment.DB_HOST: db.staging.internal
  # No DB service - uses external

# Prod overlay: Add MariaDB + resources
compose.prod.yml:
  services: [db]  # MariaDB 11
  api.deploy.resources.limits.memory: 1G
```

### 3. Deployment Manifest

```yaml
# nodes/vm-review-01/deployments.yaml
deployments:
  - project: acme-stack
    environment: review-feature-auth   # Unique per review app
    compose_files:
      - base-projects/acme-stack/docker-compose.yml
      - base-projects/acme-stack/compose.review.yml
    env_overrides:
      PROXY_PORT: "8001"               # Unique port per review app
      DB_NAME: "acme_review_auth"      # Unique DB per review app
```

## Workflows

### Deploy a New Review App

When MR !999 is opened, CI adds to `nodes/vm-review-01/deployments.yaml`:

```yaml
  - project: acme-stack
    environment: review-mr-999
    compose_files:
      - base-projects/acme-stack/docker-compose.yml
      - base-projects/acme-stack/compose.review.yml
    env_overrides:
      PROXY_PORT: "8010"
```

Then pushes. MedWS controller sees the change and deploys.

### Remove a Review App

When MR !999 is merged, CI removes the entry (or sets `enabled: false`).

MedWS controller sees the change and removes the deployment.

### Promote to Production

1. Test passes on review environment
2. Update `nodes/vm-prod-01/deployments.yaml`:
   ```yaml
   image_tag: v2.2.0  # Bump version
   ```
3. Push (through PR review)
4. MedWS controller on prod node deploys the new version

## Running MedWS

```bash
# On localhost (development)
medwsd \
  -repo-url git@github.com:acme/infrastructure.git \
  -hostname localhost \
  -sync-interval 30s

# On vm-review-01 (review apps server)
medwsd \
  -repo-url git@github.com:acme/infrastructure.git \
  -hostname vm-review-01 \
  -sync-interval 30s

# On vm-staging-01 (staging)
medwsd \
  -repo-url git@github.com:acme/infrastructure.git \
  -hostname vm-staging-01 \
  -sync-interval 30s

# On vm-prod-01 (production)
medwsd \
  -repo-url git@github.com:acme/infrastructure.git \
  -hostname vm-prod-01 \
  -sync-interval 60s
```

## What MedWS Injects

These environment variables are automatically available in compose files:

| Variable | Example | Description |
|----------|---------|-------------|
| `MEDWS_PROJECT` | `acme-stack` | Project name |
| `MEDWS_ENV` | `review-mr-999` | Environment name |
| `MEDWS_VERSION` | `review-mr-999` | Image tag (defaults to env) |
| `MEDWS_BASE_DIR` | `/opt/medws/acme-stack` | Project base path |
| `MEDWS_ENV_DIR` | `/opt/medws/acme-stack/review-mr-999` | Environment path |
| `MEDWS_ENV_DATA_DIR` | `/opt/medws/.../data` | Data directory for volumes |

## x-medws Extension

Compose files can include MedWS-specific configuration:

```yaml
x-medws:
  api_version: "medws.core/v1"
  
  # Provision host directories for bind mounts
  host_volumes:
    - name: "db-data"
      owner: "999:999"  # MySQL UID:GID
  
  # Post-deployment hooks
  hooks:
    post_start:
      - name: "Run Migrations"
        container: "api"
        command: ["./migrate", "up"]
        conditions:
          environment: "*review*"  # Only on review envs
```

## Directory Structure

```
infrastructure/
├── README.md
├── base-projects/
│   └── acme-stack/
│       ├── docker-compose.yml      # Base: proxy, frontend, api, cache
│       ├── compose.local.yml       # Local: SQLite, debug logging
│       ├── compose.review.yml      # Review: + MySQL, test data
│       ├── compose.staging.yml     # Staging: external DB, intermediate
│       ├── compose.prod.yml        # Prod: + MariaDB, resources
│       └── config/
│           ├── nginx-proxy.conf    # Nginx configuration
│           └── index.html          # Frontend placeholder
└── nodes/
    ├── localhost/
    │   └── deployments.yaml        # 1 local dev instance
    ├── vm-review-01/
    │   └── deployments.yaml        # Multiple review apps
    ├── vm-staging-01/
    │   └── deployments.yaml        # Staging instance
    └── vm-prod-01/
        └── deployments.yaml        # Production instance
```