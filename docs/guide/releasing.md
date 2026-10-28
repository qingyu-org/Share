# 版本发布

发布只需要在 GitHub Actions 中手动运行 **Release** 工作流并输入版本号（例如 `2.9.0` 或 `v2.9.0`）。

工作流会依次完成：

1. 校验版本号格式与标签是否已存在。
2. 同步 `VERSION`、`.release-please-manifest.json`、`docker-compose.yml`、README 和文档首页中的镜像版本。
3. 提交 `chore(release): vX.Y.Z` 到 `master`，创建并推送 `vX.Y.Z` 标签。
4. 创建 GitHub Release，自动生成变更说明；勾选预发布时标记为 prerelease。
5. 触发 `docker-image.yml` 构建 `linux/amd64`、`linux/arm64` 镜像。

镜像会推送到：

- GHCR：`ghcr.io/<owner>/<repo>`
- Docker Hub：`<DOCKER_USERNAME>/filecodebox`（配置了 `DOCKER_USERNAME` / `DOCKER_PASSWORD` Secrets 时）

正式版本同时发布 `X.Y.Z`、`X.Y` 和 `latest`；预发布版本不会移动 `latest`。分支构建继续使用 `dev` 或 `edge-*` 标签。

首次启用前，请在 GitHub 仓库完成以下设置：

- `Settings → Actions → General → Workflow permissions` 选择读写权限，允许工作流提交版本变更、打标签并创建 Release。
- 如需要 Docker Hub，配置 `DOCKER_USERNAME` 和 `DOCKER_PASSWORD` Actions Secrets；未配置时只推送 GHCR。
- 保护分支如禁止直接推送 `master`，请为 GitHub Actions 放行，或改为允许工作流创建发布提交。

后端运行版本来自 `VERSION`。正式标签必须与 `VERSION` 完全一致。Docker 镜像的 OCI 标签记录后端与两个前端仓库当次解析到的精确提交，便于定位构建内容。
