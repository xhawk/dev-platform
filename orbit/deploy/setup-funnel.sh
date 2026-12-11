#!/bin/sh
# Tailscale Funnel -asetus Orbitin webhook-listenerille (VM 120).
#
# Julkaisee VAIN webhook-portin 8081 julkiseen internetiin (https://<host>.ts.net),
# ei hallintarajapintaa (127.0.0.1:8090). Aja kerran:
#
#   sudo sh orbit/deploy/setup-funnel.sh
#
# Tarkista tila:  tailscale funnel status
set -eu

# Funnel 443 -> localhost:8081 (webhook-listener, vain POST /webhooks/github)
tailscale funnel --bg 8081

sleep 2
tailscale funnel status
echo
echo "Webhook URL GitHubiin:"
echo "  https://$(tailscale funnel status | sed -n 's/.*https:\/\/\([^ ]*\).*/\1/p' | head -1)/webhooks/github"
