#!/usr/bin/env bash
# Build only. Deployment is a separate operator action and is never triggered here.
set -euo pipefail
cd "$(dirname "$0")/.."
revision=$(git rev-parse HEAD)
# Hash the complete source set, including newly created files, without secrets.
source_hash=$(python3 - <<'PY'
import hashlib, pathlib, subprocess
paths = subprocess.check_output(['git', 'ls-files', '-z', '--cached', '--others', '--exclude-standard']).split(b'\0')
h = hashlib.sha256()
for raw in sorted(set(paths)):
    if not raw:
        continue
    path = pathlib.Path(raw.decode())
    if path.is_file():
        h.update(raw + b'\0')
        h.update(path.read_bytes())
print(h.hexdigest()[:12])
PY
)
release="${LITTLY_RELEASE:-${revision:0:12}-${source_hash}}"
prefix="${LITTLY_IMAGE_PREFIX:-littly}"
output="${LITTLY_BUILD_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/littly-build.XXXXXX")}"
mkdir -p "$output"
umask 077
# Create missing deployment credentials without replacing existing entries.
touch .env
for key in LITTLY_ADMIN_TOKEN LITTLY_BRIDGE_TOKEN VOICE_TOKEN_SECRET MEMOH_INTERNAL_RPC_SHARED_SECRET; do
  if ! awk -F= -v key="$key" '$1==key && length($2)>0 {found=1} END {exit !found}' .env; then
    if awk -F= -v key="$key" '$1==key {found=1} END {exit !found}' .env; then
      echo "${key} has an empty .env entry; set it before deployment" >&2
      exit 1
    fi
    printf '%s=%s\n' "$key" "$(openssl rand -hex 32)" >> .env
  fi
done
chmod 600 .env
build_time=$(git show -s --format=%cI HEAD)
for component in server web desktop voice-bridge wechat-bridge; do
  context=.
  dockerfile="docker/Dockerfile.${component}"
  case "$component" in voice-bridge|wechat-bridge) context="$component"; dockerfile="$component/Dockerfile";; esac
  docker build --build-arg "COMMIT_HASH=$revision" --build-arg "VERSION=$release" --build-arg "BUILD_TIME=$build_time" --label "org.opencontainers.image.revision=$revision" --iidfile "$output/$component.iid" -f "$dockerfile" -t "$prefix/$component:$release" "$context"
done
printf 'LITTLY_RELEASE=%s\nLITTLY_IMAGE_PREFIX=%s\n' "$release" "$prefix" > "$output/release.env"
printf 'Built %s; image IDs and release.env: %s\nNo services started.\n' "$release" "$output"
