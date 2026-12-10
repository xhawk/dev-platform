# Pääsy dev-platformin palveluihin Tailscale-kautta

Kun et ole sisäverkossa (192.168.50.0/24), palvelut saa auki Tailscale-yhteydellä.

## Vaihtoehto 1: Split DNS (suositus)

Tailscale admin console (login.tailscale.com) → **DNS** → **Split DNS**:

```
home.arpa  →  nameserver  192.168.50.2   (Pi-hole / Proxima)
```

Edellytys: Proxima (192.168.50.2) on tailnetissä. Sitten kaikki `*.home.arpa` -nimet ratkeavat Pi-holen kautta myös Tailscale-yhteydellä.

## Vaihtoehto 2: hosts-merkintä (nopea)

Lisää omalle koneellesi (`/etc/hosts` tai `C:\Windows\System32\drivers\etc\hosts`):

```
100.123.237.50  orbit.home.arpa
100.123.237.50  test.home.arpa
```

dev-platformin Tailscale-IP on `100.123.237.50`; Caddy kuuntelee 0.0.0.0:443, joten myös Tailscale-liitäntä toimii.

## TLS-sertti

Caddy käyttää local CA:ta (`local_certs`), jota asiakaskone ei oletuksena luota → selaimen varoitus. Korjaus jommalla kummalla:

- Selaimessa "Advanced → Proceed", tai
- Asenna Caddyn root CA asiakaskoneelle:

```bash
ssh xhawk@192.168.50.28 'docker exec caddy cat /data/caddy/pki/authorities/local/root.crt' > caddy-root.crt
# Linux: sudo cp caddy-root.crt /usr/local/share/ca-certificates/ && sudo update-ca-certificates
# macOS: Keychain Access → lisää → "Always Trust"
```
