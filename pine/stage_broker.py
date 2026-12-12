"""Print an illustrative broker config for implementers.json. Does not install or start anything."""
import argparse
import json
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('binary', 'db', 'sockets', 'roster'):
        parser.add_argument('--' + name, type=Path, required=True)
    opts = parser.parse_args()
    if any(not p.is_absolute() or '..' in p.parts for p in vars(opts).values()):
        parser.error('use absolute paths without traversal segments')

    # Only the shipped sample supplies identities. --roster names its intended
    # private destination, not an input from which to infer reviewer grants.
    demo = json.loads(Path(__file__).with_name('implementers.json').read_text())

    def endpoint(role, actor, model, **extra):
        return dict(socket=str(opts.sockets / actor / 'mcp.sock'), role=role,
                    actor=actor, provider=model.split('/')[0], model=model, **extra)

    endpoints = [endpoint('coder', actor, model) for actor, model in demo.items()]
    endpoints.extend([
        endpoint('reviewer', 'reviewer-gamma', 'demo-c/review'),
        endpoint('orchestrator', 'dispatch', 'demo-d/dispatch', roster=str(opts.roster)),
    ])
    print(json.dumps(dict(binary=str(opts.binary), database=str(opts.db), endpoints=endpoints), indent=2))


if __name__ == '__main__':
    main()
