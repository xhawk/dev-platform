# dev-platformin palautus tyhjästä (bare-metal restore)

Tämä ohje palauttaa dev-platformin (Proxmox VM 120, 192.168.50.28) toimintaan tästä reposasta.
Lähde: kaikki tässä repossa olevat tiedostot on kaivettu käynnissä olevasta VM:stä 2026-12-10.

## 1. Luo VM Proxmoxiin (node: carinae)

Luo VM 120 tai muu vapaa ID samoilla asetuksilla kuin `proxmox/vm-120-config.conf`:

- **Nimi:** dev-platform, **OS:** Linux 6.x (l26), **machine:** q35, **CPU:** host, **cores:** 2, **RAM:** 2048
- **Levy:** 32G, väylä virtio-scsi-single, levy talteen `nvme`-storageen
- **CD:** ubuntu-26.04-live-server-amd64.iso (ide2)
- **Verkko:** virtio, MAC `BC:24:11:54:3B:33`, bridge vmbr0
- **Cloud-init:** user-data ks. `proxmox/cloud-init/user-data.yaml`, network ks. `proxmox/cloud-init/network-config.yaml`, ciuser `xhawk`, nameserver 192.168.50.2, ipconfig0 `ip=192.168.50.28/24,gw=192.168.50.1`
- **QEMU guest agent:** enabled (agent: 1), serial0 socket

Asenna Ubuntu 26.04 LTS normaalisti (subiquity kirjoittaa lopullisen verkon `server/netplan-00-installer-config.yaml` mukaan — staattinen 192.168.50.28/24, gw 192.168.50.1, DNS 192.168.50.2).

## 2. Perusasetukset VM:lle

```bash
sudo apt update && sudo apt upgrade -y
sudo apt install -y docker.io docker-compose-v2 qemu-guest-agent curl
# tai docker-ce reposta — kummallakin compose v2 toimii komennolla `docker compose`

sudo usermod -aG docker xhawk
# docker daemon -asetukset:
sudo cp server/docker-daemon.json /etc/docker/daemon.json
sudo systemctl restart docker

# Tailscale:
curl -fsSL https://tailscale.com/install.sh | sh
sudo cp server/tailscaled.default /etc/default/tailscaled
sudo systemctl enable --now tailscaled
sudo tailscale up --ssh   # hyväksy laite admin-consolessa (login.tailscale.com)
# Tailscale-IP pitäisi olla 100.123.237.50 (ks. README)
```

Tarkista että guest agent on päällä: `sudo systemctl enable --now qemu-guest-agent`.

## 3. Docker-verkko

```bash
docker network create caddy_proxy   # subnet 172.18.0.0/16, gw 172.18.0.1 (oletus käy)
```

## 4. Caddy (reverse proxy ensin pystyyn)

```bash
sudo mkdir -p /opt/caddy/conf.d
sudo cp -r caddy/* /opt/caddy/
cd /opt/caddy && sudo docker compose up -d
```

## 5. Sovellukset

```bash
for app in orbit-frontend test-service; do
  sudo mkdir -p /opt/apps/$app
  sudo cp apps/$app/compose.yaml apps/$app/deploy.sh /opt/apps/$app/
  sudo cp apps/$app/.env.example /opt/apps/$app/.env   # täytä GHCR_USER/GHCR_TOKEN käsin!
  sudo chmod +x /opt/apps/$app/deploy.sh
  cd /opt/apps/$app && sudo ./deploy.sh
done
```

`.env` EI mene repoon — GHCR_TOKEN on henkilökohtainen PAT (read:packages), ks. `apps/*/.env.example`.

## 6. DNS ja reititys

- Pi-holessa (192.168.50.2): Local DNS Records `orbit.home.arpa` ja `test.home.arpa` → `192.168.50.28`
- Caddy reitittää `caddy/conf.d/*.caddy` mukaan; reload: `docker exec caddy caddy reload --config /etc/caddy/Caddyfile`
- TLS: Caddy käyttää local CA:ta — root CA jakoon ks. `docs/tailscale-access.md`

## 7. Tarkistus

```bash
docker ps                       # caddy, orbit-frontend, test-service Up
curl -sk https://orbit.home.arpa | head
curl -sk https://test.home.arpa  | head
tailscale status                # 100.123.237.50, BackendState Running
```

## Huomioita
- orbit-frontend tarvitsee docker.sockin (read-only) ja group_add 983 (hostin docker-gid) — ks. compose.yaml
- deploy.sh tekee health checkin ja rollbackin edelliseen imageen jos health failaa
- GitHub Actions -deploy (ks. docs/deployment.md) ajaa saman deploy.sh:n Tailscale+SSH-yhteydellä
