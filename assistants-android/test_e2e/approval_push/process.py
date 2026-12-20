"""Run on a disposable Android 34+ emulator with both debug APKs installed."""
import re
import subprocess
import sys
import time
import urllib.request
import xml.etree.ElementTree as ET

serial = sys.argv[1]
port = int(sys.argv[2])
app = 'org.buetow.assistants'
distributor = 'test.approval.distributor'
fixture = f'http://127.0.0.1:{port}'

def adb(*args, check=True):
    return subprocess.run(['adb', '-s', serial, *args], check=check,
                          text=True, stdout=subprocess.PIPE).stdout.strip()

def shell(*args):
    return adb('shell', *args)

def until(read, description, seconds=25):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        result = read()
        if result is not None and result is not False:
            return result
        time.sleep(.25)
    raise AssertionError(f'Did not see {description}')

def nodes():
    path = '/sdcard/approval-test.xml'
    dump = adb('shell', 'uiautomator', 'dump', path, check=False)
    if 'dumped to' not in dump:
        return []
    return list(ET.fromstring(shell('cat', path)).iter('node'))

def match(label):
    return next((n for n in nodes() if any(label in (value or '').splitlines() for value in (n.get('text'), n.get('content-desc')))), None)

def tap_node(node):
    rect = node.get('bounds')
    x1, y1, x2, y2 = map(int, re.findall(r'\d+', rect))
    shell('input', 'tap', str((x1+x2)//2), str((y1+y2)//2))

def tap(label):
    tap_node(until(lambda: match(label), label))

def wait_label(label):
    until(lambda: match(label), label)

def wait_record(seconds):
    try:
        with urllib.request.urlopen(f'{fixture}/test/record/{seconds}', timeout=2) as reply:
            return reply.read().decode()
    except urllib.error.HTTPError as error:
        if error.code == 409:
            return None
        raise

def push(record):
    shell('am', 'broadcast', '-n', distributor + '/.Distributor',
          '-a', distributor + '.PUSH', '--es', 'record', record)

def notification():
    dump = shell('dumpsys', 'notification')
    return any('NotificationRecord(' in line and f'pkg={app}' in line and
               'browser_approvals' in line for line in dump.splitlines())

assert serial.startswith('emulator-'), 'Use a disposable emulator'
adb('reverse', f'tcp:{port}', f'tcp:{port}')
shell('am', 'start', '-n', distributor + '/.Start')
shell('am', 'start', '-n', app + '/.MainActivity')
wait_label('Server')
tap_node(until(lambda: next((n for n in nodes() if n.get('class') == 'android.widget.EditText'), None),
               'the server address field'))
time.sleep(1)
shell('input', 'text', fixture)
shell('input', 'keyevent', 'KEYCODE_BACK')
tap('Save')
tap('Settings')
for _ in range(10):
    if match('Browser approval alerts') is not None:
        break
    _, height = map(int, re.findall(r'\d+', shell('wm', 'size'))[-2:])
    shell('input', 'swipe', '150', str(int(height*.78)), '150', str(int(height*.32)), '375')
tap('Browser approval alerts')
if match('Allow') is not None:
    tap('Allow')
tap('Approval test distributor')
wait_label('Push is registered on this device.')
print('Registered and sent public subscription to the test server.', flush=True)
shell('input', 'keyevent', 'KEYCODE_HOME')
until(lambda: shell('am', 'kill', app) == '' and not adb('shell', 'pidof', app, check=False), 'Assistants process death')
# A push record that was already stale must not alert even after a receiver wakes up.
push(until(lambda: wait_record(-10), 'an encrypted, expired packet'))
time.sleep(2)
assert not notification(), 'An expired approval appeared'
until(lambda: shell('am', 'kill', app) == '' and not adb('shell', 'pidof', app, check=False), 'Assistants process death')
push(until(lambda: wait_record(90), 'an encrypted, live packet'))
until(notification, 'a browser approval notification')
shell('cmd', 'statusbar', 'expand-notifications')
tap('Browser approval needed')
wait_label('Browser approvals')
wait_label('Send this form?')
print('Expired push ignored. Live encrypted push woke the dead process, posted a notification, and opened waiting approvals.')
