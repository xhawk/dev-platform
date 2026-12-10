# Deployment dev-platformille

Jokainen sovellus deployataan dev-platformin (192.168.50.28) Dockeriin samalla mallilla.

## Hakemistorakenne palvelimella

```
/opt/apps/<sovellus>/
├── compose.yaml    # image ghcr.io/xhawk/<repo>:${IMAGE_TAG:-latest}, verkko caddy_proxy, docker.sock tarvittaessa
├── .env            # IMAGE_TAG, GHCR_USER, GHCR_TOKEN (ei repoon!)
└── deploy.sh       # docker login ghcr.io → compose pull → compose up -d → health check → rollback
```

Caddy-reititys: `/opt/caddy/conf.d/<nimi>.caddy` hostilla (bind-mount read-only konttiin), esim:

```
orbit.home.arpa {
	reverse_proxy orbit-frontend:8080
}
```

Reload: `docker exec caddy caddy reload --config /etc/caddy/Caddyfile`

## CI/CD (GitHub Actions)

Repon `.github/workflows/deploy.yml`:
1. `build-and-push`: build + push GHCR:ään (`ghcr.io/xhawk/<repo>:latest` ja `:<sha7>`) jokaisesta main-pushista.
2. `deploy`: Tailscale-yhteys → SSH dev-platformille → `cd /opt/apps/<sovellus> && IMAGE_TAG=<sha7> GHCR_TOKEN=... ./deploy.sh`

Tarvittavat repo-salaisuudet: `TS_AUTHKEY`, `DEV_PLATFORM_HOST`, `DEPLOY_SSH_KEY`, `GHCR_READ_TOKEN`.

## Uuden sovelluksen lisääminen

1. Uusi repo (malli: `xhawk/orbit-frontend` tai `xhawk/test-service`) + workflow + Dockerfile.
2. Kopioi salaisuudet vanhasta reposta (Settings → Secrets) uuteen.
3. Luo palvelimella `/opt/apps/<sovellus>/` (compose.yaml, .env GHCR-tunnuksilla, deploy.sh).
4. Lisää `/opt/caddy/conf.d/<nimi>.caddy` + reload.
5. Lisää DNS-tietue Pi-holeen (Settings → DNS → Local DNS Records): `<nimi>.home.arpa` → `192.168.50.28`.

## Huomioita

- Kontit, jotka tarvitsevat Docker-socketin (esim. orbit), mounttaavat `/var/run/docker.sock:/var/run/docker.sock:ro` ja lisäävät `group_add: ["983"]` (hostin docker-ryhmän gid), koska image ajaa `node`-käyttäjänä.
- Health check: `deploy.sh` pollaa kontin endpointia (`/health`) ja tekee rollbackin edelliseen imageen jos se ei vastaa.
