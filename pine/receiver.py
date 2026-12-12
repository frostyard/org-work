"""Read one untrusted event's payload from stdin; emit a minimal current handoff, or null.
Read-only, no review/merge side effects. Pass --db ABSOLUTE_PATH --reader ABSOLUTE_PATH
from trusted deployment config, NEVER from event data. Re-check again when recording review.
"""
import argparse
import json
from pathlib import Path
import subprocess
import sys


def current(event, rows):
    if not isinstance(event, dict):
        return None
    matched = next((row for row in rows if row == event and type(event.get('plan')) is int), None)
    return matched


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--reader', type=Path, required=True)
    p.add_argument('--db', type=Path, required=True)
    opts = p.parse_args()
    if not opts.reader.is_absolute() or not opts.db.is_absolute():
        p.error('provide absolute --reader and --db paths')
    raw = sys.stdin.buffer.read(8193)
    if len(raw) > 8192:
        raise ValueError('oversize payload')
    event = json.loads(raw)
    proc = subprocess.run([opts.reader, '--db', opts.db], stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=15, check=True)
    print(json.dumps(current(event, json.loads(proc.stdout))))


if __name__ == '__main__':
    try:
        main()
    except (ValueError, subprocess.SubprocessError, OSError):
        sys.exit('Cannot verify handoff against ledger; no action authorized')
