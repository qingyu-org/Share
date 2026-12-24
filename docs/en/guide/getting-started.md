# Getting Started

## Introduction

QingyuShare is a simple and efficient file sharing tool that supports temporary file transfer, sharing, and management. This guide will help you quickly deploy and use QingyuShare.

## Features

- 🚀 Quick Deployment: Support Docker one-click deployment
- 🔒 Secure & Reliable: File access requires extraction code
- ⏱️ Time Control: Support setting file expiration time
- 📊 Download Limit: Can limit file download times
- 🖼️ File Preview: Support preview of images, videos, audio, and other formats
- 📱 Responsive Design: Perfect adaptation for mobile and desktop

## Deployment Methods

### Docker Deployment (Recommended)

```bash
docker run -d --restart unless-stopped \
  -p 12345:12345 \
  -v fcb-data:/app/data \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  --name qingyu-share \
  ghcr.io/qingyu-org/share:latest
```

The named volume persists configuration and uploaded files across container upgrades.

#### First-run setup and admin account

QingyuShare has no default account or password. On first start:

1. Open `http://localhost:12345/setup`
2. Set the admin account name (defaults to `admin`), password (at least 8 characters) and site name
3. You are redirected to `http://localhost:12345/console/`

Sign in with the admin account you set during setup (defaults to `admin`) and that password. Create regular users under **Users**, or enable registration. If the admin password is lost, stop the service and run `./qingyu-share reset-admin-password` on a host with access to the data directory (Docker: `docker compose stop file-code-box && docker compose run --rm --no-deps file-code-box reset-admin-password`). Accounts and shares are preserved.

| Variable | Default | Description |
|----------|---------|-------------|
| `HOST` | `0.0.0.0` | Service listening address |
| `PORT` | `12345` | Service port |
| `WORKERS` | `1` | Worker count; keep one worker for SQLite deployments |
| `APP_ENV` | `production` (Docker) | Runtime environment; production disables HTTP access logs by default |
| `LOG_LEVEL` | `warning` (Docker) | `debug`, `info`, `warning`, or `error` |
| `ACCESS_LOG` | `false` (production) | Enable HTTP access logs; set to `true` when debugging requests |
| `FORWARDED_ALLOW_IPS` | empty | Which proxies may set `X-Forwarded-*`; set the proxy network behind a reverse proxy, otherwise logs and rate limits only see the proxy IP |
| `TIMEOUT_KEEP_ALIVE` | `5` | HTTP Keep-Alive idle timeout in seconds; raise it behind a reverse proxy to reduce reconnects |
| `REDIS_URL` | empty | Optional Redis URL (`redis://` / `rediss://`); setting it enables Redis by default |
| `REDIS_ENABLED` | follows `REDIS_URL` | Explicitly enable or disable Redis (`1/0`); leave unset to use in-process rate limits and caching |
| `REDIS_PREFIX` | `qingyu:share:` | Shared prefix for rate-limit and cache keys |
| `REDIS_TIMEOUT_SECONDS` | `2` | Redis connect and health-probe timeout (1-30s); request-path calls wait at most 1s before falling back to in-process memory |

Production deployments output only warning, error, and other key events by default. Docker retains at most three 10 MB log files.

### Manual Deployment

Go 1.26 or newer is required.

1. Clone the repository
```bash
git clone https://github.com/qingyu-org/Share.git
cd Share
```

2. Build the binary
```bash
go build -o qingyu-share ./cmd/qingyu-share
```

3. Start the service
```bash
./qingyu-share serve
```

The repository does not ship the built `themes/`: running from source gives you a fully usable `/console/`, while the public homepage `/` needs theme assets. Docker builds them automatically.

Behind a reverse proxy, pass `Host` and `X-Forwarded-Proto`, and set `FORWARDED_ALLOW_IPS` (Docker) or `trusted_proxies` (console → Login verification → Login policy) so logs, rate limits and Secure cookies behave correctly.

## Usage

1. Access the System
   Open browser and visit `http://localhost:12345`

2. Upload Files
   - Click upload button or drag files to upload area
   - Set file expiration time and download limit
   - Get share link and extraction code

3. Download Files
   - Visit share link
   - Enter extraction code
   - Download file

4. Admin Panel
   - Open `http://localhost:12345/setup` on first run and set the admin password
   - Visit `http://localhost:12345/console/` and sign in with the admin account you set during setup
   - Admins can switch between **Admin** and **User** from the top-left; regular users only see the user interface
   - Create users under **Users**, and adjust registration, quotas and upload/download policy under **Login verification → Login policy**

## Next Steps

- [Storage Configuration](/en/guide/storage) - Learn how to configure different storage methods
- [Security Settings](/en/guide/security) - Learn how to enhance system security
- [API Documentation](/en/api/) - Learn how to integrate through API
