# 版本发布

发布只需要在 GitHub Actions 中手动运行 **Publish release** 工作流并输入版本号（例如 `2.12.0` 或 `v2.12.0`）。

发布前请确认：

1. 已更新 `VERSION`（必须与发布版本完全一致）并同步 `.release-please-manifest.json`、`docker-compose.yml`、README 与文档首页中的版本。
2. 已在 `release-notes/vX.Y.Z.md` 写好同时包含 `## 中文` 与 `## English` 两个二级标题的发布说明。
3. CI 通过 gofmt、go vet、golangci-lint、竞态测试与 govulncheck。

工作流会依次完成：

1. 校验版本号格式、`VERSION`、标签是否指向同一提交，并检查双语发布说明。
2. 运行 `go vet`、`go test ./...`、控制台语法检查与 govulncheck。
3. 构建 6 个跨平台压缩包（Linux/macOS/Windows × amd64/arm64）并生成 `checksums.txt`。
4. 构建 `linux/amd64`、`linux/arm64` 镜像并推送到 `ghcr.io/qingyu-org/share`。
   - 正式版本发布 `X.Y.Z` 与 `latest`，预发布版本只发布 `X.Y.Z`。
5. 创建 GitHub Release，上传全部压缩包、校验和及双语发布说明。

镜像构建参数 `VERSION` 与 `APP_VERSION` 来自发布版本；唯一的 2024 主题固定在 Dockerfile 中已验证的上游提交（含全部补丁），并写入 OCI 标签以便追溯构建内容。发布只需要 `GITHUB_TOKEN` 默认权限中的 `contents: write` 与 `packages: write`，无需额外 Registry Secret。
