# Releasing

Run the **Publish release** workflow manually in GitHub Actions with a version such as `2.12.0` or `v2.12.0`.

Before releasing, make sure that:

1. `VERSION` is updated to the exact release version and matches `.release-please-manifest.json`, `docker-compose.yml`, the README, and the documentation home page.
2. `release-notes/vX.Y.Z.md` exists and contains both `## 中文` and `## English` level-two headings.
3. CI passes gofmt, go vet, golangci-lint, race tests, and govulncheck.

The workflow then:

1. Validates the SemVer tag, `VERSION`, tag/commit consistency, and bilingual release notes.
2. Runs `go vet`, `go test ./...`, console syntax checks, and govulncheck.
3. Builds six cross-platform archives (Linux/macOS/Windows × amd64/arm64) and `checksums.txt`.
4. Builds and pushes multi-arch `linux/amd64` and `linux/arm64` images to `ghcr.io/qingyu-org/share`.
   - Stable releases publish `X.Y.Z` and `latest`; prereleases publish only `X.Y.Z`.
5. Creates a GitHub Release with all archives, checksums, and the bilingual release notes.

The image build receives `VERSION` and `APP_VERSION` from the release version. The single bundled 2024 theme is pinned in the Dockerfile to a verified upstream commit (with all patches applied) and recorded in OCI labels for traceability. Publishing only needs the default `GITHUB_TOKEN` permissions `contents: write` and `packages: write`; no extra registry secret is required.
