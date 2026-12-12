#!/usr/bin/env python3
"""One-shot stdio MCP client for org-work (Python 3.8+, standard library).

From this directory, with DB set to the intended ledger's path:
  python3 call.py --db "$DB" --role observer --actor observer list
  python3 call.py --db "$DB" --role observer --actor observer call board '{}'
  python3 call.py --db "$DB" --role coder --actor coder-a --provider demo-a list

Set --bin PATH to override bin/org-work at the repository root.
--timeout SECONDS bounds the handshake and operation together (default: 20).
Each run starts a fresh server. Results go to stdout; errors go to stderr
with nonzero status. Calls are not retried: a timeout does not undo a write.
"""
import argparse
import asyncio
import json
import math
import sys
from pathlib import Path


async def session(proc, opts):
    seq = 0

    async def send(message):
        message['jsonrpc'] = '2.0'
        proc.stdin.write(json.dumps(message, allow_nan=False).encode() + b'\n')
        await proc.stdin.drain()

    async def request(method, params):
        nonlocal seq
        seq += 1
        await send(dict(id=seq, method=method, params=params))
        while True:
            line = await proc.stdout.readline()
            if not line:
                raise ValueError(f'{method}: server closed stdout before replying')
            msg = json.loads(line)
            if not isinstance(msg, dict) or msg.get('jsonrpc') != '2.0':
                raise ValueError(f'{method}: invalid JSON-RPC message')
            if 'method' in msg and 'id' not in msg:  # server notification
                continue
            if msg.get('id') != seq or 'method' in msg:
                raise ValueError(f'{method}: unexpected JSON-RPC message')
            if 'error' in msg:
                raise ValueError(f"{method}: {json.dumps(msg['error'])}")
            if not isinstance(msg.get('result'), dict):
                raise ValueError(f'{method}: missing or invalid result')
            return msg['result']

    versions = ('2025-11-25', '2025-06-18', '2025-03-26', '2024-11-05')
    hello = await request('initialize', dict(protocolVersion=versions[0], capabilities={},
                                            clientInfo=dict(name='org-work-smoke', version='1')))
    if hello.get('protocolVersion') not in versions:
        raise ValueError(f"unsupported protocol version: {hello.get('protocolVersion')!r}")
    await send(dict(method='notifications/initialized'))
    if opts.command == 'list':
        tools, params = [], {}
        while True:
            page = await request('tools/list', params)
            tools.extend(page['tools'])
            if not page.get('nextCursor'):
                return {'tools': tools}, False
            params = {'cursor': page['nextCursor']}

    result = await request('tools/call', dict(name=opts.name, arguments=opts.args))
    if 'structuredContent' in result:
        value = result['structuredContent']
    else:
        parts = []
        for block in result['content']:
            value = block
            if block.get('type') == 'text':
                value = block['text']
                try:
                    value = json.loads(value)
                except json.JSONDecodeError:
                    pass
            parts.append(value)
        value = parts[0] if len(parts) == 1 else parts
    return value, result.get('isError', False)


async def run(opts):
    cmd = [opts.bin, '--db', opts.db, 'mcp', '--role', opts.role, '--actor', opts.actor]
    if opts.provider is not None:
        cmd.extend(['--provider', opts.provider])
    proc = await asyncio.create_subprocess_exec(*cmd, stdin=asyncio.subprocess.PIPE,
                                                stdout=asyncio.subprocess.PIPE, limit=16 << 20)
    try:
        result = await asyncio.wait_for(session(proc, opts), opts.timeout)
    finally:
        proc.stdin.close()  # MCP stdio shutdown starts with EOF; leave stderr inherited.
        async def finish():
            # Keep draining even after a timeout/oversized frame, so wait() cannot
            # deadlock on a full stdout pipe as the server exits.
            while await proc.stdout.read(65536):
                pass
            await proc.wait()

        finished = asyncio.create_task(finish())
        for stop in (proc.terminate, proc.kill):
            try:
                await asyncio.wait_for(asyncio.shield(finished), 1)
                break
            except asyncio.TimeoutError:
                try:
                    stop()
                except ProcessLookupError:
                    pass
        await finished
    if proc.returncode:
        raise ValueError(f'org-work exited with status {proc.returncode}')
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--bin', default=str(Path(__file__).resolve().parents[2] / 'bin/org-work'))
    for key in ('db', 'role', 'actor'):
        parser.add_argument('--' + key, required=True)
    parser.add_argument('--provider')
    parser.add_argument('--timeout', type=float, default=20)
    subs = parser.add_subparsers(dest='command', required=True)
    subs.add_parser('list')
    call = subs.add_parser('call')
    call.add_argument('name')
    call.add_argument('args', type=json.loads, nargs='?', default={})
    opts = parser.parse_args()
    if not all((opts.db.strip(), opts.role.strip(), opts.actor.strip())):
        parser.error('--db, --role and --actor must not be empty')
    if not math.isfinite(opts.timeout) or opts.timeout <= 0:
        parser.error('--timeout must be finite and positive')
    if opts.command == 'call' and not isinstance(opts.args, dict):
        parser.error('tool arguments must be a JSON object')
    try:
        value, failed = asyncio.run(run(opts))
        print(value if isinstance(value, str) else json.dumps(value, indent=2, ensure_ascii=False),
              file=sys.stderr if failed else sys.stdout)
        return int(bool(failed))
    except asyncio.TimeoutError:
        print('call.py: MCP operation timed out', file=sys.stderr)
    except (ValueError, OSError, KeyError, TypeError) as err:
        print(f'call.py: {err}', file=sys.stderr)
    return 1


if __name__ == '__main__':
    sys.exit(main())
