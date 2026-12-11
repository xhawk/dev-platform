package api

import "net/http"

// Dashboard palvelee sisäänrakennetun käyttöliittymän (indexHTML alla).
// Se pollaa samoja /api-endpointteja kuin mikä tahansa muu asiakas.
func Dashboard() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(indexHTML))
	})
}

const indexHTML = `<!doctype html>
<html lang="fi">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Orbit Dashboard</title>
<style>
  :root { color-scheme: dark; }
  body { font-family: system-ui, sans-serif; background: #0f1115; color: #e6e6e6; margin: 2rem; }
  h1 { font-size: 1.4rem; } h2 { font-size: 1.1rem; margin-top: 2rem; color: #9ecbff; }
  table { border-collapse: collapse; width: 100%; font-size: 0.85rem; }
  th, td { text-align: left; padding: 0.4rem 0.6rem; border-bottom: 1px solid #262b36; }
  th { color: #8a93a6; font-weight: 600; }
  code { font-size: 0.78rem; color: #c8e6c9; }
  .badge { padding: 0.1rem 0.5rem; border-radius: 0.6rem; font-size: 0.75rem; font-weight: 600; }
  .running, .succeeded, .healthy { background: #14532d; color: #86efac; }
  .queued { background: #1e3a5f; color: #93c5fd; }
  .failed { background: #5f1d1d; color: #fca5a5; }
  .rolled_back { background: #5f4a1d; color: #fcd34d; }
  .unknown { background: #374151; color: #d1d5db; }
  #err { color: #fca5a5; font-size: 0.85rem; }
  .muted { color: #8a93a6; font-size: 0.8rem; }
</style>
</head>
<body>
<h1>Orbit Dashboard</h1>
<div id="err"></div>
<div class="muted">Päivittyy 5 s välein · <span id="ts"></span></div>

<h2>Sovellukset</h2>
<table id="apps"><thead><tr>
  <th>Nimi</th><th>Domain</th><th>Status</th><th>Nykyinen versio</th><th>Edellinen</th>
</tr></thead><tbody></tbody></table>

<h2>Deployment-historia</h2>
<table id="deps"><thead><tr>
  <th>Aika</th><th>Sovellus</th><th>Status</th><th>Image</th><th>Virhe</th>
</tr></thead><tbody></tbody></table>

<h2>Webhook-tapahtumat</h2>
<table id="dels"><thead><tr>
  <th>Vastaanotettu</th><th>Delivery ID</th><th>Sovellus</th><th>Käsitelty</th>
</tr></thead><tbody></tbody></table>

<script>
const short = d => d ? (d.startsWith('sha256:') ? d.slice(7, 19) : d) : '—';
const esc = s => String(s ?? '').replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));
async function get(url) {
  const r = await fetch(url);
  if (!r.ok) throw new Error(url + ' → HTTP ' + r.status);
  return r.json();
}
async function refresh() {
  const errEl = document.getElementById('err');
  try {
    const [apps, deps, dels] = await Promise.all([
      get('/api/applications?all=true'), get('/api/deployments'), get('/api/webhooks/deliveries')
    ]);
    errEl.textContent = '';
    document.getElementById('ts').textContent = new Date().toLocaleTimeString('fi-FI');

    document.querySelector('#apps tbody').innerHTML = apps.applications.map(a => '<tr><td>' + esc(a.name) + (a.internal ? ' <span class="muted">(alusta)</span>' : '') +
      '</td><td>' + esc(a.domain) + '</td><td><span class="badge ' + esc(a.status) + '">' + esc(a.status) +
      '</span></td><td><code>' + short(a.current_digest) + '</code></td><td><code>' + short(a.previous_digest) +
      '</code></td></tr>').join('');

    document.querySelector('#deps tbody').innerHTML = deps.deployments.map(d => '<tr><td>' +
      esc(new Date(d.started_at).toLocaleString('fi-FI')) + '</td><td>' + esc(d.application) +
      '</td><td><span class="badge ' + esc(d.status) + '">' + esc(d.status) + '</span></td><td><code>' +
      short(d.image_digest) + '</code></td><td>' + esc(d.error) + '</td></tr>').join('');

    document.querySelector('#dels tbody').innerHTML = dels.deliveries.map(x => '<tr><td>' +
      esc(new Date(x.received_at).toLocaleString('fi-FI')) + '</td><td><code>' + esc(x.delivery_id.slice(0, 8)) +
      '…</code></td><td>' + esc(x.application) + '</td><td>' + (x.processed ? 'kyllä' : 'ei') +
      '</td></tr>').join('');
  } catch (e) {
    errEl.textContent = 'Virhe: ' + e.message;
  }
}
refresh();
setInterval(refresh, 5000);
</script>
</body>
</html>
`
