---
layout: home

hero:
  name: "QingyuShare"
  text: "Share files like picking up a package"
  tagline: Multi-user, deduplicated, secure self-hosted file and text sharing
  image:
    src: /logo_small.png
    alt: QingyuShare
  actions:
    - theme: brand
      text: Get Started
      link: /en/guide/getting-started
    - theme: alt
      text: Live Demo
      link: https://share.liushen.fun
    - theme: alt
      text: Deployment Guide
      link: /en/guide/getting-started#docker-deployment-recommended

features:
  - icon: 01
    title: Multi-user console
    details: Admins and users share one interface; accounts are permanent, email auth starts locked until SMTP is tested, and admins configure expiry, file renewal, rate limits, and blacklists
  - icon: 02
    title: Content deduplication
    details: Identical files reuse one stored object via ref_cnt; deleting or expiry only releases references
  - icon: 03
    title: Flexible expiry
    details: Expire by time or finite retrieval count; permanent shares are blocked and expired shares are cleaned up automatically
  - icon: 04
    title: Own your data
    details: Local, S3, OneDrive, WebDAV, and OpenDAL storage backends
---

## Start in 30 seconds

```bash
docker run -d --restart unless-stopped \
  -p 12345:12345 \
  -v ./data:/app/data \
  -e APP_ENV=production \
  -e LOG_LEVEL=warning \
  --log-opt max-size=10m \
  --log-opt max-file=3 \
  --name qingyu-share \
  ghcr.io/qingyu-org/share:2.22.0 # x-release-please-version
```

Open `http://localhost:12345` and complete the first-run setup.

<div class="doc-paths">
  <a class="doc-path" href="/en/guide/getting-started">
    <span>Get started</span>
    <strong>Deploy, initialize, and upgrade</strong>
    <small>Run QingyuShare from a clean server →</small>
  </a>
  <a class="doc-path" href="/en/guide/storage">
    <span>Operate</span>
    <strong>Storage, configuration, and security</strong>
    <small>Choose production-ready storage and protection →</small>
  </a>
  <a class="doc-path" href="/en/api/">
    <span>Integrate</span>
    <strong>API and upload workflows</strong>
    <small>Build on sharing, chunked uploads, and administration →</small>
  </a>
</div>

## Interface preview

<p align="center">
  <img src="/screenshots/retrieve.webp" alt="Retrieve files" width="860" />
</p>

<p align="center">
  <img src="/screenshots/send.webp" alt="Send files" width="48%" />
  &nbsp;
  <img src="/screenshots/dashboard.webp" alt="Admin dashboard" width="48%" />
</p>

<table>
<tr>
<td width="33%"><img src="/screenshots/login.webp" alt="Admin login" /></td>
<td width="33%"><img src="/screenshots/files.webp" alt="File management" /></td>
<td width="33%"><img src="/screenshots/settings.webp" alt="System settings" /></td>
</tr>
</table>

::: warning Responsible use
Use QingyuShare only for lawful file and text sharing. Operators are responsible for deployment security, data compliance, and content moderation.
:::
