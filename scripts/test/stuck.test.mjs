// Stuck pull requests (scripts/agent fix-next), agent loop settings, and lock branches.
// The git tests use local repositories only (a bare "remote" and a clone), nothing on GitHub.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { stuckReason, failedChecks, headVerdict, fixRounds, agentSettings, AGENT_DEFAULTS } from '../lib/stuck.mjs';
import { git, takeLock, remoteBranchAges, branchAgeHours } from '../lib/claim.mjs';

const HEAD = 'abc1234def';
const pr = (over = {}) => ({ isDraft: false, mergeable: 'MERGEABLE', labels: [], headRefOid: HEAD, statusCheckRollup: [], reviews: [], ...over });
const run = (name, conclusion) => ({ __typename: 'CheckRun', name, status: 'COMPLETED', conclusion });
const review = (verdict, sha = HEAD) => ({ body: `Verdict: ${verdict}\n\nFindings\n- [blocking] a.js:1 — x`, commit: { oid: sha } });

test('a PR is stuck on a conflict first, then failed CI, then requested changes', () => {
  assert.equal(stuckReason(pr()), null);
  assert.equal(stuckReason(pr({ mergeable: 'CONFLICTING', statusCheckRollup: [run('web', 'FAILURE')] })).reason, 'conflict');
  const ci = stuckReason(pr({ statusCheckRollup: [run('web', 'FAILURE')], reviews: [review('Request changes')] }));
  assert.equal(ci.reason, 'ci');
  assert.deepEqual(ci.checks.map((c) => c.name), ['web']);
  const changes = stuckReason(pr({ reviews: [review('Request changes')] }));
  assert.equal(changes.reason, 'changes');
  assert.match(changes.review, /\[blocking\]/);
});

test('drafts, PRs handed to the owner and pending checks are not stuck', () => {
  assert.equal(stuckReason(pr({ isDraft: true, mergeable: 'CONFLICTING' })), null);
  assert.equal(stuckReason(pr({ labels: [{ name: 'needs:human-input' }], mergeable: 'CONFLICTING' })), null);
  assert.equal(stuckReason(pr({ mergeable: 'UNKNOWN', statusCheckRollup: [{ __typename: 'CheckRun', name: 'web', status: 'IN_PROGRESS', conclusion: null }] })), null);
});

test('the risk gate is not CI, and ci-ok is named only when nothing else failed', () => {
  const gate = { __typename: 'StatusContext', context: 'risk-gate', state: 'FAILURE' };
  assert.equal(stuckReason(pr({ statusCheckRollup: [gate, run('risk gate (evaluate)', 'FAILURE')] })), null);
  assert.deepEqual(failedChecks([run('ci-ok', 'FAILURE'), run('api', 'TIMED_OUT')]).map((c) => c.name), ['api']);
  assert.deepEqual(failedChecks([run('ci-ok', 'FAILURE')]).map((c) => c.name), ['ci-ok']);
  assert.deepEqual(failedChecks([{ __typename: 'StatusContext', context: 'deploy', state: 'ERROR' }]).map((c) => c.name), ['deploy']);
});

test('only a review of the head commit counts, and the latest one wins', () => {
  assert.equal(headVerdict([review('Request changes', 'old')], HEAD), null);
  assert.equal(stuckReason(pr({ reviews: [review('Request changes'), review('Approve')] })), null);
  assert.equal(headVerdict([review('Approve'), review('Request changes')], HEAD).verdict, 'Request changes');
});

test('fix rounds are counted from agent:fixed marks, including failed attempts', () => {
  assert.equal(fixRounds([{ body: '<!-- agent:fixed abc1234 by=fixer-1 -->\nFixed' }, { body: 'other' }, { body: '<!-- agent:fixed none by=fixer-2 -->' }]), 2);
  assert.equal(fixRounds([]), 0);
});

test('agent settings fall back to their defaults', () => {
  assert.deepEqual(agentSettings({}), { ...AGENT_DEFAULTS, notify: '' });
  const s = agentSettings({ agents: { sessionTimeoutMinutes: 90, maxFixRounds: 'x', staleClaimHours: -1, notify: ' @ada ' } });
  assert.equal(s.sessionTimeoutMinutes, 90);
  assert.equal(s.maxFixRounds, AGENT_DEFAULTS.maxFixRounds);
  assert.equal(s.staleClaimHours, AGENT_DEFAULTS.staleClaimHours);
  assert.equal(s.notify, '@ada');
});

function setup() {
  const dir = mkdtempSync(join(tmpdir(), 'lock-test-'));
  const remote = join(dir, 'remote.git');
  git(['init', '--quiet', '--bare', '--initial-branch=main', remote]);
  const repo = join(dir, 'repo');
  git(['clone', '--quiet', remote, repo]);
  for (const [k, v] of [['user.name', 'Test'], ['user.email', 'test@example.invalid'], ['commit.gpgsign', 'false']]) git(['config', k, v], { cwd: repo });
  writeFileSync(join(repo, 'README.md'), 'x\n');
  git(['add', '.'], { cwd: repo });
  git(['commit', '--quiet', '-m', 'init'], { cwd: repo });
  git(['push', '--quiet', 'origin', 'HEAD:main'], { cwd: repo });
  return { dir, repo };
}

test('a lock branch is taken once, and its age is when it was taken', (t) => {
  const { dir, repo } = setup();
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const head = git(['rev-parse', 'HEAD'], { cwd: repo });
  assert.equal(takeLock({ cwd: repo, ref: 'agent-lock/fix-3-abc', onto: head, claimant: 'fixer-1' }), true);
  assert.equal(takeLock({ cwd: repo, ref: 'agent-lock/fix-3-abc', onto: head, claimant: 'fixer-2' }), false);
  const ages = remoteBranchAges({ cwd: repo, prefix: 'agent-lock/' });
  assert.deepEqual(ages.map((a) => a.ref), ['agent-lock/fix-3-abc']);
  assert.ok(ages[0].ageHours < 1);
  const later = remoteBranchAges({ cwd: repo, prefix: 'agent-lock/', now: Date.now() + 30 * 3600_000 });
  assert.ok(later[0].ageHours > 29);
  assert.ok(branchAgeHours({ cwd: repo, branch: 'main' }) < 1);
  assert.equal(branchAgeHours({ cwd: repo, branch: 'no-such-branch' }), null);
});
