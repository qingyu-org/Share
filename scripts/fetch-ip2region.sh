#!/usr/bin/env bash
# Download the latest ip2region IPv4 + IPv6 xdb databases for embedding.
# Called by Docker builds and release packaging; the files are intentionally
# gitignored and refreshed on every build.
set -euo pipefail

dest="${1:-internal/ipdata/data}"
mkdir -p "$dest"

fetch_one() {
  local name="$1"
  shift
  local tmp
  tmp="$(mktemp "${dest}/.${name}.XXXXXX.tmp")"
  for url in "$@"; do
    echo "fetch-ip2region: downloading ${name} from ${url}"
    if curl -fSL --retry 3 --retry-delay 2 --connect-timeout 20 --max-time 300 "$url" -o "$tmp"; then
      local size
      size="$(wc -c < "$tmp" | tr -d '[:space:]')"
      if [ "$size" -ge 1048576 ]; then
        mv -f "$tmp" "${dest}/${name}"
        echo "fetch-ip2region: saved ${dest}/${name} (${size} bytes)"
        return 0
      fi
      echo "fetch-ip2region: ${url} returned too small file (${size} bytes)" >&2
    else
      echo "fetch-ip2region: failed to download ${url}" >&2
    fi
  done
  rm -f "$tmp"
  echo "fetch-ip2region: unable to download ${name}" >&2
  return 1
}

fetch_one ip2region_v4.xdb \
  "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb" \
  "https://cdn.jsdelivr.net/gh/lionsoul2014/ip2region@master/data/ip2region_v4.xdb"

fetch_one ip2region_v6.xdb \
  "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v6.xdb" \
  "https://cdn.jsdelivr.net/gh/lionsoul2014/ip2region@master/data/ip2region_v6.xdb"

echo "fetch-ip2region: IPv4 + IPv6 databases ready in ${dest}"
