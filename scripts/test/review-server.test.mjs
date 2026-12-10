// tools/review.mjs: what it serves, and that only its own page can save review files.
// Runs the server on a free local port with a temporary reviews folder.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, readFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createReviewServer, servable, hostAllowed, reviewNameAllowed } from '../../tools/review.mjs';

test('only documents and the reviewer are served, never secrets or git data', () => {
  for (const ok of ['tools/doc-reviewer.html', 'README.md', 'docs/PRD.md', 'docs/img/flow.svg']) assert.equal(servable(ok), true, ok);
  for (const no of ['.env', 'apps/api/.env.local', '.git/config', '.worktrees/12-x/README.md', '../secret.md', 'scripts/agent', 'node_modules/x/index.md']) assert.equal(servable(no), false, no);
  assert.equal(hostAllowed('127.0.0.1:4870', 4870), true);
  assert.equal(hostAllowed('evil.example:4870', 4870), false);
  assert.equal(reviewNameAllowed('2026-12-10-PRD.md'), true);
  assert.equal(reviewNameAllowed('../../AGENTS.md'), false);
  assert.equal(reviewNameAllowed('2026-12-10-PRD.md.exe'), false);
});

test('the server serves a live bundle and saves reviews only from its own page', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'review-server-'));
  const server = createReviewServer({ reviewsDir: join(dir, 'reviews') });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  t.after(() => { server.close(); rmSync(dir, { recursive: true, force: true }); });
  const base = `http://127.0.0.1:${server.address().port}`;

  const bundle = await (await fetch(`${base}/tools/docs-bundle.js`)).text();
  assert.match(bundle, /window\.DOC_BUNDLE = \{.*"server":true/s);
  assert.equal((await fetch(`${base}/README.md`)).status, 200);
  assert.equal((await fetch(`${base}/.git/config`)).status, 404);

  const put = (headers) => fetch(`${base}/api/reviews/2026-12-10-PRD.md`, { method: 'PUT', body: '# Review: docs/PRD.md\n', headers });
  assert.equal((await put({})).status, 403, 'no Origin: not from the page');
  assert.equal((await put({ Origin: 'https://evil.example' })).status, 403);
  assert.equal((await put({ Origin: base })).status, 204);
  assert.equal(readFileSync(join(dir, 'reviews', '2026-12-10-PRD.md'), 'utf8'), '# Review: docs/PRD.md\n');
  assert.deepEqual(await (await fetch(`${base}/api/reviews`)).json(), ['2026-12-10-PRD.md']);
  // An encoded ../ never reaches the save handler: refused, and nothing is written.
  assert.notEqual((await fetch(`${base}/api/reviews/..%2F..%2FAGENTS.md`, { method: 'PUT', body: 'x', headers: { Origin: base } })).status, 204);
  assert.equal((await fetch(`${base}/api/reviews/notes.md`, { method: 'PUT', body: 'x', headers: { Origin: base } })).status, 400);
  assert.equal(existsSync(join(dir, 'AGENTS.md')), false);
});
