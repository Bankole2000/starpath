// Why an open pull request is stuck, so a fixer agent can pick it up (scripts/agent fix-next).
// Pure functions over the data `gh pr list/view --json …` returns, so they are testable.
//
// A PR is stuck when, in this order:
//   - it conflicts with the default branch (mergeable: CONFLICTING),
//   - a CI check failed (not the risk gate itself, which fails while a review asks for changes),
//   - the latest agent review of its head commit says "Verdict: Request changes".
// Drafts are waiting on purpose (early start, AGENTS.md) and are left alone, and so is a PR
// already handed to the owner (needs:human-input).

const VERDICT = /^\s*Verdict:\s*(Approve|Request changes|Comment only)\b/im;
const FAILED_RUN = new Set(['FAILURE', 'TIMED_OUT', 'CANCELLED', 'ACTION_REQUIRED', 'STARTUP_FAILURE']);
const FAILED_STATUS = new Set(['FAILURE', 'ERROR']);
export const FIX_MARK = /<!--\s*agent:fixed\s+(\S+)(?:\s+by=(\S+))?\s*-->/g;

/** Defaults for the agent loop settings (.github/risk-rules.json, "agents"); notify is an
 * optional @username or @org/team mentioned when the digest posts something new. */
export const AGENT_DEFAULTS = { sessionTimeoutMinutes: 60, staleClaimHours: 24, maxFixRounds: 3 };
export function agentSettings(rules = {}) {
  const out = { ...AGENT_DEFAULTS, notify: '' };
  for (const [k, v] of Object.entries(rules.agents ?? {})) {
    if (k in AGENT_DEFAULTS && Number(v) > 0) out[k] = Number(v);
    if (k === 'notify' && typeof v === 'string') out.notify = v.trim();
  }
  return out;
}

/** Failed checks on the head commit: [{ name, url }]. `ignore`: check names that aren't CI. */
export function failedChecks(rollup = [], ignore = []) {
  const out = [];
  for (const c of rollup ?? []) {
    const name = c.name ?? c.context ?? '';
    if (!name || ignore.some((i) => name === i || name.startsWith(`${i} `))) continue;
    const failed = c.__typename === 'StatusContext' || c.state !== undefined && c.conclusion === undefined
      ? FAILED_STATUS.has(String(c.state).toUpperCase())
      : FAILED_RUN.has(String(c.conclusion).toUpperCase());
    if (failed) out.push({ name, url: c.detailsUrl ?? c.targetUrl ?? '' });
  }
  // ci-ok only summarizes the other jobs: name it only when nothing else failed.
  const real = out.filter((c) => c.name !== 'ci-ok');
  return real.length ? real : out;
}

/** The latest agent review of the head commit with a verdict: { verdict, body } or null. */
export function headVerdict(reviews = [], headSha) {
  const onHead = (reviews ?? []).filter((r) => (r.commit?.oid ?? r.commit_id) === headSha && VERDICT.test(r.body ?? ''));
  const last = onHead.at(-1);
  return last ? { verdict: last.body.match(VERDICT)[1], body: last.body } : null;
}

/**
 * Why a PR is stuck: { reason: 'conflict' | 'ci' | 'changes', detail } or null.
 * pr: { isDraft, mergeable, labels, headRefOid, statusCheckRollup, reviews }.
 */
export function stuckReason(pr, { ignoreChecks = ['risk-gate', 'risk gate (evaluate)', 'evaluate'], humanLabel = 'needs:human-input' } = {}) {
  const labels = (pr.labels ?? []).map((l) => l.name ?? l);
  if (pr.isDraft || labels.includes(humanLabel)) return null;
  if (String(pr.mergeable).toUpperCase() === 'CONFLICTING') return { reason: 'conflict', detail: 'conflicts with the default branch' };
  const failed = failedChecks(pr.statusCheckRollup, ignoreChecks);
  if (failed.length) return { reason: 'ci', detail: `failed checks: ${failed.map((c) => c.name).join(', ')}`, checks: failed };
  const v = headVerdict(pr.reviews, pr.headRefOid);
  if (v && /^request changes$/i.test(v.verdict)) return { reason: 'changes', detail: 'the agent review asks for changes', review: v.body };
  return null;
}

/** How many fix rounds a PR has had, from the agent:fixed marks in its comments. */
export function fixRounds(comments = []) {
  let n = 0;
  for (const c of comments ?? []) n += [...String(c.body ?? '').matchAll(FIX_MARK)].length;
  return n;
}
