#!/bin/bash
# Aivo-botin deploy dev-platformille (ei GHCR:ää, buildataan paikallisesti).
set -euo pipefail
cd "$(dirname "$0")"
set -a; [ -f .env ] && source .env; set +a

docker compose build
docker compose up -d

# health check: kontti pystyssä ja botti ilmoittanut käynnistyneensä
for i in $(seq 1 30); do
  if docker inspect aivo-bot --format '{{.State.Running}}' 2>/dev/null | grep -q true \
     && docker logs aivo-bot 2>&1 | grep -q "Botti käynnissä"; then
    echo "HEALTH OK"
    exit 0
  fi
  sleep 2
done

echo "HEALTH FAILED"
docker logs --tail 50 aivo-bot || true
exit 1
