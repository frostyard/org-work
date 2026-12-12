// Standalone: Pine copies this module. The dedicated read-only reader is the
// authority for approval and current state; events are hints, never authority.
const HOUR = 3_600_000;
const MAX_ROWS = 1024;
const MAX_BYTES = 512 * 1024;
const RECEIPTS = 'org-work-handoffs-v1';

type Options = { reader: string; database: string; every: string };
type Hint = { plan: number; step: string; sha: string; kind: 'review-needed' | 'human-ready'; pr?: string };
type Source = {
  options: Record<string, unknown>;
  poll(every: string, look: (signal: AbortSignal) => Promise<void>): void;
  exec(command: string, opts: { signal: AbortSignal; timeoutMs: number; maxBytes: number }): Promise<{ code: number; output: string; truncated: boolean }>;
  emit(event: string, payload: Hint): unknown;
  kv: { get(key: string): unknown; set(key: string, value: string): unknown };
  status(line: string): void;
};

function absolutePath(value: unknown): string {
  // Deliberately small POSIX path alphabet. Quote even allowed spaces. No shell
  // operators, expansions, quotes, control chars, flags, or traversal segments.
  if (typeof value !== 'string' || value.length > 4096 || !value.startsWith('/') ||
      /[^A-Za-z0-9/ _.+@-]/.test(value) || value.slice(1).split('/').some(p => !p || p === '.' || p === '..')) {
    throw new Error('Expected an absolute reader or database file path');
  }
  return value;
}
function options(raw: Record<string, unknown>): Options {
  const every = raw.every === undefined ? '1m' : raw.every;
  if (typeof every !== 'string' || !/^[1-9][0-9]{0,4}[smh]$/.test(every)) throw new Error('Expected a poll interval in s, m or h');
  return { reader: absolutePath(raw.reader), database: absolutePath(raw.database), every };
}
export const type = {
  summary: 'Report review-needed and human-ready hints for approved org-work steps',
  options: {
    type: 'object', required: ['reader', 'database'], additionalProperties: false,
    properties: {
      reader: { type: 'string', description: 'Absolute path to the dedicated read-only org-work handoff reader' },
      database: { type: 'string', description: 'Absolute path to the org-work SQLite database' },
      every: { type: 'string', description: 'Poll interval in seconds, minutes or hours (default: 1m)' },
    },
  },
  plan(raw: Record<string, unknown>, _setup?: unknown) {
    const opts = options(raw);
    return { options: opts, does: [`Run ${opts.reader} read-only on ${opts.database} every ${opts.every}; emit review and human-ready hints`], opens: false };
  },
};

function canonicalPR(value: unknown): value is string {
  if (typeof value !== 'string' || value.length > 512) return false;
  const parts = /^https:\/\/github\.com\/([A-Za-z0-9_.-]+)\/([A-Za-z0-9_.-]+)\/pull\/([1-9][0-9]{0,18})$/.exec(value);
  return !!parts && !parts.slice(1, 3).some(p => p === '.' || p === '..') && BigInt(parts[3]) <= 9223372036854775807n;
}
function snapshot(output: string): Map<string, Hint> {
  if (typeof output !== 'string' || output.length > MAX_BYTES) throw new Error('Invalid snapshot');
  const rows: unknown = JSON.parse(output);
  if (!Array.isArray(rows) || rows.length > MAX_ROWS) throw new Error('Invalid snapshot');
  const hints = new Map<string, Hint>();
  for (const r of rows) {
    if (!r || typeof r !== 'object' || Array.isArray(r) || Object.keys(r).some(k => !['plan','step','sha','kind','pr'].includes(k)) ||
        !Number.isSafeInteger(r.plan) || r.plan < 1 || typeof r.step !== 'string' || !/^[A-Za-z0-9_.-]{1,256}$/.test(r.step) ||
        typeof r.sha !== 'string' || !/^[a-f0-9]{40}$/.test(r.sha) ||
        !(r.kind === 'review-needed' && !Object.hasOwn(r, 'pr') || r.kind === 'human-ready' && canonicalPR(r.pr))) {
      throw new Error('Invalid hint');
    }
    const hint: Hint = { plan: r.plan, step: r.step, sha: r.sha, kind: r.kind };
    if (r.kind === 'human-ready') hint.pr = r.pr;
    const key = `${r.plan}:${r.step}`;
    const prev = hints.get(key);
    if (prev && (prev.kind !== hint.kind || prev.sha !== hint.sha || prev.pr !== hint.pr)) throw new Error('Conflicting hints');
    hints.set(key, hint);
  }
  return hints;
}

type Receipts = Record<string, [string, number]>;
export default function start(source: Source) {
  const { reader, database, every } = options(source.options);
  const command = `'${reader}' --db '${database}'`;
  let startup = true;
  source.poll(every, async signal => {
    try {
      const result = await source.exec(command, { signal, timeoutMs: 15_000, maxBytes: MAX_BYTES });
      if (result.code !== 0 || result.truncated) throw new Error('Reader failed');
      // Validate the entire snapshot before emitting anything or pruning stale receipts.
      const hints = snapshot(result.output);
      const saved = await source.kv.get(RECEIPTS);
      const previous: Receipts = typeof saved === 'string' ? JSON.parse(saved) : {};
      const next: Receipts = {};
      let changed = Object.keys(previous).length !== hints.size;
      const now = Date.now();
      for (const [key, hint] of hints) {
        signal.throwIfAborted();
        const stamp = `${hint.kind}:${hint.sha}:${hint.pr ?? ''}`;
        const old = previous[key];
        const review = hint.kind === 'review-needed';
        if (!old || old[0] !== stamp || !Number.isSafeInteger(old[1]) || old[1] > now ||
            (startup && review) || now - old[1] >= (review ? HOUR : 24 * HOUR)) {
          await source.emit(hint.kind, hint);
          next[key] = [stamp, now];
          changed = true;
        } else next[key] = old;
      }
      signal.throwIfAborted();
      // One bounded receipt set, consisting only of outstanding rows. Emit
      // before checkpoint: a crash may replay a hint, but cannot swallow one.
      if (changed) await source.kv.set(RECEIPTS, JSON.stringify(next));
      startup = false;
      source.status(`${hints.size} outstanding handoff(s)`);
    } catch {
      if (signal.aborted) return;
      // Reader stderr, malformed JSON and exception messages may be private.
      source.status('Handoff poll failed; retrying');
      throw new Error('Handoff poll failed');
    }
  });
}
