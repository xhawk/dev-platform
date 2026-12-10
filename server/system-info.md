# dev-platform — järjestelmätason asetukset (haettu 2026-12-10)

## OS ja versiot
- Ubuntu 26.04 LTS (Resolute Raccoon), kernel 7.0.0-48-generic, x86_64
- Docker 29.10.1, Docker Compose v5.8.1
- Tailscale 1.106.4-t88274021a-g0d21e28df (deb-paketti, tailscaled käytössä systemd:llä, enabled)
- qemu-guest-agent käytössä (agent: 1 Proxmoxissa) — tarvitaan VM-komentoihin Proxmoxista
- Swap: /swap.img 2G

## Käyttäjät
- `xhawk` (uid 1000): ryhmät sis. sudo (27) ja docker (983)
- root + järjestelmäkäyttäjät; ei muita kirjautumiskelpoisia käyttäjiä

## Docker
- Ryhmä `docker` gid=983, jäsen: xhawk
- `/etc/docker/daemon.json`: ks. `docker-daemon.json` tässä hakemistossa
- Verkko `caddy_proxy` (bridge, subnet 172.18.0.0/16, gw 172.18.0.1) — luodaan käsin, ks. docs/restore.md
- Volyymit: caddy_caddy_data, caddy_caddy_config

## SSH
- sshd oletusasetuksin (ks. alla), lisäksi `Include /etc/ssh/sshd_config.d/*.conf`
- /home/xhawk/.ssh/authorized_keys: 6 julkista avainta (mm. xhawk-vibe, ks. proxmox/cloud-init/user-data.yaml)
- Julkisia avaimia ei säilytetä tässä repossa kokonaisuudessaan; lisää tarvittavat avaimet cloud-initin sshkeys-kenttään tai authorized_keysiin.

```
KbdInteractiveAuthentication no
UsePAM yes
X11Forwarding yes
PrintMotd no
AcceptEnv LANG LC_* COLORTERM NO_COLOR
Subsystem	sftp	/usr/lib/openssh/sftp-server
```

## Palomuuri
- ufw: inactive (ei käytössä)
- iptables: INPUT policy ACCEPT, FORWARD DROP (dockerin säännöt), tailscale0-säännöt ts-input-ketjussa

## Hosts
- hostname: dev-platform
- /etc/hosts sisältää: `192.168.50.28 orbit.home.arpa`

## Ajetut kontit (tilanne 2026-12-10)
| Kontti | Image | Tila |
|---|---|---|
| caddy | caddy:2 | Up, 0.0.0.0:80->80, 0.0.0.0:443->443, 443/udp |
| orbit-frontend | ghcr.io/xhawk/orbit-frontend:latest | Up, 8080/tcp |
| test-service | ghcr.io/xhawk/test-service:7abc49d | Up, 3000/tcp |

Läsnä myös imageina: ghcr.io/xhawk/test-service:d6efd21, traefik/whoami:latest (ei käynnissä).
