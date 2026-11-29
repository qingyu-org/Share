# Getting Started

## Introduction

FileCodeBox is a simple and efficient file sharing tool that supports temporary file transfer, sharing, and management. This guide will help you quickly deploy and use FileCodeBox.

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
  --name filecodebox \
  ghcr.io/qingyu-org/share:latest
```

The named volume persists configuration and uploaded files across container upgrades.

#### First-run setup and admin account

FileCodeBox has no default account or password. On first start:

1. Open `http://localhost:12345/setup`
2. Set the admin account name (defaults to `admin`), password (at least 8 characters) and site name
3. You are redirected to `http://localhost:12345/console/`

Sign in with the admin account you set during setup (defaults to `admin`) and that password. Create regular users under **Users**, or enable registration. There is no built-in password recovery; deleting `data/filecodebox.db` re-initializes the instance and loses accounts and shares.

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
| `MALLOC_TRIM_THRESHOLD_` | `65536` | glibc heap trim threshold in bytes; lowers resident memory after large transfers (glibc images only) |

Production deployments output only warning, error, and other key events by default. Docker retains at most three 10 MB log files.

### Manual Deployment

Python 3.12 is recommended.

1. Clone the repository
```bash
git clone https://github.com/vastsa/FileCodeBox.git
cd FileCodeBox
```

2. Install dependencies
```bash
python -m venv .venv
# Windows
.venv\Scripts\activate
# macOS / Linux
# source .venv/bin/activate
pip install -r requirements.txt
```

3. Start the service
```bash
python -m uvicorn main:app --host 127.0.0.1 --port 12345
```

The repository does not ship the built `themes/`: running from source gives you a fully usable `/console/`, while the public homepage `/` needs theme assets. Docker builds them automatically.

Behind a reverse proxy, pass `Host` and `X-Forwarded-Proto`, and set `FORWARDED_ALLOW_IPS` (Docker) or `trusted_proxies` (console → Auth & Site) so logs, rate limits and Secure cookies behave correctly.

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
   - Create users under **Users**, and adjust registration, quotas and upload/download policy under **Auth & Site**

## Next Steps

- [Storage Configuration](/en/guide/storage) - Learn how to configure different storage methods
- [Security Settings](/en/guide/security) - Learn how to enhance system security
- [API Documentation](/en/api/) - Learn how to integrate through API
