import assert from 'node:assert/strict';
import test from 'node:test';
import start, { type } from './org-work-handoffs.ts';

const opts = { reader: '/opt/Org Work/handoff-reader', database: '/state/Fixture DB.sqlite3' };
const review = { plan: 1, step: 'build', sha: 'a'.repeat(40), kind: 'review-needed' } as const;
const ready = { ...review, step: 'ship', kind: 'human-ready', pr: 'https://github.com/Acme/Lib.x/pull/12' } as const;
function harness(kv = new Map<string, string>()) {
  let look!: (signal: AbortSignal) => Promise<void>;
  const result = { code: 0, truncated: false, output: '[]' };
  const events: unknown[][] = [], status: string[] = [];
  const commands: string[] = [];
  let writes = 0, failExec = false;
  start({ options: opts, poll(every, cb) { assert.equal(every, '1m'); look = cb; },
    async exec(cmd, settings) {
      commands.push(cmd);
      assert.ok(settings.maxBytes > 0 && settings.maxBytes <= 1024 * 1024);
      assert.ok(settings.timeoutMs > 0 && settings.timeoutMs <= 30_000);
      assert.ok(settings.signal instanceof AbortSignal);
      if (failExec) throw new Error('secret stderr');
      return result;
    },
    emit(name, row) { events.push([name, row]); },
    kv: { get: key => kv.get(key), set(key, value) { writes++; kv.set(key, value); } },
    status(line) { status.push(line); },
  });
  return { kv, result, events, commands, status, writes: () => writes, failExec: (v: boolean) => { failExec = v; },
    poll(rows?: unknown, signal = new AbortController().signal) {
      if (rows !== undefined) result.output = JSON.stringify(rows);
      return look(signal);
    } };
}

test('read-only plan and fixed quoted command; reject unsafe paths at setup and start', async () => {
  const plan = type.plan({ ...opts, every: '45s' }, {});
  assert.deepEqual(plan.options, { ...opts, every: '45s' });
  assert.equal(plan.opens, false);
  assert.deepEqual(Object.keys(type.options.properties).sort(), ['database', 'every', 'reader']);
  for (const key of ['reader', 'database']) {
    for (const path of [null, 'relative', '/tmp/x;id', '/tmp/$(id)', '/tmp/a`id`', "/tmp/a'b", '/tmp/new\nline', '/tmp/../bin/reader', '/']) {
      const options = { ...opts, [key]: path };
      assert.throws(() => type.plan(options));
      assert.throws(() => start({ options } as Parameters<typeof start>[0]), /absolute/);
    }
  }
  assert.throws(() => type.plan({ ...opts, every: '0s' }));
  const h = harness(); await h.poll([]);
  assert.deepEqual(h.commands, ["'/opt/Org Work/handoff-reader' --db '/state/Fixture DB.sqlite3'"]);
});

test('deduplicate rows and polls, repair only review on restart, notice changed SHA/PR', async () => {
  const h = harness(); await h.poll([review, ready, review]); await h.poll([ready, review]);
  assert.deepEqual(h.events, [[review.kind, review], [ready.kind, ready]]);
  assert.equal(h.writes(), 1);
  const r = harness(h.kv);
  r.result.truncated = true; await assert.rejects(r.poll([review, ready]));
  r.result.truncated = false; await r.poll(); await r.poll();
  assert.deepEqual(r.events, [[review.kind, review]]);
  const updated = { ...review, sha: 'b'.repeat(40) }, newPR = { ...ready, pr: 'https://github.com/Acme/Lib.x/pull/13' };
  await r.poll([updated, newPR]); await r.poll();
  assert.deepEqual(r.events.slice(1), [[review.kind, updated], [ready.kind, newPR]]);
});

test('repair windows are per hint and durable across restarts', async t => {
  const hour = 3_600_000; let now = hour * 100;
  t.mock.method(Date, 'now', () => now);
  const h = harness(); await h.poll([review, ready]);
  now += hour - 1; await h.poll(); assert.equal(h.events.length, 2);
  now++; await h.poll(); assert.deepEqual(h.events.slice(2), [[review.kind, review]]);
  now += 23 * hour - 1;
  const r = harness(h.kv); await r.poll([review, ready]); now++; await r.poll(); await r.poll();
  assert.deepEqual(r.events, [[review.kind, review], [ready.kind, ready]]);
});

test('a complete snapshot retires stale receipts, including an empty board', async () => {
  const h = harness(); await h.poll([ready, review]); await h.poll([ready]); await h.poll([review, ready]);
  assert.deepEqual(h.events.slice(2), [[review.kind, review]]);
  await h.poll([]); assert.deepEqual([...h.kv.values()].map(s => JSON.parse(s)), [{}]);
  const r = harness(h.kv); await r.poll([]); assert.deepEqual(r.events, []);
  await r.poll([ready]); assert.deepEqual(r.events, [[ready.kind, ready]]);
});

test('reject the entire invalid snapshot; no partial events, raw errors, text or arbitrary URLs', async () => {
  const h = harness(); await h.poll([ready]); const saved = [...h.kv];
  for (const bad of [
    null, { ...ready, title: 'secret note' }, { ...review, kind: 'approved' }, { ...review, pr: ready.pr },
    { ...ready, pr: undefined }, { ...ready, step: 'secret note' }, { ...ready, step: 'a'.repeat(1024) },
    { ...ready, plan: Number.MAX_SAFE_INTEGER + 1 }, { ...ready, plan: -1 }, { ...ready, sha: 'secret note' },
    ...['https://elsewhere.com/a/b/pull/1', 'https://github.com@elsewhere.com/a/b/pull/1',
      'https://github.com/a/../pull/1', 'https://github.com/a/%2e%2e/pull/1', ready.pr + '?secret', ready.pr + '#secret',
      ready.pr + '\n', 'https://github.com/a/b/pull/01', 'https://github.com/a/b/pull/9999999999999999999'].map(pr => ({ ...ready, pr })),
  ]) {
    await assert.rejects(h.poll([review, bad]), { message: 'Handoff poll failed' });
  }
  await assert.rejects(h.poll([review, { ...review, sha: 'b'.repeat(40) }]));
  await assert.rejects(h.poll(Array(1025).fill(review)));
  assert.deepEqual(h.events, [[ready.kind, ready]]); assert.deepEqual([...h.kv], saved); assert.equal(h.writes(), 1);
  assert.doesNotMatch(JSON.stringify([...h.status, ...h.kv.values(), ...h.events]), /secret|elsewhere/);
  await h.poll([review, ready]); assert.deepEqual(h.events.slice(1), [[review.kind, review]]);
});

test('failed, truncated, malformed and aborted reads preserve receipts until retry', async () => {
  const h = harness(); await h.poll([ready]); const saved = [...h.kv];
  h.result.code = 1; await assert.rejects(h.poll([])); h.result.code = 0;
  h.result.truncated = true; await assert.rejects(h.poll([])); h.result.truncated = false;
  h.result.output = 'secret stderr'; await assert.rejects(h.poll(), { message: 'Handoff poll failed' });
  h.failExec(true); await assert.rejects(h.poll(), { message: 'Handoff poll failed' }); h.failExec(false);
  await h.poll([], AbortSignal.abort());
  assert.equal(h.writes(), 1); assert.deepEqual([...h.kv], saved);
  await h.poll([review, ready]); assert.deepEqual(h.events, [[ready.kind, ready], [review.kind, review]]);
});
