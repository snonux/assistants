#!/usr/bin/env bash
# Synthetic two-way replication with real runners and no upstream services.
# Requires rootless Podman, OpenSSL and a local development image.
set -euo pipefail
umask 077
dir=$(mktemp -d)
cd "$dir"
net="pair-$(openssl rand -hex 6)"
ASSISTANTS_PASSWORD=$(openssl rand -hex 18)
ASSISTANTS_VAULT_KEY=$(openssl rand -hex 32)
export ASSISTANTS_PASSWORD ASSISTANTS_VAULT_KEY
image=${1:-localhost/assistants:dev}
export PAIR_NAME=$net
cleanup() {
 for side in peer main;do
   podman pod rm -f "$net-$side" >/dev/null 2>&1 || true
   for v in home config run;do podman volume rm "$net-$side-$v" >/dev/null 2>&1 || true;done
 done
 podman network rm "$net" >/dev/null 2>&1 || true
 podman unshare rm -rf "$dir"
}
trap cleanup EXIT
podman network create --internal "$net"
openssl req -x509 -newkey ed25519 -nodes -days 1 -subj /CN=pair -keyout ca.key -out ca.pem
for side in peer main; do
 name=$net-$side
 mkdir "$side" "$side-journal"
 cp ca.pem "$side"
 openssl req -new -newkey ed25519 -nodes -subj "/CN=$side" -keyout "$side/key" -out req
 echo "subjectAltName=DNS:$side.test" > ext
 openssl x509 -req -in req -CA ca.pem -CAkey ca.key -CAcreateserial -days 1 -extfile ext -out "$side/cert"
 podman pod create --name "$name" --network "$net" -p 127.0.0.1::8080
 podman run -d --pod "$name" --name "$name-agent" --user 0:0 --cap-drop=ALL --cap-add=SETUID --cap-add=SETGID --security-opt no-new-privileges \
  --tmpfs /tmp:ro,mode=0555 --tmpfs /var/tmp:ro,mode=0555 --tmpfs /dev/shm:ro,mode=0555 \
  -v "$name-home:/home/agent" -v "$name-config:/config:ro" -v "$name-run:/run/assistants" "$image" tini -- assistants-runner
 role=(-e ASSISTANTS_SYNC_LISTEN=:9443 -e ASSISTANTS_SYNC_PEER_NAME=main.test)
 if [[ $side == main ]];then role=(-e "ASSISTANTS_SYNC_PEER=https://$net-peer:9443" -e ASSISTANTS_SYNC_PEER_NAME=peer.test);fi
 podman run -d --pod "$name" --name "$name-server" --user 1001 --group-add 1000 \
  -v "$name-home:/home/agent:ro" -v "$name-config:/config" -v "$name-run:/run/assistants" \
  -v "$dir/$side:/certs:Z,U,ro" -v "$dir/$side-journal:/journal:Z,U" \
  -e ASSISTANTS_PASSWORD -e ASSISTANTS_SYNC_FULL=1 -e ASSISTANTS_VAULT_KEY -e ASSISTANTS_JOURNAL_DIR=/journal -e ASSISTANTS_SYNC_CA=/certs/ca.pem \
  -e ASSISTANTS_SYNC_KEY=/certs/key -e ASSISTANTS_SYNC_CERT=/certs/cert "${role[@]}" "$image" assistantsd
 podman port "$name-server" 8080 > "$side.port"
done
python3 - <<'PY'
import json
import os
from pathlib import Path
import subprocess
import time
import urllib.request
import uuid


def api(side, path, body=None, method=None):
    origin = Path(side + '.port').read_text().strip()
    headers = {'Authorization': 'Bearer ' + os.environ['ASSISTANTS_PASSWORD'],
               'Content-Type': 'application/json'}
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(f'http://{origin}/api/{path}', data, headers, method=method)
    with urllib.request.urlopen(req, timeout=10) as response:
        return json.load(response)


def run():
    api('main', 'sync', {})
    status = api('main', 'sync')
    assert not status['deferred'], status
    return status['conflicts']


def ready(side):
    for _ in range(60):
        try:
            status = api(side, 'sync')
            if status['role'] == ('peer' if side == 'peer' else 'coordinator'):
                return status['origin']
        except OSError:
            pass
        time.sleep(.5)
    raise RuntimeError('server did not start')


def read(side):
    return api(side, memory)['files'][0]['content']


def write(side, value):
    api(side, memory, {'name': 'MEMORY.md', 'content': value}, 'PUT')


def exchange(side, answer, **prior):
    return api(side, chats + '/import', {
        'id': str(uuid.uuid4()), 'prompt': 'test', 'answer': answer,
        'model': 'example/test', 'sent': '2026-01-01T10:00:00Z',
        'finished': '2026-01-01T10:00:03Z', **prior,
    })


ready('peer')
origin = ready('main')
time.sleep(2)
login = api('main', 'vault', {'label': 'fixture', 'origins': ['https://example.test'],
                              'password': str(uuid.uuid4())})
bot = api('main', 'bots', {'name': 'Sample', 'web': True, 'browser': True,
                           'vault': [login['id']]})['id']
api('main', 'settings', {'editor_keys': 'vi'}, 'PUT')
memory = f'bots/{bot}/memory'
chats = f'bots/{bot}/chats'
write('main', 'base')
base = exchange('main', 'original')
assert not run()
assert read('peer') == 'base'
assert api('peer', 'vault')['entries'] == [login]
profile = api('peer', 'bots/' + bot)
assert profile['web'] and profile['browser'] and profile['vault'] == [login['id']]
assert api('peer', 'settings')['editor_keys'] == 'vi'
api('peer', 'settings', {'editor_keys': 'helix'}, 'PUT')
write('peer', 'updated')
assert not run()
assert read('main') == 'updated'
assert api('main', 'settings')['editor_keys'] == 'helix'
write('main', 'left')
write('peer', 'right')
path = 'sync/' + run()[0]['id']
for side in ('main', 'peer'):
    assert api(side, 'info')['sync_conflicts'] == 1
    assert api(side, 'sync')['conflict_count'] == 1
versions = api('main', path)
subprocess.run(['podman', 'restart', os.environ['PAIR_NAME'] + '-peer-server'], check=True)
ready('peer')
assert api('peer', 'info')['sync_conflicts'] == 1
assert versions['local_text'] == 'left' and versions['remote_text'] == 'right'
api('main', path, {'choose': 'edit', 'text': 'both'})
assert read('main') == read('peer') == 'both'
assert all(api(s, 'info')['sync_conflicts'] == 0 for s in ('main', 'peer'))
assert not run()

for side in ('main', 'peer'):
    exchange(side, side + ' answer', chat=base['chat'], base=base['revision'])
path = 'sync/' + run()[0]['id']
for side in ('main', 'peer'):
    assert api(side, 'info')['sync_conflicts'] == 1
    assert api(side, 'sync')['conflict_count'] == 1
versions = api('main', path)
assert 'main answer' in versions['local_text'] and 'peer answer' in versions['remote_text']
api('main', path, {'choose': 'edit', 'text': 'Reviewed both answers'})
assert not run()
for side in ('main', 'peer'):
    assert len(api(side, chats)['chats']) == 2

time.sleep(.2)
events = api('main', 'timeline')['events']
assert any(e['kind'] == 'memory.write' for e in events)
assert any(e['kind'] == 'settings.update' and e['origin'] != origin for e in events)
assert any(e['kind'] == 'vault.change' and e['origin'] == origin
           for e in api('peer', 'timeline')['events'])
assert all(e['recorded_at'] for e in events)
assert any(e['kind'] == 'sync.resolved' for e in events)
subprocess.run(['podman', 'restart', os.environ['PAIR_NAME'] + '-main-server'], check=True)
assert ready('main') == origin
time.sleep(2)
assert not run()
assert read('main') == read('peer') == 'both'
assert all(api(s, 'info')['sync_conflicts'] == 0 for s in ('main', 'peer'))
assert any(e['kind'] == 'sync.resolved' for e in api('main', 'timeline')['events'])


def service(action, side):
    name = os.environ['PAIR_NAME'] + '-' + side + '-server'
    subprocess.run(['podman', action, name], check=True)
    if action == 'start':
        ready(side)
        # Allow the initial background pass to finish before manual checks.
        time.sleep(2)


# A new conversation crosses an outage in each direction. Neither side has
# access to the other server's home or journal, even while it is stopped.
turn = exchange('main', 'before outage')
assert not run()
service('stop', 'main')
turn = exchange('peer', 'during outage', chat=turn['chat'], base=turn['revision'])
write('peer', 'offline memory')
service('start', 'main')
assert not run()
assert read('main') == 'offline memory'

service('stop', 'peer')
turn = exchange('main', 'after return', chat=turn['chat'], base=turn['revision'])
write('main', 'returned')
service('start', 'peer')
assert not run()
assert not run()
for side in ('main', 'peer'):
    history = api(side, chats + '/' + turn['chat'] + '/messages')['entries']
    assert len(history) == 6 and len({e['id'] for e in history}) == 6
    assert history[-1]['id'] == turn['revision']
    assert read(side) == 'returned'
# A peer requests exactly one run even after both restarts. There is no
# model in these pods, so check the scheduler's receipt and origin.
tasks = f'bots/{bot}/schedules'
task = api('peer', tasks, {'prompt': 'test', 'enabled': False,
                           'rule': {'kind': 'hours', 'hours': 1}})
assert not run()
path = tasks + '/' + task['id']
assert api('peer', path + '/run', {})['running']
assert api('peer', tasks)['schedules'][0]['running']
for _ in range(100):
    if api('main', path + '/runs')['runs']:
        break
    time.sleep(.2)
else:
    raise RuntimeError('coordinator did not record the manual run')
assert not run()
assert len(api('peer', path + '/runs')['runs']) == 1
assert not api('peer', tasks)['schedules'][0]['running']
starts = [e for e in api('main', 'timeline')['events'] if e['kind'] == 'schedule.start']
assert len(starts) == 1 and starts[0]['origin'] == origin
print('pair passed, including offline handoff, return and peer Run now')
PY
