# Deployment dev-platformille

Sovellukset ajetaan dev-platformin (192.168.50.28) Dockerissa. Julkaisut kulkevat
GHCR:n kautta, ja **Orbit Controller** (`orbit/`, ks. [orbit-controller.md](orbit-controller.md))
hoitaa käyttöönoton webhookin laukaisemana — GitHub Actions ei enää tee SSH-deployta.

```
git push → GitHub Actions (test, build, push GHCR)
        → package-event webhook → Orbit (resolve digest, pull, compose up, health, rollback)
```

## Hakemistorakenne palvelimella

```
/opt/apps/<sovellus>/
├── compose.yaml    # image ghcr.io/xhawk/<repo>:${IMAGE_TAG:-latest}, verkko caddy_proxy
├── .env            # IMAGE_TAG (Orbit päivittää), GHCR_USER, GHCR_TOKEN (ei repoon!)
└── deploy.sh       # vanha malli (SSH) — korvautuu Orbitilla
/opt/orbit/         # Orbit Controller (binääri, config/, systemd-yksikkö)
/var/lib/orbit/     # orbit.db (SQLite: sovellukset, deploymentit, deliveryt)
```

Caddy-reititys: `/opt/caddy/conf.d/<nimi>.caddy` hostilla (bind-mount read-only konttiin), esim.:

```
orbit.home.arpa {
	reverse_proxy orbit-frontend:8080
}
```

Orbitin dashboard: `orbit-api.home.arpa` → `100.123.237.50:8090` (vain Tailscale-verkossa),
ks. `caddy/conf.d/orbit-dashboard.caddy.example`.

Reload: `docker exec caddy caddy reload --config /etc/caddy/Caddyfile`

## Orbit Controller (käytössä)

- Webhook: `POST https://dev-platform.tailcfd11e.ts.net/webhooks/github`
  (Tailscale Funnel → VM:n portti 8081, vain webhook-reitti julki; admin API :8090 vain sisäverkossa/Tailscale-verkossa).
- Rekisteri: `orbit/config/applications.yaml` (GHCR-paketti → sovellus, compose-polku, domain).
- Salaisuudet VM:llä `/etc/orbit/orbit.env`: `ORBIT_WEBHOOK_SECRET`, `GHCR_USER`, `GHCR_READ_TOKEN`.
- Asennus: `orbit/deploy/orbit-server.service` + `orbit/deploy/setup-funnel.sh`.
- Orbit päivittää vain `IMAGE_TAG`-arvon sovelluksen `.env`-tiedostossa — compose.yaml ja Caddy pysyvät ennallaan.

## Vanha malli (SSH-deploy, käytöstä poistumassa)

Repon `.github/workflows/deploy.yml` aiemmin:
1. `build-and-push`: build + push GHCR:ään (`ghcr.io/xhawk/<repo>:latest` ja `:<sha7>`).
2. `deploy`: Tailscale-yhteys → SSH dev-platformille → `cd /opt/apps/<sovellus> && IMAGE_TAG=<sha7> GHCR_TOKEN=... ./deploy.sh`

`deploy.sh` tekee: docker login → compose pull → compose up -d → health check → rollback.

Siirtymä Orbitiin sovellus kerrallaan: rekisteröi webhook repoon, testaa `test-service`,
poista sitten kyseisen sovelluksen SSH-deploy-job Actionsista.

## Uuden sovelluksen lisääminen

1. Uusi repo (malli: `xhawk/orbit-frontend` tai `xhawk/test-service`) + workflow (build+push GHCR) + Dockerfile
   (label `org.opencontainers.image.source`, jotta paketti linkittyy repoon ja webhook laukeaa).
2. Lisää sovellus `orbit/config/applications.yaml` -rekisteriin.
3. Luo palvelimella `/opt/apps/<sovellus>/` (compose.yaml, .env GHCR-tunnuksilla).
4. Lisää `/opt/caddy/conf.d/<nimi>.caddy` + reload.
5. Lisää DNS-tietue Pi-holeen: `<nimi>.home.arpa` → `192.168.50.28`.
6. Rekisteröi repoon webhook (Package-event, secret, Funnel-URL).

## Huomioita

- orbit-frontend hakee sovellukset Orbit-serverin rekisteristä
  (`ORBIT_API_URL=http://100.123.237.50:8090` compose.yamlissa), joten
  dashboard näyttää vain rekisteröidyt sovellukset — ei kaikkia Docker-kontteja
  (caddy, orbit-frontend). Docker-socketin mounttaus (`/var/run/docker.sock:ro`
  + `group_add: ["983"]`) on mukana vain varajärjestelmänä, jos `ORBIT_API_URL`
  ei ole asetettu.
- Health check: Orbit pollaa kontin tilaa (`docker inspect`, `healthy`/`running`) ja tekee
  rollbackin edelliseen digestiin, jos uusi versio ei vastaa.
