"""Check one trusted org-work Unix socket's tools and board response without printing board data."""
import argparse
import json
from pathlib import Path
import socket


EXPECTED = {
    'orchestrator': ['assign_implementer', 'board'],
    'reviewer': ['board', 'review'],
    'coder': ['board', 'claim', 'submit_patch'],
}


def probe(path, role):
    with socket.socket(socket.AF_UNIX) as sock:
        sock.settimeout(15)
        sock.connect(str(path))
        with sock.makefile('rwb') as stream:
            def send(**msg):
                stream.write(json.dumps(dict(jsonrpc='2.0', **msg)).encode() + b'\n')
                stream.flush()

            def call(seq, method, **params):
                send(id=seq, method=method, params=params)
                while True:
                    response = json.loads(stream.readline(16 << 20))
                    if response.get('id') == seq:
                        return response['result']
                    if 'method' not in response or 'id' in response:
                        raise ValueError('unexpected MCP response')

            call(1, 'initialize', protocolVersion='2025-06-18', capabilities={},
                 clientInfo=dict(name='probe', version='1'))
            send(method='notifications/initialized')
            listing = call(2, 'tools/list')
            tools = sorted(t['name'] for t in listing['tools'])
            if listing.get('nextCursor') or tools != EXPECTED[role]:
                raise ValueError('unexpected tool set for role')
            board = call(3, 'tools/call', name='board', arguments={})
            if board.get('isError') or 'plans' not in json.loads(board['content'][0]['text']):
                raise ValueError('board check failed')
            return tools


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--socket', type=Path, required=True)
    parser.add_argument('--role', choices=EXPECTED, required=True)
    opts = parser.parse_args()
    if not opts.socket.is_absolute():
        parser.error('provide an absolute --socket path')
    print(opts.role, ', '.join(probe(opts.socket, opts.role)))


if __name__ == '__main__':
    main()
