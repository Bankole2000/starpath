#!/usr/bin/env node
// The doc reviewer as a local app: one command, live documents, and saving straight into
// docs/reviews/ in any browser (no folder picker, no rebuild).
//
//   node tools/review.mjs                 start it and open the browser
//   node tools/review.mjs --port 4875     another port (default DEFAULT_PORT below, or DOC_REVIEW_PORT)
//   node tools/review.mjs --no-open       don't open the browser
//
// It listens on 127.0.0.1 only. It serves the reviewer, a fresh document bundle on every page
// load, and the project's documents (read-only: .git, .env files and worktrees are never
// served). The only thing it writes is new or updated review files in docs/reviews/, and only
// for requests from its own page.
import { createServer } from 'node:http';
import { readFileSync, writeFileSync, readdirSync, existsSync, mkdirSync, statSync } from 'node:fs';
import { join, resolve, extname, sep } from 'node:path';
import { spawn } from 'node:child_process';
import { pathToFileURL } from 'node:url';
import { root, bundleScript } from './build-bundle.mjs';

const REVIEWS = join(root, 'docs', 'reviews');
const TYPES = {
  '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8', '.md': 'text/markdown; charset=utf-8', '.txt': 'text/plain; charset=utf-8',
  '.json': 'application/json', '.geojson': 'application/geo+json', '.svg': 'image/svg+xml', '.png': 'image/png',
  '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.gif': 'image/gif', '.webp': 'image/webp', '.ico': 'image/x-icon',
};
const REVIEW_NAME = /^\d{4}-\d{2}-\d{2}-[A-Za-z0-9._-]+\.md$/;
const MAX_BODY = 2 << 20;
// This project's own port, so several projects' reviewers run side by side (each also keeps its own
// progress in the browser, which is stored per address). Pick a different one in each project.
const DEFAULT_PORT = 4875;

/** Whether a project path may be served: known file types, never secrets, git data or worktrees. */
export function servable(rel) {
  const parts = rel.split('/').filter(Boolean);
  if (!parts.length || parts.some((p) => p === '..' || p === '.git' || p === '.worktrees' || p === 'node_modules')) return false;
  const base = parts.at(-1);
  if (/^\.env(\..+)?$/.test(base) && base !== '.env.example') return false;
  return Object.hasOwn(TYPES, extname(base).toLowerCase());
}

/** Whether a request comes to this server by its own name (guards against DNS rebinding). */
export function hostAllowed(host, port) {
  return host === `127.0.0.1:${port}` || host === `localhost:${port}`;
}

export function reviewNameAllowed(name) { return REVIEW_NAME.test(name); }

function send(res, status, body = '', type = 'text/plain; charset=utf-8') {
  res.writeHead(status, { 'Content-Type': type, 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff' });
  res.end(body);
}

/** The reviewer server (not listening yet). reviewsDir: where review files are saved. */
export function createReviewServer({ reviewsDir = REVIEWS } = {}) {
  return createServer((req, res) => {
    if (!hostAllowed(req.headers.host, req.socket.localPort)) return send(res, 403, 'Forbidden');
    const url = new URL(req.url, `http://${req.headers.host}`);
    const path = decodeURIComponent(url.pathname);

    if (path === '/') { res.writeHead(302, { Location: '/tools/doc-reviewer.html' }); return res.end(); }
    if (path === '/tools/docs-bundle.js' && req.method === 'GET') return send(res, 200, bundleScript({ server: true }).js, TYPES['.js']);

    if (path === '/api/reviews' && req.method === 'GET') {
      const names = existsSync(reviewsDir) ? readdirSync(reviewsDir).filter(reviewNameAllowed) : [];
      return send(res, 200, JSON.stringify(names), 'application/json');
    }
    const m = path.match(/^\/api\/reviews\/([^/]+)$/);
    if (m) {
      const name = m[1];
      if (!reviewNameAllowed(name)) return send(res, 400, 'Not a review file name (YYYY-MM-DD-<name>.md)');
      const file = join(reviewsDir, name);
      if (req.method === 'GET') return existsSync(file) ? send(res, 200, readFileSync(file, 'utf8'), TYPES['.md']) : send(res, 404, 'Not found');
      if (req.method !== 'PUT') return send(res, 405, 'Method not allowed');
      // Only the reviewer page may write: a browser always sends Origin with a PUT.
      if (req.headers.origin !== `http://${req.headers.host}`) return send(res, 403, 'Forbidden');
      let size = 0; const chunks = [];
      req.on('data', (c) => { size += c.length; if (size > MAX_BODY) { req.destroy(); return; } chunks.push(c); });
      req.on('end', () => {
        if (size > MAX_BODY) return;
        mkdirSync(reviewsDir, { recursive: true });
        writeFileSync(file, Buffer.concat(chunks).toString('utf8'));
        console.log(`saved docs/reviews/${name}`);
        send(res, 204);
      });
      return;
    }

    if (req.method !== 'GET' && req.method !== 'HEAD') return send(res, 405, 'Method not allowed');
    const rel = path.replace(/^\/+/, '');
    if (!servable(rel)) return send(res, 404, 'Not found');
    const file = resolve(root, rel);
    if (!file.startsWith(root + sep) || !existsSync(file) || !statSync(file).isFile()) return send(res, 404, 'Not found');
    send(res, 200, req.method === 'HEAD' ? '' : readFileSync(file), TYPES[extname(file).toLowerCase()]);
  });
}

function openBrowser(url) {
  const [cmd, args] = process.platform === 'win32' ? ['cmd', ['/c', 'start', '', url]]
    : process.platform === 'darwin' ? ['open', [url]] : ['xdg-open', [url]];
  try { spawn(cmd, args, { stdio: 'ignore', detached: true }).unref(); } catch { /* print the URL instead */ }
}

function start(port, tries = 10) {
  const server = createReviewServer();
  server.on('error', (e) => {
    if (e.code === 'EADDRINUSE' && tries > 0) return start(port + 1, tries - 1);
    console.error(`Could not start the reviewer: ${e.message}`);
    process.exit(1);
  });
  server.listen(port, '127.0.0.1', () => {
    const url = `http://127.0.0.1:${port}/tools/doc-reviewer.html`;
    console.log(`Doc reviewer: ${url}\nDocuments are read live; reviews save into docs/reviews/. Ctrl+C stops it.`);
    if (!process.argv.includes('--no-open')) openBrowser(url);
  });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const i = process.argv.indexOf('--port');
  const port = Number(i > 0 ? process.argv[i + 1] : process.env.DOC_REVIEW_PORT) || DEFAULT_PORT;
  start(port);
}
