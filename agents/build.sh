#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")"

IMAGE_NAME="${IMAGE_NAME:-agents}"
IMAGE_TAG="${IMAGE_TAG:-v1}"
IMAGE_TAR="${IMAGE_TAR:-/tmp/agents.tar}"

docker buildx build \
  --output "type=docker,dest=${IMAGE_TAR}" \
  --tag "${IMAGE_NAME}:${IMAGE_TAG}" \
  .

if ! command -v k3s >/dev/null 2>&1; then
  echo "k3s command not found; built image archive at ${IMAGE_TAR} but could not import it" >&2
  exit 1
fi

if [[ "${EUID}" -eq 0 ]]; then
  k3s ctr images import "${IMAGE_TAR}"
else
  sudo k3s ctr images import "${IMAGE_TAR}"
fi
