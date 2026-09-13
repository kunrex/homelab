#!/usr/bin/env bash
set -euo pipefail

CONFIG_FILE="${CONFIG_FILE:-config.env}"
SECRETS_FILE="${SECRETS_FILE:-secrets.env}"
IMAGE_NAME="${IMAGE_NAME:-sandbox}"
IMAGE_TAG="${IMAGE_TAG:-v1}"
IMAGE_TAR="${IMAGE_TAR:-/tmp/sandbox.tar}"

if [[ ! -f "$CONFIG_FILE" ]]; then
  echo "Missing config file: $CONFIG_FILE" >&2
  exit 1
fi

if [[ ! -f "$SECRETS_FILE" ]]; then
  echo "Missing secrets file: $SECRETS_FILE" >&2
  exit 1
fi

set -a
source "$CONFIG_FILE"
source "$SECRETS_FILE"
set +a

: "${WORKSPACE_UID:?WORKSPACE_UID is required}"
: "${WORKSPACE_GID:?WORKSPACE_GID is required}"
: "${WORKSPACE_USER:?WORKSPACE_USER is required}"
: "${DOCKER_GID:?DOCKER_GID is required}"
: "${WORKSPACE_PASSWORD:?WORKSPACE_PASSWORD is required}"

docker buildx build \
  --output "type=docker,dest=${IMAGE_TAR}" \
  --tag "${IMAGE_NAME}:${IMAGE_TAG}" \
  --build-arg "WORKSPACE_UID=${WORKSPACE_UID}" \
  --build-arg "WORKSPACE_GID=${WORKSPACE_GID}" \
  --build-arg "WORKSPACE_USER=${WORKSPACE_USER}" \
  --build-arg "DOCKER_GID=${DOCKER_GID}" \
  --secret id=workspace_password,env=WORKSPACE_PASSWORD \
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
