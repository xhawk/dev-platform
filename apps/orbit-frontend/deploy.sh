#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")"
_IMAGE_TAG="${IMAGE_TAG:-}"
set -a; [ -f .env ] && source .env; set +a
[ -n "$_IMAGE_TAG" ] && IMAGE_TAG="$_IMAGE_TAG"

if [ -n "${GHCR_TOKEN:-}" ]; then
  echo "$GHCR_TOKEN" | docker login ghcr.io -u "$GHCR_USER" --password-stdin
fi

# remember current image for rollback
PREVIOUS=$(docker inspect orbit-frontend --format '{{.Config.Image}}' 2>/dev/null || true)

docker compose pull
docker compose up -d

# health check: wait until container answers
for i in $(seq 1 30); do
  if curl -sf http://localhost:$(docker port orbit-frontend 8080 2>/dev/null | cut -d: -f2)/health > /dev/null 2>&1 \
     || docker exec orbit-frontend wget -q -O /dev/null http://localhost:8080/health 2>/dev/null; then
    echo "HEALTH OK"
    docker logout ghcr.io > /dev/null 2>&1 || true
    exit 0
  fi
  sleep 2
done

echo "HEALTH FAILED - rollback"
if [ -n "$PREVIOUS" ]; then
  IMAGE_TAG="${PREVIOUS#ghcr.io/xhawk/orbit-frontend:}" docker compose up -d
fi
docker logout ghcr.io > /dev/null 2>&1 || true
exit 1
