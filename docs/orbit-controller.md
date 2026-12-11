# Orbit Controller

Orbit Controller on dev-platformin (VM 120) uusi komponentti, joka vastaa
GHCR-julkaisujen aiheuttamista automaattisista deploymenteista. Se korvaa
vähitellen GitHub Actionsin SSH-deployvaiheen: Actions buildaa ja pushaa
imagen GHCR:ään, Orbit huolehtii käyttöönotosta webhookin laukaisemana.

```
git push → GitHub Actions (test, build, push GHCR)
        → GitHub webhook (package event)
        → Orbit Controller (identify app, resolve digest, pull, deploy, health check, rollback)
```

## Rakenne

```
orbit/
├── cmd/orbit-server/        pääohjelma
├── internal/
│   ├── applications/        sovellusrekisterin lataus ja haku (name / GHCR-paketti)
│   ├── store/               SQLite: applications, deployments, webhook_deliveries
│   ├── api/                 HTTP-rajapinta
│   ├── webhook/             (vaihe 2) GitHub-eventtien vastaanotto + HMAC
│   ├── registry/            (vaihe 3) GHCR-auth, tagin/digestin ratkaisu, pull
│   ├── deployment/          (vaihe 4) Docker Compose -deploy, rollback
│   └── health/              (vaihe 4) health check
└── config/applications.yaml sovellusrekisteri
```

## Vaihe 1 (toteutettu): runko

- HTTP API + SQLite + sovellusrekisteri + deployment-tietomalli.
- Orbit tuntee sovellukset `orbit-frontend` ja `test-service`.

## Vaihe 2 (toteutettu): GitHub-webhook

- `POST /webhooks/github` vastaanottaa GitHubin `package`-eventit (GHCR-julkaisut).
- HMAC-SHA256 -allekirjoitus (`X-Hub-Signature-256`) tarkistetaan salaisuudella
  `ORBIT_WEBHOOK_SECRET` (pakollinen; ilman sitä endpoint ei ole käytössä).
- Vain `action == "published"` ja `package_type == "container"` hyväksytään;
  muut palautetaan `200 {"status":"ignored"}`.
- Paketti yhdistetään sovellukseen muodostamalla image-viite
  `ghcr.io/<owner>/<package.name>[:tag]` ja hakemalla rekisteristä.
- `X-GitHub-Delivery` -tunnukset tallennetaan `webhook_deliveries`-tauluun,
  uudelleenlähetetyt duplikaatit palautetaan `200 {"status":"duplicate"}`.
- Hyväksytty tapahtuma lisätään deployment-jonoon (`internal/deployment.Queue`);
  työntekijä kirjaa sen tietokantaan tilaan `queued` (varsinainen deploy vaiheessa 4).
- Tapahtumat näkyvät: `GET /api/webhooks/deliveries`.

### Käynnistys

```sh
cd orbit
go build -o orbit-server ./cmd/orbit-server
ORBIT_CONFIG=./config/applications.yaml \
ORBIT_DB=/var/lib/orbit/orbit.db \
ORBIT_ADDR=:8090 \
ORBIT_WEBHOOK_SECRET=<github-webhook-secret> \
GHCR_USER=<ghcr-user> GHCR_READ_TOKEN=<ghcr-read-token> \
./orbit-server
# admin API: :8090 (vain sisäverkko/Tailscale), julkinen webhook: 127.0.0.1:8081 (Funnel → 8081)
```

Flagit `-config`, `-db`, `-addr` toimivat myös suoraan.

### HTTP-rajapinta

| Endpoint | Kuvaus |
|---|---|
| `GET /healthz` | elossaolon tarkistus |
| `GET /api/applications` | kaikki rekisteröidyt sovellukset (digest, status) |
| `GET /api/applications/{name}` | yksittäisen sovelluksen tiedot |
| `GET /api/applications/{name}/deployments` | sovelluksen deployment-historia |
| `GET /api/deployments` | kaikkien sovellusten deployment-historia (100 viimeisintä) |
| `GET /api/webhooks/deliveries` | vastaanotetut GitHub-webhook-deliveryt |
| `POST /webhooks/github` | GitHubin package-eventit (HMAC-validoitu) |

### Tietokanta (SQLite)

- `applications` — name, image, compose_path, compose_service, domain, internal, current_digest, previous_digest, status
- `deployments` — application, image_digest, status (running/succeeded/failed/rolled_back), started_at, finished_at, error
- `webhook_deliveries` — GitHub delivery ID:t duplikaattien estoa varten (vaihe 2)

Käynnistyksessä rekisterin sovellukset synkronoidaan tietokantaan
(`UpsertApplication` säilyttää digestit ja statuksen).

### Sovellusrekisteri

`orbit/config/applications.yaml` yhdistää GHCR-paketin Orbit-sovellukseen.
Orbit hallitsee vain deployattavaa image-versiota (digest), ei koko
Compose-konfiguraatiota — `/opt/apps/<sovellus>/compose.yaml` ja Caddy
pysyvät ennallaan.

Kenttä `internal: true` merkitsee alustan oman sovelluksen (esim.
`orbit-frontend`): se ei näy `GET /api/applications` -vastauksessa
(orbitin käyttäjän näkymä), mutta näkyy admin-käytössä parametrilla
`GET /api/applications?all=true` ja yksittäishaussa.

### Testit

```sh
cd orbit && go test ./...
```

## Vaihe 3 (toteutettu): GHCR-integraatio

`internal/registry` hakee imagen lopullisen digestin GHCR:n API:sta ja vetää
imagen paikalliseen Dockeriin — ei SSH:ta, ei Actions-deployta.

- Autentikointi: `GHCR_USER` / `GHCR_READ_TOKEN` (read-only token, ei repoon).
- `ResolveDigest(imageRef)` hakee pull-tokenin (`/token?scope=repository:<repo>:pull`)
  ja lukee `Docker-Content-Digest` -headerin manifest-kutsusta (OCI + Docker
  manifest/manifest-list -Accept-headerit, toimii myös multi-arch-imageilla).
- `Pull(imageRef)`: `docker login <host> --password-stdin` + `docker pull <repo>@<digest>`
  (aina digestillä, ei muuttuvalla tagilla).
- Työntekijä ketjuttaa: webhook → resolve digest → pull → deployment-rivi
  digestillä (tila `queued`, vaihe 4 ajaa Compose-deployn). Virhe → tila `failed` + error.

## Vaihe 4 (toteutettu): deployment engine

`internal/deployment.Engine` ajaa koko deployn:

1. Tallennetaan edellinen `current_digest`.
2. Uusi image tagataan paikallisesti digestistä: `docker tag <repo>@sha256:... <repo>:orbit-<12 merkkiä>`.
3. `IMAGE_TAG=orbit-<...>` päivitetään sovelluksen `/opt/apps/<app>/.env`-tiedostoon
   (`UpsertEnv` säilyttää muut rivit, esim. GHCR-tokenin; oikeudet 0600).
4. `docker compose -f <composePath>/compose.yaml up -d <service>`.
5. Health check: `docker inspect` -pollaus (kelpaa `healthy` tai `running`), timeout 90 s.

- Onnistui → `current_digest`/`previous_digest` ja status `running` kantaan, deployment `succeeded`.
- Health check kaatui → rollback: `IMAGE_TAG` takaisin vanhaan, `compose up -d` uudelleen,
  deployment `rolled_back` virheellä. Vanhaa imagea ei poisteta.
- Compose up kaatui ennen health checkiä → deployment `failed`, sovellus `failed`.

Komentojen ajo kulkee jaetun `internal/shell.Runner`-rajapinnan kautta
(tuotannossa `shell.ExecRunner`, testeissä fake) — webhook ei pääse suorittamaan
mielivaltaisia komentoja.

## Vaihe 5 (toteutettu): Tailscale Funnel + eristetty webhook-listener

Orbit-server kuuntelee kahta osoitetta:

```
Internet → Tailscale Funnel :443 → 127.0.0.1:8081 (vain POST /webhooks/github)
                                            → :8090 (admin API, vain sisäverkko/Tailscale; Docker-kontit esim. orbit-frontend käyttävät 100.123.237.50:8090)
```

- `-webhook-addr` / `ORBIT_WEBHOOK_ADDR` (oletus `127.0.0.1:8081`): `webhook.PublicMux`
  palvelee VAIN `POST /webhooks/github` -reitityksen — `/api/*` ei ole julkisessa listenerissä.
- `-addr` / `ORBIT_ADDR` (oletus `127.0.0.1:8090`, tuotannossa `:8090`): täysi admin-rajapinta, vain sisäverkko/Tailscale — ei julkisen Funnelin takana.
- Funnel-asetus VM 120:lla: `sudo sh orbit/deploy/setup-funnel.sh`
  (`tailscale funnel --bg 8081` → `https://dev-platform.tailcfd11e.ts.net` → localhost:8081).

Asennus VM:lle: `orbit/deploy/orbit-server.service` (systemd, EnvironmentFile `/etc/orbit/orbit.env`)
ja `orbit/deploy/orbit.env.example` (salaisuudet: `ORBIT_WEBHOOK_SECRET`, `GHCR_USER`, `GHCR_READ_TOKEN` — ei repoon).

GitHub-repossa webhook: Payload URL `https://dev-platform.tailcfd11e.ts.net/webhooks/github`,
Content type `application/json`, Secret = `ORBIT_WEBHOOK_SECRET`, eventiksi vain **Package**.

## Vaihe 6 (toteutettu): dashboard-käyttöliittymä

Orbit-server palvelee admin-rajapinnan juurella (`GET /`) sisäänrakennetun
dashboardin (`internal/api/dashboard.go`), joka pollaa 5 s välein:

- `GET /api/applications` — sovellukset: status, domain, nykyinen/edellinen digest
- `GET /api/deployments` — deployment-historia: status-badge (queued/running/succeeded/failed/rolled_back), image-digest, aikaleimat, virhe
- `GET /api/webhooks/deliveries` — vastaanotetut GitHub-tapahtumat

Dashboard on staattinen HTML/JS, ei erillistä frontend-buildia. Näkyvissä vain
admin-rajapinnasta (:8090); julkinen Funnel -listener ei palvele sitä.
Caddyn kautta näkyviin esim. `caddy/conf.d/orbit-dashboard.caddy.example`.

## Koko ketju valmis (vaiheet 1–6)

## Täysi ketju

```
GitHub package event → POST /webhooks/github (HMAC, dedup)
  → jono → resolve digest (GHCR API) → docker pull @sha256:...
  → docker tag orbit-<digest12> → IMAGE_TAG .env → compose up -d
  → health check → succeeded / rollback
```

Ks. myös `docs/deployment.md` (nykyinen malli).
