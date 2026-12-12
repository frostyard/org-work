// Real SQLite + fresh role-scoped MCP processes; simulated Pine polling/KV only.
import assert from 'node:assert/strict';
import { execFileSync, execSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import test from 'node:test';
import start from './org-work-handoffs.ts';

test('startup finds pending reviews; stale/duplicate wakes cannot advance replacement; green is not done', async t => {
  const tmp = mkdtempSync(join(tmpdir(), 'handoff-e2e-'));
  t.after(() => rmSync(tmp, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, '..');
  const db = join(tmp, 'fixture.sqlite3');
  function build(name) {
    const path = join(tmp, name);
    execFileSync('go', ['build', '-o', path, './cmd/' + name], {
      cwd: root, env: { ...process.env, CGO_ENABLED: '0' },
    });
    return path;
  }
  const ow = build('org-work');
  const reader = build('org-work-hints');
  const raw = (cmd, args) => execFileSync(cmd, args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
  const cli = (...args) => JSON.parse(raw(ow, ['--db', db, ...args]));
  const mcp = (role, provider, name, args) => raw('python3', [
    join(root, 'pine/testdata/call.py'), '--bin', ow, '--db', db, '--role', role,
    '--actor', 'test-' + role, '--provider', provider, 'call', name, JSON.stringify(args),
  ]);
  const guard = event => JSON.parse(execFileSync('python3', [
    join(root, 'pine/receiver.py'), '--reader', reader, '--db', db,
  ], { input: JSON.stringify(event), encoding: 'utf8' }));

  const receipts = new Map(), events = [];
  let look;
  const restart = () => start({
    options: { reader, database: db },
    poll(_interval, fn) { look = fn; },
    status() {},
    kv: receipts,
    async exec(command) {
      return { code: 0, output: execSync(command, { encoding: 'utf8' }), truncated: false };
    },
    emit(topic, payload) { events.push([topic, payload]); },
  });
  const poll = () => look(new AbortController().signal);
  const id = cli('propose', 'test-only', 'test-only');
  const other = cli('propose', 'unapproved', 'test-only');
  restart();
  await poll();
  assert.deepEqual(events, []);
  cli('accept', String(id));
  await poll();
  assert.deepEqual(events, []);
  const manifest = join(tmp, 'manifest.json');
  writeFileSync(manifest, JSON.stringify([{
    key: 'bridge', repo: 'example/widget', brief: 'fixture brief', done: 'fixture criterion', deps: [],
  }]));
  const a = 'a'.repeat(40), b = 'b'.repeat(40), pr = 'https://github.com/example/widget/pull/1';
  cli('approve', String(id), `https://github.com/example/widget/blob/${a}/plan.md`, manifest);
  const target = { plan: id, key: 'bridge' };
  mcp('coder', 'demo-a', 'claim', target);
  mcp('coder', 'demo-a', 'submit_patch', { ...target, sha: a });
  restart();
  await poll();
  await poll();
  assert.equal(events.length, 1);
  assert.equal(events[0][0], 'review-needed');
  assert.equal(events[0][1].sha, a);
  assert.deepEqual(guard(events[0][1]), events[0][1]);

  mcp('coder', 'demo-a', 'submit_patch', { ...target, sha: b });
  assert.equal(guard(events[0][1]), null);
  const review = sha => mcp('reviewer', 'demo-b', 'review', { ...target, sha, passed: true, notes: 'synthetic fixture' });
  assert.throws(() => review(a));
  await poll();
  assert.equal(events.at(-1)[1].sha, b);
  restart();
  await poll();
  assert.equal(events.length, 3);
  review(b);
  assert.throws(() => review(b));
  await poll();

  cli('observe', String(id), 'bridge', 'pr', b, pr);
  cli('observe', String(id), 'bridge', 'green', b, 'fixture attestation');
  await poll();
  assert.deepEqual(events.at(-1), ['human-ready', { plan: id, step: 'bridge', kind: 'human-ready', sha: b, pr }]);
  restart();
  await poll();
  assert.equal(events.length, 4);
  const board = cli('board');
  assert.equal(board.steps[0].state, 'ready-for-human');
  assert.equal(board.plans.find(p => p.id === other).state, 'proposed');
  assert.equal(cli('history', String(id)).filter(e => e.action === 'reviewed').length, 1);
});
