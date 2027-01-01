// Generic zero-dependency HTTP server for the static-web runtime profile.
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';

const host = process.env.HOST || '127.0.0.1';
const port = Number.parseInt(process.env.PORT || process.env.FUSION_INGRESS_PORT || '8080', 10);
const staticRoot = path.resolve(process.env.STATIC_ROOT || process.cwd());

const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.svg': 'image/svg+xml',
};

function safeResolve(urlPath) {
  const decoded = decodeURIComponent(urlPath.split('?')[0] || '/');
  const rel = decoded === '/' ? 'index.html' : decoded.replace(/^\/+/, '');
  const full = path.resolve(staticRoot, rel);
  if (full !== staticRoot && !full.startsWith(staticRoot + path.sep)) {
    return null;
  }
  return full;
}

const server = http.createServer((req, res) => {
  const url = new URL(req.url || '/', `http://${host}:${port}`);

  if (url.pathname === '/healthz') {
    res.writeHead(200, { 'content-type': 'application/json; charset=utf-8' });
    res.end(JSON.stringify({
      status: 'ok',
      profile: process.env.FUSION_PROFILE || 'static-web',
      slot: process.env.FUSION_SLOT || '0',
    }));
    return;
  }

  if (req.method !== 'GET' && req.method !== 'HEAD') {
    res.writeHead(405, { 'content-type': 'application/json; charset=utf-8' });
    res.end(JSON.stringify({ error: 'method not allowed' }));
    return;
  }

  const target = safeResolve(url.pathname);
  if (!target) {
    res.writeHead(403, { 'content-type': 'application/json; charset=utf-8' });
    res.end(JSON.stringify({ error: 'forbidden' }));
    return;
  }

  if (fs.existsSync(target) && fs.statSync(target).isFile()) {
    const ext = path.extname(target).toLowerCase();
    res.writeHead(200, { 'content-type': MIME_TYPES[ext] || 'application/octet-stream' });
    if (req.method === 'HEAD') {
      res.end();
      return;
    }
    fs.createReadStream(target).pipe(res);
    return;
  }

  if (url.pathname === '/') {
    let entries = [];
    try {
      entries = fs.readdirSync(staticRoot).sort();
    } catch {
      entries = [];
    }
    res.writeHead(200, { 'content-type': 'application/json; charset=utf-8' });
    res.end(JSON.stringify({
      ok: true,
      profile: process.env.FUSION_PROFILE || 'static-web',
      slot: process.env.FUSION_SLOT || '0',
      root: staticRoot,
      files: entries,
    }));
    return;
  }

  res.writeHead(404, { 'content-type': 'application/json; charset=utf-8' });
  res.end(JSON.stringify({ error: 'not found' }));
});

const shutdown = () => {
  server.close(() => process.exit(0));
  setTimeout(() => process.exit(0), 500).unref();
};

process.on('SIGTERM', shutdown);
process.on('SIGINT', shutdown);

server.listen(port, host, () => {
  process.stdout.write(`static-web listening on http://${host}:${port} (root=${staticRoot})\n`);
});
