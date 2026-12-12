"""Controlled replay: real temporary SQLite snapshots, no network or live writes."""
from collections import defaultdict
from contextlib import closing
import json
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from label_ready import (ADD, ADD_NAME, LABEL, QUERY, REMOVE, REMOVE_NAME, Ledger,
                         Unconfirmed, apply, graphql, load_cursor, poll, save_cursor)

SCRIPT = Path(__file__).resolve().with_name('label_ready.py')
REPO = 'example/widget'
URL = f'https://github.com/{REPO}/pull/'
B, C = 'b' * 40, 'c' * 40
SCHEMA = Path(__file__).resolve().parents[1] / 'internal/ledger/schema.sql'


class GitHub:
    def __init__(self):
        self.labels = defaultdict(lambda: {'keep': 'other-id'})
        self.head = B
        self.state = 'OPEN'
        self.fork = False
        self.branch = 'fixture-branch'
        self.writes = []
        self.queries = []
        self.num = None
        self.on_query = lambda p: None
        self.on_write = lambda: None
        self.apply_write = True

    def label(self, num=2):
        self.labels[num][LABEL] = 'label-id'

    def api(self, query, *args):
        if query in (ADD, REMOVE):
            assert args == ('-f', f'pr=pr-{self.num}', '-f', 'label=label-id'), args
            self.writes.append((query, self.num))
            if self.apply_write:
                if query == ADD:
                    self.label(self.num)
                else:
                    self.labels[self.num].pop(LABEL, None)
            self.on_write()
            name = ADD_NAME if query == ADD else REMOVE_NAME
            return {name: {'labelable': {'id': f'pr-{self.num}'}}}
        assert query == QUERY and args[:5] == ('-f', 'owner=example', '-f', 'repo=widget', '-F')
        self.num = int(args[-1].split('=')[1]); self.queries.append(self.num)
        p = dict(id=f'pr-{self.num}', url=URL + str(self.num), state=self.state, headRefOid=self.head,
                 headRefName=self.branch, isCrossRepository=self.fork,
                 headRepository={'nameWithOwner': 'elsewhere/fork' if self.fork else REPO},
                 labels=dict(nodes=[dict(name=n, id=i) for n, i in self.labels[self.num].items()],
                             pageInfo={'hasNextPage': False}))
        self.on_query(p)
        return {'repository': dict(nameWithOwner=REPO, label={'id': 'label-id', 'name': LABEL}, pullRequest=p)}


class LabelTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.db = Path(temp.name) / 'local?name.sqlite'
        self.cursor = Path(temp.name) / 'cursor.json'
        with closing(sqlite3.connect(self.db)) as db:
            db.executescript(SCHEMA.read_text())
        self.add_row(1, 2)
        self.event = dict(kind='human-ready', plan=1, step='fixture', sha=B, pr=URL + '2')
        self.gh = GitHub()

    def sql(self, query, params=()):
        with closing(sqlite3.connect(self.db)) as db, db:
            return db.execute(query, params).fetchall()

    def add_row(self, plan, num, *, sha=B, state='ready-for-human', repo=REPO, integration=None, url=None):
        self.sql("INSERT INTO plans(id,title,evidence,state) VALUES(?,'test','test','approved')", (plan,))
        self.sql('''INSERT INTO steps(plan,key,repo,brief,done,deps,kind,state,sha,pr,integration)
                    VALUES(?,'fixture',?,'b','d','[]','code',?,?,?,?)''',
                 (plan, repo, state, sha, url or (URL + str(num) if num else None), integration))

    def wake(self, event=None):
        return apply(self.event if event is None else event, Ledger(self.db, [REPO]), self.gh.api)

    def tick(self):
        # Each tick opens a fresh ledger and resumes only from durable cursor
        # data, just as a newly started worker would.
        reports = []
        next_cursor = poll(Ledger(self.db, [REPO]), self.gh.api, load_cursor(self.cursor),
                           lambda url, result: reports.append((url, result)))
        save_cursor(self.cursor, next_cursor)
        return reports

    def test_controlled_replay(self):
        self.assertEqual(self.wake(), 'labeled')
        self.assertEqual(self.wake(), 'already-labeled')
        self.assertEqual(self.tick(), [])
        # Push C but do not submit it to the ledger. No Pine event is needed.
        self.gh.head = C
        self.assertEqual(self.wake(), 'stale')
        self.assertEqual(self.tick(), [(URL + '2', 'removed')])
        self.assertEqual(self.sql('SELECT state,sha FROM steps'), [('ready-for-human', B)])
        self.assertEqual(self.tick(), [])
        # Reproduce stale presence after C has been submitted but not approved.
        self.sql("UPDATE steps SET state='review',sha=?", (C,))
        self.gh.label()
        self.assertEqual(self.tick(), [(URL + '2', 'removed')])
        self.assertEqual(self.gh.labels[2], {'keep': 'other-id'})
        self.sql("UPDATE steps SET state='ready-for-human'")
        self.assertEqual(self.tick(), [(URL + '2', 'labeled')])
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.gh.writes, [(ADD, 2), (REMOVE, 2), (REMOVE, 2), (ADD, 2)])

    def test_same_head_no_longer_ready_or_approved(self):
        for command in ("UPDATE steps SET state='review'", "UPDATE plans SET state='completed'"):
            with self.subTest(command=command):
                self.sql("UPDATE steps SET state='ready-for-human'")
                self.gh.label()
                self.sql(command)
                self.assertEqual(self.tick(), [(URL + '2', 'removed')])
                self.assertEqual(self.tick(), [])

    def test_untrusted_wakes_do_not_select_mutation_targets(self):
        for event in ({}, dict(self.event, plan=True), dict(self.event, plan=2), dict(self.event, pr=URL + '3'),
                      dict(self.event, sha=C), dict(self.event, repo=REPO)):
            self.assertEqual(self.wake(event), 'stale')
        self.assertEqual(self.gh.queries, [])

    def test_fork_closed_merged_unbound_and_not_allowlisted(self):
        self.add_row(2, None)
        self.add_row(3, 4, repo='someone/unmanaged', url='https://github.com/someone/unmanaged/pull/4')
        self.gh.label()
        self.gh.head = C
        for state, fork in (('CLOSED', False), ('MERGED', False), ('OPEN', True)):
            self.gh.state, self.gh.fork = state, fork
            self.assertEqual(self.tick(), [])
            self.assertEqual(self.gh.labels[2][LABEL], 'label-id')
        self.assertEqual(self.gh.queries, [2, 2, 2])
        self.assertEqual(self.gh.writes, [])

    def test_ambiguous_binding_including_case_alias(self):
        self.add_row(2, 2, state='done', url=URL.upper() + '2')
        self.gh.label()
        self.gh.head = C
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.wake(), 'stale')
        self.assertEqual(self.gh.queries, [])
        self.assertIn(LABEL, self.gh.labels[2])

    def test_coordinator_bound_and_unbound(self):
        integration = json.dumps({'head': self.gh.branch, 'label': LABEL})
        self.sql('UPDATE steps SET integration=?', (integration,))
        self.assertEqual(self.wake(), 'coordinator-managed')
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.gh.queries, [])
        self.sql('UPDATE steps SET integration=NULL')
        self.add_row(2, None, integration=integration)
        self.assertEqual(self.wake(), 'coordinator-managed')
        self.gh.label()
        self.gh.head = C
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.gh.writes, [])
        self.assertIn(LABEL, self.gh.labels[2])

    def test_incomplete_or_error_is_not_evidence_to_remove(self):
        self.gh.label()
        self.gh.head = C
        for inject in (lambda p: p['labels']['pageInfo'].update(hasNextPage=True),
                       lambda p: p.pop('headRefOid'), lambda p: p.update(headRefOid='?'),
                       lambda p: p.update(isCrossRepository=None), lambda p: p.update(headRepository=None),
                       lambda p: p['labels'].update(nodes=[None]), lambda p: p.update(url=URL + '5')):
            self.gh.on_query = inject
            self.assertEqual(self.tick(), [(URL + '2', 'unconfirmed')])
        self.gh.on_query = self.fail_network
        self.assertEqual(self.tick(), [(URL + '2', 'unconfirmed')])
        self.assertEqual(self.gh.writes, [])
        self.assertIn(LABEL, self.gh.labels[2])

    @staticmethod
    def fail_network(*_args):
        raise subprocess.TimeoutExpired('gh', 5)

    def test_pre_write_remote_race(self):
        self.gh.label()
        self.gh.head = C

        def on_query(p):
            if len(self.gh.queries) == 2:
                p['headRefOid'] = B
                self.gh.head = B

        self.gh.on_query = on_query
        self.assertEqual(self.tick(), [(URL + '2', 'unconfirmed')])
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.gh.writes, [])

    def test_pre_write_ledger_race(self):
        self.gh.label()
        self.gh.head = C

        def on_query(_p):
            if len(self.gh.queries) == 2:
                self.sql('UPDATE steps SET sha=?', (C,))

        self.gh.on_query = on_query
        self.assertEqual(self.tick(), [(URL + '2', 'unconfirmed')])
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.gh.writes, [])

    def test_write_race_after_adding_converges(self):
        self.gh.on_write = lambda: setattr(self.gh, 'head', C)
        with self.assertRaises(Unconfirmed):
            self.wake()
        self.assertIn(LABEL, self.gh.labels[2])
        self.assertEqual(self.tick(), [(URL + '2', 'removed')])
        self.assertEqual(self.gh.labels[2], {'keep': 'other-id'})

    def test_write_race_after_removal_restores(self):
        self.gh.label()
        self.gh.head = C
        self.gh.on_write = lambda: self.sql('UPDATE steps SET sha=?', (C,))
        self.assertEqual(self.tick(), [(URL + '2', 'unconfirmed')])
        self.assertNotIn(LABEL, self.gh.labels[2])
        self.assertEqual(self.tick(), [(URL + '2', 'labeled')])

    def test_missing_readback_or_lost_ack(self):
        self.gh.apply_write = False
        with self.assertRaises(Unconfirmed):
            self.wake()
        self.assertEqual(self.gh.queries, [2, 2, 2])
        self.gh.apply_write = True
        self.gh.on_write = self.fail_network
        self.assertEqual(self.tick(), [(URL + '2', 'unconfirmed')])
        self.assertEqual(self.gh.queries, [2] * 6)
        self.assertEqual(self.tick(), [])
        self.assertIn(LABEL, self.gh.labels[2])

    def test_batch_continues_across_restart_and_errors_with_fixed_ceiling(self):
        for plan in range(2, 6):
            self.add_row(plan, plan + 1)
        for num in (2, 3, 4):
            self.gh.label(num)

        def on_query(_p):
            if self.gh.num <= 4:
                self.fail_network()

        self.gh.on_query = on_query
        self.assertEqual(self.tick(), [(URL + str(n), 'unconfirmed') for n in (2, 3, 4)])
        self.assertEqual(load_cursor(self.cursor), ((3, 'fixture'), (5, 'fixture')))
        self.add_row(6, 7)
        self.assertEqual(self.tick(), [(URL + str(n), 'labeled') for n in (5, 6)])
        self.assertIsNone(load_cursor(self.cursor))
        self.gh.on_query = lambda _p: None
        self.assertEqual(self.tick(), [])
        self.assertEqual(self.tick(), [(URL + '7', 'labeled')])

    def test_bounded_paging_of_unbound_steps(self):
        for plan in range(2, 40):
            self.add_row(plan, None)
        self.add_row(40, 3)
        self.assertEqual(self.tick(), [(URL + '2', 'labeled')])
        self.assertEqual(load_cursor(self.cursor), ((32, 'fixture'), (40, 'fixture')))
        self.assertEqual(self.tick(), [(URL + '3', 'labeled')])

    def test_missing_or_unreadable_ledger_does_not_bootstrap(self):
        self.db.unlink()
        with self.assertRaises(FileNotFoundError):
            self.tick()
        self.assertFalse(self.db.exists())
        self.db.touch()
        with self.assertRaises(Unconfirmed):
            self.wake()
        self.assertEqual(self.db.stat().st_size, 0)
        self.assertEqual(self.gh.queries, [])

    def test_allowlist_required_for_wake_and_poll(self):
        ledger = Ledger(self.db, ['example/other'])
        self.assertEqual(apply(self.event, ledger, self.gh.api), 'stale')
        self.assertIsNone(poll(ledger, self.gh.api, None, self.fail))
        self.assertEqual(self.gh.queries, [])
        self.assertEqual(self.gh.writes, [])
        with self.assertRaises(ValueError):
            Ledger(self.db, [])

    def test_cli_requires_explicit_deployment_configuration(self):
        db = ['--db', str(self.db)]
        repo = ['--repo', REPO]
        gh = ['--gh', str(self.db.parent / 'no-gh')]
        invalid = ['', '*', 'example/*', 'example/..', 'example/widget/extra', 'https://github.com/' + REPO]
        for args in [db + gh, repo + gh, db + repo, db + repo + ['--gh', 'gh'],
                     ['--db', 'relative'] + repo + gh, db + repo + gh + ['--poll', 'relative'],
                     *(db + gh + repo + ['--repo', bad] for bad in invalid)]:
            with self.subTest(args=args):
                result = subprocess.run([sys.executable, SCRIPT, *args], input=json.dumps(self.event),
                                        text=True, capture_output=True, timeout=10)
                self.assertEqual(result.returncode, 2, result.stderr)

    def test_cli_replay_with_fake_gh(self):
        gh = self.db.parent / 'gh'
        state = gh.with_suffix('.json')
        gh.write_text('#!' + sys.executable + '\n' + r'''
import json
from pathlib import Path
import sys

assert sys.argv[1:6] == ['api', '--hostname', 'github.com', 'graphql', '-f']
path = Path(__file__).with_suffix('.json')
s = json.loads(path.read_text())
q = sys.argv[6]
label = {'name': 'ready-for-human', 'id': 'label-id'}
if 'query($owner' in q:
    assert sys.argv[7:] == ['-f', 'owner=example', '-f', 'repo=widget', '-F', 'num=2']
    p = dict(id='pr-id', url='https://github.com/example/widget/pull/2',
             state='OPEN', headRefOid=s['head'], headRefName='fixture', isCrossRepository=False,
             headRepository={'nameWithOwner': 'example/widget'},
             labels=dict(nodes=s['labels'], pageInfo={'hasNextPage': False}))
    data = {'repository': dict(nameWithOwner='example/widget', label=label, pullRequest=p)}
else:
    assert sys.argv[7:] == ['-f', 'pr=pr-id', '-f', 'label=label-id']
    if 'removeLabelsFromLabelable' in q:
        name = 'removeLabelsFromLabelable'
        s['labels'].remove(label)
    else:
        assert 'addLabelsToLabelable' in q
        name = 'addLabelsToLabelable'
        s['labels'].append(label)
    path.write_text(json.dumps(s))
    data = {name: {'labelable': {'id': 'pr-id'}}}
print(json.dumps({'data': data}))
''')
        gh.chmod(0o700)
        keep = {'name': 'other', 'id': 'keep-id'}
        state.write_text(json.dumps({'head': B, 'labels': [keep]}))
        cmd = [sys.executable, SCRIPT, '--db', str(self.db), '--gh', str(gh),
               '--repo', 'example/other', '--repo', REPO.upper()]

        def run():
            return subprocess.check_output([*cmd, '--poll', str(self.cursor)], text=True,
                                           stdin=subprocess.DEVNULL, timeout=20).strip()

        self.assertEqual(run(), URL + '2 labeled')
        self.assertEqual(subprocess.check_output(cmd, input=json.dumps(self.event), text=True,
                                                 timeout=20).strip(), 'already-labeled')
        s = json.loads(state.read_text())
        s['head'] = C
        state.write_text(json.dumps(s))
        self.assertEqual(run(), URL + '2 removed')
        self.assertEqual(json.loads(state.read_text())['labels'], [keep])
        self.assertEqual(run(), '')
        self.assertEqual(self.sql('SELECT sha,state FROM steps'), [(B, 'ready-for-human')])

    def test_graphql_rejects_partial_and_duplicate_fields(self):
        for payload in ({'data': {}, 'errors': [{'message': 'partial'}]}, {'data': None}):
            with patch('label_ready.subprocess.run', return_value=subprocess.CompletedProcess([], 0, json.dumps(payload))):
                with self.assertRaises(Unconfirmed):
                    graphql('/fake/gh', QUERY)
        with patch('label_ready.subprocess.run', return_value=subprocess.CompletedProcess([], 0, b'{"data":null,"data":{}}')):
            with self.assertRaises(Unconfirmed):
                graphql('/fake/gh', QUERY)


if __name__ == '__main__':
    unittest.main()
