# dev-platform

Dokumentaatio dev-platformille (192.168.50.28) — Proxmox-VM (carinae, VM 120), jolla pyörii Docker-kontteja.

- **LAN-IP:** 192.168.50.28 (staattinen, gateway 192.168.50.1)
- **Tailscale-IP:** 100.123.237.50
- **Isäntä:** carinae (Proxmox, 192.168.50.3)
- **DNS:** nimi `*.home.arpa` ratkeaa Pi-holella (192.168.50.2)

## Sovellukset

| Nimi | Osoite | Kontti | Kuvaus |
|---|---|---|---|
| Orbit | https://orbit.home.arpa | `orbit-frontend` | Dashboard: näyttää Orbit-rekisterin sovellukset (orbit-serverin API, ei kaikkia Docker-kontteja) |
| test-service | https://test.home.arpa | `test-service` | Health-check -palvelu |
| Caddy | — | `caddy` | Reverse proxy, portit 80/443 |

## Deployment-malli

Katso [docs/deployment.md](docs/deployment.md): jokainen sovellus asuu `/opt/apps/<nimi>/` (compose.yaml + .env), imagen lähde on GHCR, ja Caddy reitittää `*.home.arpa` -osoitteet `conf.d/*.caddy` -tiedostoilla. Käyttöönoton hoitaa **Orbit Controller** (`orbit/`, ks. [docs/orbit-controller.md](docs/orbit-controller.md)): GitHubin GHCR-julkaisun webhook laukaisee deploymentin (pull, compose up, health check, rollback).

## Pääsy Tailscale-kautta

Katso [docs/tailscale-access.md](docs/tailscale-access.md).

## Koodit ja asetukset tässä repossa

VM:n konfiguraatiot on kaivettu käynnissä olevasta VM:stä ja tallennettu tänne palautusta varten:

```
proxmox/                 VM 120:n Proxmox-konfiguraatio + cloud-init
server/                  VM:n järjestelmäasetukset (netplan, docker, tailscale, ssh)
caddy/                   Caddy reverse proxy (Caddyfile, compose, conf.d)
apps/orbit-frontend/     compose.yaml, deploy.sh, .env.example
# Huom: test-service on runtime-sovellus — sen compose/deploy.sh ovat vain
# palvelimella (/opt/apps/test-service), ei tässä repossa.
orbit/                   Orbit Controller (Go): webhook, GHCR, deployment-moottori, dashboard
docs/deployment.md       Deployment-malli (Orbit + vanha SSH-malli)
docs/orbit-controller.md Orbit Controllerin dokumentaatio (vaiheet 1–6)
docs/restore.md          Vaiheittainen ohje: dev-platformin palautus tyhjästä
```

Salaisuudet (GHCR-tokenit, .env-arvot) eivät ole tässä — vain `.env.example`-pohjat. Katso [docs/restore.md](docs/restore.md).
