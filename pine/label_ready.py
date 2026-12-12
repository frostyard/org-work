"""Confirm a human-ready wake or reconcile a bounded batch of tracked PR labels.

The ledger is opened read-only. Only this receiver/worker, not the Pine
source, uses GitHub credentials. No ledger transitions or merge actions.
"""
import argparse
from contextlib import contextmanager
from dataclasses import dataclass, replace
import json
import os
from pathlib import Path
import re
import sqlite3
import stat
import subprocess
import sys
import tempfile
import time

REPO = re.compile(r'[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,100}')
LABEL = 'ready-for-human'
KEY = re.compile(r'[A-Za-z0-9_.-]+')
SHA = re.compile(r'[0-9a-f]{40}')
PR = re.compile(r'https://github\.com/([a-z0-9_.-]+/[a-z0-9_.-]+)/pull/([1-9][0-9]{0,9})', re.ASCII | re.I)
PLAN_STATES = {'proposed', 'accepted', 'approved', 'completed'}
STEP_STATES = {'queued', 'coding', 'review', 'reviewed', 'ci', 'ready-for-human', 'done'}
PAGE = 32
BATCH = 3
QUERY = '''query($owner:String!,$repo:String!,$num:Int!){
  repository(owner:$owner,name:$repo){nameWithOwner label(name:"ready-for-human"){id name}
    pullRequest(number:$num){id url state headRefOid headRefName isCrossRepository
      headRepository{nameWithOwner} labels(first:100){nodes{id name} pageInfo{hasNextPage}}}
  }}'''
ADD_NAME = 'addLabelsToLabelable'
REMOVE_NAME = 'removeLabelsFromLabelable'
ADD = '''mutation($pr:ID!,$label:ID!){
  addLabelsToLabelable(input:{labelableId:$pr,labelIds:[$label]}){labelable{... on PullRequest{id}}}}'''
REMOVE = '''mutation($pr:ID!,$label:ID!){
  removeLabelsFromLabelable(input:{labelableId:$pr,labelIds:[$label]}){labelable{... on PullRequest{id}}}}'''


class Unconfirmed(ValueError):
    pass


ERRORS = (ValueError, KeyError, TypeError, AttributeError, OSError, sqlite3.Error, subprocess.SubprocessError)


def match(pattern, value):
    return isinstance(value, str) and pattern.fullmatch(value)


def valid_position(position):
    return (len(position) == 2 and type(position[0]) is int
            and 0 < position[0] < 2**63 and bool(match(KEY, position[1])))


def pr_ref(url):
    m = match(PR, url)
    if m and int(m[2]) <= 2**31 - 1:
        return m[1].lower(), int(m[2])
    return None


@dataclass(frozen=True)
class Target:
    plan: int
    key: str
    repo: str
    num: int

    @property
    def url(self):
        return f'https://github.com/{self.repo}/pull/{self.num}'


@dataclass(frozen=True)
class Binding:
    plan_state: str
    state: str
    sha: str
    protected: bool

    def ready(self, head):
        return self.plan_state == 'approved' and self.state == 'ready-for-human' and self.sha == head


class Ledger:
    def __init__(self, path, repos):
        if not path.is_absolute():
            raise ValueError('expected absolute ledger path')
        if not repos or any(not match(REPO, r) or r.split('/')[1] in ('.', '..') for r in repos):
            raise ValueError('expected one or more exact owner/name repository identifiers')
        self.path = path
        self.repos = frozenset(r.lower() for r in repos)

    def target_from(self, plan, key, repo, pr):
        ref = pr_ref(pr)
        if valid_position((plan, key)) and ref and repo == ref[0] and repo in self.repos:
            return Target(plan, key, *ref)
        return None

    @contextmanager
    def snapshot(self):
        info = self.path.stat()
        if not stat.S_ISREG(info.st_mode) or not info.st_size:
            raise Unconfirmed('expected existing nonempty ledger')
        db = sqlite3.connect(self.path.as_uri() + '?mode=ro', uri=True, timeout=1)
        try:
            db.execute('PRAGMA query_only=ON')
            deadline = time.monotonic() + 2
            db.set_progress_handler(lambda: int(time.monotonic() >= deadline), 1000)
            db.execute('BEGIN')
            yield db
        finally:
            db.close()

    def target(self, plan, key):
        with self.snapshot() as db:
            row = db.execute('SELECT repo,pr FROM steps WHERE plan=? AND key=? AND kind=\'code\'',
                             (plan, key)).fetchone()
        return self.target_from(plan, key, *row) if row else None

    def binding(self, target, branch=None):
        with self.snapshot() as db:
            # Count all bindings, not just approved/ready rows. Case-fold the
            # URL so another step cannot silently claim the same GitHub PR.
            rows = db.execute('''SELECT s.plan,s.key,s.repo,s.pr,s.kind,p.state,s.state,s.sha,
                                        s.integration IS NOT NULL
                                 FROM steps s LEFT JOIN plans p ON p.id=s.plan
                                 WHERE lower(CAST(s.pr AS TEXT))=? LIMIT 2''', (target.url,)).fetchall()
            if len(rows) != 1:
                return None
            plan, key, repo, pr, kind, plan_state, state, sha, integrated = rows[0]
            if self.target_from(plan, key, repo, pr) != target or kind != 'code':
                return None
            if plan_state not in PLAN_STATES or state not in STEP_STATES or not match(SHA, sha):
                raise Unconfirmed('invalid ledger readiness')
            protected = bool(integrated)
            if branch is not None and not protected:
                # A coordinator can resolve by head branch before binding a PR.
                # Reserve that branch even if the integration is not yet bound.
                protected = db.execute('''SELECT EXISTS(SELECT 1 FROM steps
                    WHERE lower(repo)=? AND integration IS NOT NULL AND CASE
                    WHEN typeof(integration)!='text' OR NOT json_valid(integration) THEN 1
                    WHEN json_type(integration,'$.head') IS NOT 'text' THEN 1
                    ELSE json_extract(integration,'$.head')=? END)''', (target.repo, branch)).fetchone()[0] == 1
            return Binding(plan_state, state, sha, protected)

    def page(self, after, ceiling):
        with self.snapshot() as db:
            if ceiling is None:
                ceiling = db.execute('SELECT plan,key FROM steps ORDER BY plan DESC,key DESC LIMIT 1').fetchone()
            if ceiling is None:
                return None, []
            rows = db.execute('''SELECT plan,key,repo,pr,kind,integration IS NOT NULL FROM steps
                                 WHERE (plan,key)>(?,?) AND (plan,key)<=(?,?)
                                 ORDER BY plan,key LIMIT ?''', (*after, *ceiling, PAGE)).fetchall()
            return ceiling, rows


def unique_object(items):
    result = {}
    for key, value in items:
        if key in result:
            raise Unconfirmed('repeated JSON field')
        result[key] = value
    return result


def load_json(raw):
    return json.loads(raw, object_pairs_hook=unique_object)


def graphql(gh, query, *args):
    env = {**os.environ, 'GH_PROMPT_DISABLED': '1'}
    proc = subprocess.run([gh, 'api', '--hostname', 'github.com', 'graphql', '-f', 'query=' + query, *args],
                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          timeout=5, check=True, env=env)
    response = load_json(proc.stdout)
    if ('errors' in response and response['errors'] != []) or not isinstance(response['data'], dict):
        raise Unconfirmed('GitHub request failed')
    return response['data']


@dataclass(frozen=True)
class Remote:
    pr_id: str
    label_id: str
    head: str
    branch: str
    labeled: bool


def text(value):
    return isinstance(value, str) and bool(value.strip())


def remote(target, api):
    owner, name = target.repo.split('/')
    repo = api(QUERY, '-f', 'owner=' + owner, '-f', 'repo=' + name, '-F', 'num=' + str(target.num))['repository']
    p, definition = repo['pullRequest'], repo['label']
    if repo['nameWithOwner'].lower() != target.repo or pr_ref(p['url']) != (target.repo, target.num):
        raise Unconfirmed('GitHub returned another repository or PR')
    if p['state'] in ('CLOSED', 'MERGED') or p['isCrossRepository'] is True:
        return None
    if (p['state'] != 'OPEN' or p['isCrossRepository'] is not False
            or p['headRepository']['nameWithOwner'].lower() != target.repo
            or not match(SHA, p['headRefOid']) or not text(p['headRefName']) or not text(p['id'])):
        raise Unconfirmed('GitHub did not confirm an open same-repository PR and head')
    labels = p['labels']
    if (definition['name'] != LABEL or not text(definition['id'])
            or labels['pageInfo']['hasNextPage'] is not False or not isinstance(labels['nodes'], list)
            or len(labels['nodes']) > 100):
        raise Unconfirmed('missing label definition or incomplete label list')
    by_name, ids = {}, set()
    for node in labels['nodes']:
        name, label_id = node['name'], node['id']
        if not text(name) or not text(label_id) or name.lower() in by_name or label_id in ids:
            raise Unconfirmed('invalid label list')
        by_name[name.lower()] = label_id
        ids.add(label_id)
    actual = by_name.get(LABEL)
    if actual != (definition['id'] if definition['id'] in ids else None):
        raise Unconfirmed('label identity mismatch')
    return Remote(p['id'], definition['id'], p['headRefOid'], p['headRefName'], actual is not None)


def reconcile(target, ledger, api, hint_sha=None):
    original = ledger.binding(target)
    if original is None or (hint_sha is not None and not original.ready(hint_sha)):
        return 'stale'
    if original.protected:
        return 'coordinator-managed'
    observed = remote(target, api)
    if observed is None:
        return 'stale'
    current = ledger.binding(target, observed.branch)
    if current is not None and current.protected:
        return 'coordinator-managed'
    if current != original:
        return 'stale'
    desired = current.ready(observed.head)
    if hint_sha is not None and not desired:
        return 'stale'  # A wake may confirm/add, not remove or act on a newer head.
    if desired == observed.labeled:
        return 'already-labeled' if desired else 'already-clear'

    # Neither API offers an atomic head-conditioned label write. Repeat both
    # reads before writing, then confirm both after, even after an error that
    # might have been returned after the server applied the mutation.
    fresh = remote(target, api)
    if fresh != observed or ledger.binding(target, fresh.branch) != current:
        raise Unconfirmed('PR or ledger changed before label mutation')
    failed = False
    query, name = (ADD, ADD_NAME) if desired else (REMOVE, REMOVE_NAME)
    try:
        response = api(query, '-f', 'pr=' + fresh.pr_id, '-f', 'label=' + fresh.label_id)
        failed = response[name]['labelable']['id'] != fresh.pr_id
    except ERRORS:
        failed = True
    confirmed = remote(target, api)
    latest = ledger.binding(target, confirmed.branch if confirmed is not None else fresh.branch)
    if failed or confirmed != replace(fresh, labeled=desired) or latest != current:
        raise Unconfirmed('label change could not be confirmed; retry on next pass')
    return 'labeled' if desired else 'removed'


def apply(event, ledger, api):
    if (not isinstance(event, dict) or set(event) != {'kind', 'plan', 'step', 'sha', 'pr'}
            or event['kind'] != 'human-ready' or not valid_position((event['plan'], event['step']))
            or not match(SHA, event['sha'])):
        return 'stale'
    target = ledger.target(event['plan'], event['step'])
    if target is None or pr_ref(event['pr']) != (target.repo, target.num):
        return 'stale'
    return reconcile(target, ledger, api, hint_sha=event['sha'])


def poll(ledger, api, cursor, report):
    after, ceiling = cursor if cursor else ((0, ''), None)
    ceiling, rows = ledger.page(after, ceiling)
    attempted = 0
    for plan, key, repo, pr, kind, integrated in rows:
        after = plan, key
        if not valid_position(after):
            raise Unconfirmed('invalid ledger position')
        target = ledger.target_from(plan, key, repo, pr) if kind == 'code' and not integrated else None
        if target is None:
            continue
        try:
            result = reconcile(target, ledger, api)
        except ERRORS:
            result = 'unconfirmed'
        if result in ('labeled', 'removed', 'unconfirmed'):
            report(target.url, result)
        attempted += 1
        if attempted == BATCH:
            break
    # Failures advance the cursor too. A fixed ceiling prevents new rows from
    # indefinitely extending a sweep; every new sweep retries older failures.
    return (after, ceiling) if rows and after < ceiling else None


def load_cursor(path):
    try:
        with path.open('rb') as f:
            data = load_json(f.read(131073))
    except FileNotFoundError:
        return None
    if data is None:
        return None
    if (not isinstance(data, list) or len(data) != 2
            or any(not isinstance(p, list) or not valid_position(p) for p in data) or data[0] >= data[1]):
        raise Unconfirmed('invalid sweep cursor')
    return tuple(map(tuple, data))


def save_cursor(path, cursor):
    with tempfile.NamedTemporaryFile(mode='w', dir=path.parent, delete=False) as f:
        tmp = Path(f.name)
        try:
            json.dump(cursor, f)
            f.flush()
            os.fsync(f.fileno())
            os.replace(tmp, path)
        finally:
            tmp.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--db', type=Path, required=True, metavar='ABSOLUTE_LEDGER')
    parser.add_argument('--repo', action='append', required=True, metavar='OWNER/NAME',
                        help='trusted label target; repeat for each repository')
    parser.add_argument('--gh', type=Path, required=True, metavar='ABSOLUTE_GH')
    parser.add_argument('--poll', type=Path, metavar='ABSOLUTE_CURSOR')
    opts = parser.parse_args()
    if not opts.gh.is_absolute() or (opts.poll is not None and not opts.poll.is_absolute()):
        parser.error('provide absolute --gh and --poll paths')
    try:
        ledger = Ledger(opts.db, opts.repo)
    except ValueError as err:
        parser.error(str(err))

    def api(query, *args):
        return graphql(opts.gh, query, *args)

    if opts.poll is not None:
        cursor = poll(ledger, api, load_cursor(opts.poll), lambda url, result: print(url, result))
        save_cursor(opts.poll, cursor)
    else:
        raw = sys.stdin.buffer.read(8193)
        if len(raw) > 8192:
            raise Unconfirmed('oversize hint')
        print(apply(load_json(raw), ledger, api))


if __name__ == '__main__':
    try:
        main()
    except ERRORS:
        sys.exit('Label not confirmed; check GitHub authentication, current PR and local reconcile state.')
