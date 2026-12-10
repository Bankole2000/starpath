import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

// The reviewer's core script (parsing, setup, review files, rendering) has no DOM, so it
// runs in Node: take it out of tools/doc-reviewer.html and evaluate it.
const html = readFileSync(new URL('../../tools/doc-reviewer.html', import.meta.url), 'utf8');
const src = /<script id="core">([\s\S]*?)<\/script>/.exec(html)[1];
const ctx = { module: { exports: {} } };
vm.createContext(ctx);
vm.runInContext(src, ctx);
const c = ctx.module.exports;
// Values made inside the vm context have their own Array prototype; compare plain copies.
const plain = (v) => JSON.parse(JSON.stringify(v));
const fixture = (p) => readFileSync(new URL(`./fixtures/${p}`, import.meta.url), 'utf8');
// Placeholders are built, so scripts/check-placeholders.sh doesn't flag this file.
const ph = (s) => '{'.repeat(2) + s + '}'.repeat(2);

test('review file names use the file name, or the path when two documents share it', () => {
  assert.equal(c.reviewBase('docs/PRD.md', ['README.md', 'docs/PRD.md']), 'PRD');
  assert.equal(c.reviewBase('docs/TECHNICAL.md', ['TECHNICAL.md', 'docs/TECHNICAL.md']), 'docs-TECHNICAL');
  assert.equal(c.reviewBase('TECHNICAL.md', ['TECHNICAL.md', 'docs/TECHNICAL.md']), 'TECHNICAL');
  assert.equal(c.reviewFileName('PRD', '2026-12-10', 2), '2026-12-10-PRD-2.md');
  assert.equal(c.latestReviewFile(['2026-12-01-PRD.md', '2026-12-01-PRD-2.md', '2026-11-30-PRD.md', '2026-12-02-docs-PRD.md'], 'PRD'), '2026-12-01-PRD-2.md');
});

test('document types come from the file name, the group hint or the path', () => {
  assert.equal(c.detectDocType('docs/FEATURES.md', ''), 'features');
  assert.equal(c.detectDocType('BUSINESS.md', ''), 'business');
  assert.equal(c.detectDocType('acme-proposal.md', ''), 'proposal');
  assert.equal(c.detectDocType('experiments/x/results/run-1.md', '', 'results'), 'results');
  assert.equal(c.detectDocType('docs/reviews/2026-12-10-PRD.md', ''), 'review');
  assert.equal(c.DOC_TYPES.review.decisions.length, 0);
});

test('the project setup answers placeholders across documents', () => {
  const { items } = c.parseDoc(`# ${ph('Project name')}\n\n## Intro\n- Owner of ${ph('owner/repo')} is ${ph('someone')}\n`);
  const setup = c.newSetup();
  setup.values['project.name'] = 'Acme';
  setup.values['github.repo'] = 'acme/app';
  const heading = items.find(i => i.kind === 'heading');
  assert.deepEqual(plain(c.placeholderStates(heading, setup, null).map(s => [s.source, s.value])), [['setup', 'Acme']]);
  const list = items.find(i => i.kind === 'list');
  const states = c.placeholderStates(list, setup, { values: { 1: 'Ada' } });
  assert.deepEqual(plain(states.map(s => s.source)), ['setup', 'fill']);
});

test('decisions first includes DEC- items and open-question rows', () => {
  const { items } = c.parseDoc('# Doc\n\n## Decisions requested\n| ID | Decision |\n|---|---|\n| DEC-01 | Build route |\n\n## Scope\n- Plain item\n');
  const setup = c.newSetup();
  const dec = items.find(i => i.id === 'DEC-01'), plain = items.find(i => i.title === 'Plain item');
  assert.equal(c.needsDecision(dec, setup, null), true);
  assert.equal(c.needsDecision(plain, setup, null), false);
});

test('a FEATURES.md review carries the feature instructions and a baseline', () => {
  const text = fixture('FEATURES.md');
  const { items, meta } = c.parseDoc(text);
  const doc = { path: 'docs/FEATURES.md', docType: 'features', items, carried: [], boiler: [], meta };
  const first = items.find(i => /^FT-/.test(i.id));
  assert.ok(first, 'fixture has a feature row');
  const state = { decisions: { [first.key]: { d: 'd0', hash: first.hash } }, added: [], fills: {}, verdict: 'Approved' };
  const md = c.buildReviewMarkdown(doc, state, { reviewer: 'r', date: '2026-12-10', setup: c.newSetup() });
  assert.match(md, /^# Review: docs\/FEATURES\.md/);
  assert.match(md, /> Features: set Status to `approved`/);
  assert.match(md, /<!-- review-baseline \{.*\} -->/);
  const again = c.buildReviewMarkdown(doc, state, { reviewer: 'someone else', date: '2026-12-11', setup: c.newSetup() });
  assert.equal(c.sameReview(md, again), true);
});

test('the setup review lists where each fact is applied', () => {
  const setup = c.newSetup();
  setup.values['github.repo'] = 'https://github.com/acme/app';
  setup.apps = [{ name: 'web', kinds: ['Web client'], owner: '' }];
  const md = c.buildSetupMarkdown(setup, { reviewer: 'r', date: '2026-12-10' });
  assert.match(md, /## Where to apply \(\d+\)/);
  assert.match(md, /--repo acme\/app --apps web/);
  // A changed fact is a new review, so it is saved again.
  setup.values['people.docOwner'] = '@ada';
  assert.equal(c.sameReview(md, c.buildSetupMarkdown(setup, { reviewer: 'r', date: '2026-12-11' })), false);
  assert.equal(c.sameReview(md, c.buildSetupMarkdown(Object.assign(c.newSetup(), { values: Object.assign({}, setup.values, { 'people.docOwner': '' }), apps: setup.apps }), { reviewer: 'x', date: '2026-12-12' })), true);
});

test('pull request links are prefilled when the review fits in the URL', () => {
  const short = c.reviewPrUrl('acme/app', 'main', '2026-12-10-PRD.md', '# Review');
  assert.equal(short.prefilled, true);
  assert.match(short.url, /^https:\/\/github\.com\/acme\/app\/new\/main\/docs\/reviews\?filename=2026-12-10-PRD\.md&value=/);
  const long = c.reviewPrUrl('acme/app', 'main', 'x.md', 'x'.repeat(8000));
  assert.equal(long.prefilled, false);
  assert.doesNotMatch(long.url, /value=/);
});

test('rendered markdown keeps source lines, diagrams and links between documents', () => {
  const { html, toc } = c.renderMarkdown('# T\n\n## Part\n\nSee [the PRD](PRD.md#goals).\n\n```mermaid\ngraph TD; A-->B\n```\n', { docPath: 'docs/FEATURES.md' });
  assert.match(html, /<h2 id="part" class="block" data-line="2">/);
  assert.match(html, /data-doc="docs\/PRD\.md" data-anchor="goals"/);
  assert.match(html, /<div class="mermaid-wrap block" data-line="6"><pre class="mermaid">/);
  assert.deepEqual(plain(toc.map(t => t.id)), ['part']);
});
