// Local development for the web app, without Caddy or TLS: serves deploy/pwa
// at /app/ the way the Caddyfile does and proxies everything else to hilpd.
// WebAuthn and service workers work on http://localhost. /app/client.json
// comes from hilpd, as in production.
//
//   HILP_DEV=1 HILP_PUBLIC_URL=http://localhost:8443 HILP_DB=/tmp/hilp.db HILP_LISTEN=:8080 hilpd serve
//   node tools/pwa-dev.mjs            # http://localhost:8443/app/
import http from 'node:http';
import { readFile } from 'node:fs/promises';
import { extname, join, normalize } from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = fileURLToPath(new URL('../deploy/pwa/', import.meta.url));
const PORT = Number(process.env.PORT || 8443);
const UPSTREAM = process.env.HILPD || 'http://127.0.0.1:8080';
const TYPES = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8', '.json': 'application/json', '.webmanifest': 'application/manifest+json', '.png': 'image/png', '.svg': 'image/svg+xml' };

http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://x');
  if (url.pathname === '/app') { res.writeHead(308, { Location: '/app/' }); return res.end(); }
  if (url.pathname.startsWith('/app/') && url.pathname !== '/app/client.json') {
    let rel = normalize(decodeURIComponent(url.pathname.slice(5))).replace(/^(\.\.[/\\])+/, '');
    if (rel === '' || rel === '.' || rel === 'callback') rel = 'index.html';
    try {
      let body = await readFile(join(ROOT, rel));
      res.writeHead(200, { 'Content-Type': TYPES[extname(rel)] || 'application/octet-stream', 'Cache-Control': rel === 'sw.js' || rel === 'index.html' ? 'no-cache' : 'max-age=60' });
      return res.end(body);
    } catch {
      res.writeHead(404); return res.end('not found');
    }
  }
  const up = new URL(req.url, UPSTREAM);
  const p = http.request(up, { method: req.method, headers: { ...req.headers, host: req.headers.host, 'x-forwarded-proto': 'http' } }, (r) => {
    res.writeHead(r.statusCode, r.headers);
    r.pipe(res);
  });
  p.on('error', (e) => { res.writeHead(502); res.end(String(e)); });
  req.pipe(p);
}).listen(PORT, () => console.log(`HILP web app on http://localhost:${PORT}/app/ (hilpd at ${UPSTREAM})`));
