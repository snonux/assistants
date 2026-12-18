"""A minimal Chrome DevTools client for the browser checks and the screenshot.

Standard library only. Chrome is started headless on a free loopback
port with a throwaway profile, so two runs do not collide, and the
profile is removed afterwards.
"""
import base64
import json
import os
import shutil
import socket
import struct
import subprocess
import tempfile
import time
import urllib.request


def free_port():
    """A loopback TCP port nothing listens on right now."""
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]


class WebSocket:
    """A websocket client for text frames, as much as DevTools needs."""

    def __init__(self, host, port, path):
        self.sock = socket.create_connection((host, port), timeout=120)
        key = base64.b64encode(os.urandom(16)).decode()
        self.sock.sendall((
            'GET %s HTTP/1.1\r\nHost: %s:%d\r\nUpgrade: websocket\r\n'
            'Connection: Upgrade\r\nSec-WebSocket-Key: %s\r\n'
            'Sec-WebSocket-Version: 13\r\n\r\n' % (path, host, port, key)).encode())
        self.buf = bytearray()
        while b'\r\n\r\n' not in self.buf:
            self.buf += self._recv()
        head, _, rest = bytes(self.buf).partition(b'\r\n\r\n')
        if b' 101 ' not in head.split(b'\r\n')[0]:
            raise SystemExit('devtools: websocket upgrade refused: %r' % head[:80])
        self.buf = bytearray(rest)

    def _recv(self):
        data = self.sock.recv(65536)
        if not data:
            raise SystemExit('devtools: Chrome closed the connection')
        return data

    def _take(self, n):
        while len(self.buf) < n:
            self.buf += self._recv()
        out = bytes(self.buf[:n])
        del self.buf[:n]
        return out

    def send(self, text):
        data = text.encode()
        mask = os.urandom(4)
        head = bytearray([0x81])
        if len(data) < 126:
            head.append(0x80 | len(data))
        elif len(data) < 65536:
            head += bytes([0x80 | 126]) + struct.pack('>H', len(data))
        else:
            head += bytes([0x80 | 127]) + struct.pack('>Q', len(data))
        self.sock.sendall(bytes(head) + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))

    def read(self):
        """The next complete text message."""
        message = bytearray()
        while True:
            first, second = self._take(2)
            size = second & 0x7f
            if size == 126:
                size = struct.unpack('>H', self._take(2))[0]
            elif size == 127:
                size = struct.unpack('>Q', self._take(8))[0]
            payload = self._take(size)
            opcode = first & 0x0f
            if opcode in (0, 1, 2):
                message += payload
                if first & 0x80:
                    return message.decode('utf-8', 'replace')


class CDP:
    """One DevTools connection to a page: synchronous calls.

    Console errors and uncaught exceptions are collected in .errors; a
    JavaScript dialog is answered with .dialog_text (prompt) and accepted.
    """

    def __init__(self, port):
        self.port = port
        self.ws = WebSocket('127.0.0.1', port, self.page_path())
        self.next_id = 0
        self.errors = []
        self.dialog_text = ''
        for domain in ('Page', 'Runtime', 'Log'):
            self.call(domain + '.enable')

    def page_path(self):
        """Waits for Chrome's DevTools endpoint; returns the page's ws path."""
        for _ in range(75):
            try:
                tabs = json.load(urllib.request.urlopen('http://127.0.0.1:%d/json' % self.port))
                page = [t for t in tabs if t['type'] == 'page'][0]
                return page['webSocketDebuggerUrl'].split(str(self.port), 1)[1]
            except (OSError, IndexError, ValueError):
                time.sleep(0.2)
        raise SystemExit('devtools: Chrome DevTools did not come up')

    def call(self, method, **params):
        """Sends one command and returns its result."""
        self.next_id += 1
        mine = self.next_id
        self.ws.send(json.dumps({'id': mine, 'method': method, 'params': params}))
        while True:
            reply = json.loads(self.ws.read())
            if reply.get('id') == mine:
                if 'error' in reply:
                    raise SystemExit('devtools: %s: %s' % (method, reply['error']))
                return reply.get('result', {})
            self.event(reply)

    def event(self, msg):
        method, params = msg.get('method'), msg.get('params', {})
        if method == 'Page.javascriptDialogOpening':
            self.next_id += 1
            self.ws.send(json.dumps({'id': self.next_id, 'method': 'Page.handleJavaScriptDialog',
                                     'params': dict(accept=True, promptText=self.dialog_text)}))
        elif method == 'Runtime.exceptionThrown':
            details = params.get('exceptionDetails', {})
            self.errors.append(details.get('exception', {}).get('description') or details.get('text', 'exception'))
        elif method == 'Runtime.consoleAPICalled' and params.get('type') == 'error':
            self.errors.append(' '.join(str(a.get('value', a.get('description', ''))) for a in params.get('args', [])))
        elif method == 'Log.entryAdded' and params.get('entry', {}).get('level') == 'error':
            self.errors.append(params['entry'].get('text', '') + ' ' + params['entry'].get('url', ''))

    def js(self, expression):
        """Evaluates an expression (promises are awaited) and returns its value."""
        result = self.call('Runtime.evaluate', expression=expression, returnByValue=True, awaitPromise=True)
        if 'exceptionDetails' in result:
            raise SystemExit('devtools: %s\n  in: %s' % (result['exceptionDetails'].get('exception', {}).get('description'), expression[:200]))
        return result.get('result', {}).get('value')

    def wait(self, expression, what, seconds=60):
        """Polls until the expression is truthy; fails naming what was awaited."""
        end = time.time() + seconds
        while time.time() < end:
            value = self.js(expression)
            if value:
                return value
            time.sleep(0.25)
        raise SystemExit('FAIL: timed out waiting for %s\n  page text: %s' % (what, (self.js('document.body.innerText') or '')[:600]))

    def click(self, selector):
        self.wait('!!document.querySelector(%s)' % json.dumps(selector), selector, 20)
        self.js('document.querySelector(%s).click()' % json.dumps(selector))

    def type(self, text):
        """Types into the focused element."""
        self.call('Input.insertText', text=text)

    def key(self, key, code=None, vk=0, text=''):
        for kind in ('rawKeyDown', 'char', 'keyUp'):
            event = dict(type=kind, key=key, code=code or key, windowsVirtualKeyCode=vk)
            if kind == 'char':
                if not text:
                    continue
                event['text'] = text
            self.call('Input.dispatchKeyEvent', **event)

    def enter(self):
        self.key('Enter', vk=13, text='\r')

    def viewport(self, width, height, mobile=False):
        self.call('Emulation.setDeviceMetricsOverride', width=width, height=height,
                  deviceScaleFactor=2 if mobile else 1, mobile=mobile)

    def screenshot(self):
        """The page as PNG bytes."""
        return base64.b64decode(self.call('Page.captureScreenshot', format='png')['data'])


class Chrome:
    """A headless Chrome ($CHROME or google-chrome) and its DevTools client."""

    def __init__(self, url='about:blank', *flags):
        self.profile = tempfile.mkdtemp(prefix='assistants-chrome-')
        port = free_port()
        self.process = subprocess.Popen(
            [os.environ.get('CHROME', 'google-chrome'), '--headless=new',
             '--remote-debugging-port=%d' % port, '--user-data-dir=' + self.profile,
             '--hide-scrollbars', '--window-size=1280,860', *flags, url],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            self.cdp = CDP(port)
        except BaseException:
            self.close()
            raise

    def close(self):
        """Stops Chrome and removes its profile."""
        self.process.terminate()
        self.process.wait()
        shutil.rmtree(self.profile, ignore_errors=True)
