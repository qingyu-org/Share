#!/usr/bin/env bash
set -euo pipefail

version="${1:-}"
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
if ! bash "$script_dir/validate-release-version.sh" "$version" >/dev/null; then
  echo "usage: $0 vMAJOR.MINOR.PATCH[-prerelease][+build]" >&2
  exit 2
fi

binary_version="${version#v}"
source_version="$(tr -d '[:space:]' < VERSION)"
if [[ "$source_version" != "$binary_version" ]]; then
  echo "VERSION is $source_version, requested release is $binary_version" >&2
  exit 1
fi

# Refresh the embedded ip2region IPv4/IPv6 databases for every release build.
bash "$script_dir/fetch-ip2region.sh" "$script_dir/../internal/ipdata/data"

output_dir="dist/release"
rm -rf "$output_dir"
mkdir -p "$output_dir"

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  package_name="qingyu-share_${version}_${os}_${arch}"
  package_dir="$output_dir/$package_name"
  extension=""
  if [[ "$os" == "windows" ]]; then
    extension=".exe"
  fi

  mkdir -p "$package_dir/console"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-s -w -X github.com/qingyu-org/Share/internal/version.Version=${binary_version}" \
    -o "$package_dir/qingyu-share$extension" ./cmd/qingyu-share
  cp -R console/. "$package_dir/console"
  cp VERSION LICENSE readme.md readme_en.md "$package_dir"

  if [[ "$os" == "windows" ]]; then
    if command -v zip >/dev/null 2>&1; then
      (cd "$output_dir" && zip -qr "${package_name}.zip" "$package_name")
    else
      (cd "$output_dir" && python3 -c 'import shutil, sys; shutil.make_archive(sys.argv[1], "zip", ".", sys.argv[1])' "$package_name")
    fi
  else
    tar -C "$output_dir" -czf "$output_dir/${package_name}.tar.gz" "$package_name"
  fi
  rm -rf "$package_dir"
done

(cd "$output_dir" && sha256sum -- *.tar.gz *.zip | sort > checksums.txt)
