"""Private server helper. No raw IMAP commands or endpoints from the caller."""
import binascii
import email
import email.policy
import html.parser
import imaplib
import json
import re
import ssl
import sys


class Text(html.parser.HTMLParser):
    # Not head: HTML allows leaving out its closing tag, and then the
    # whole message would be hidden. These are what a head can show.
    HIDDEN = ('title', 'script', 'style')

    def __init__(self):
        super().__init__()
        self.parts = []
        self.hidden = False

    def handle_starttag(self, tag, attrs):
        if tag in self.HIDDEN:
            self.hidden = True

    def handle_endtag(self, tag):
        if tag in self.HIDDEN:
            self.hidden = False

    def handle_data(self, data):
        if not self.hidden:
            self.parts.append(data)


def quote(value):
    if not isinstance(value, str) or not re.fullmatch(r'[^\x00-\x1f\x7f]{1,256}', value):
        raise ValueError()
    return '"' + value.replace('\\', '\\\\').replace('"', '\\"') + '"'


def utf7(name):
    """Encode a folder name in the modified UTF-7 of IMAP (RFC 3501, 5.1.3)."""
    def run(match):
        coded = binascii.b2a_base64(match[0].encode('utf-16-be'), newline=False)
        return '&' + coded.decode('ascii').rstrip('=').replace('/', ',') + '-'
    return re.sub(r'[^\x20-\x7e]+', run, name.replace('&', '&-'))


def from_utf7(raw):
    def run(match):
        coded = match[1].replace(',', '/')
        if not coded:
            return '&'
        try:
            return binascii.a2b_base64(coded + '=' * (-len(coded) % 4)).decode('utf-16-be')
        except ValueError:
            # One damaged name must not hide the other folders.
            return match[0]
    return re.sub('&([A-Za-z0-9+,]*)-', run, raw.decode('utf-8', 'replace'))


def folder_name(row):
    """Return the name in one LIST reply, None if it cannot be opened."""
    # imaplib returns a name sent as a literal in a tuple, as it is. A
    # quoted name has escapes, which quote adds again.
    head, literal = row if isinstance(row, tuple) else (row or b'', None)
    match = re.fullmatch(rb'\(([^)]*)\) (?:NIL|"(?:[^"\\]|\\.)*") (.+)', head, re.DOTALL)
    if not match or b'\\Noselect' in match[1]:
        return None
    name = match[2] if literal is None else literal
    if literal is None and name.startswith(b'"'):
        name = re.sub(rb'\\(.)', rb'\1', name[1:-1])
    return from_utf7(name)


def ok(response):
    status, data = response
    if status != 'OK':
        raise ValueError()
    return data


def content(part):
    try:
        return part.get_content()
    except (LookupError, ValueError):
        # The sender names a charset Python does not know (utf8mb4) or
        # cannot decode with. Damaged letters are better than no message.
        return part.get_payload(decode=True).decode('utf-8', 'replace')


def html_text(source):
    parser = Text()
    parser.feed(source)
    # Without close the parser keeps back text it is unsure about, such as
    # the end of a page after an ampersand.
    parser.close()
    return ' '.join(parser.parts)


def body(message):
    # Some senders fill the plain part with white space only and put the
    # message into the HTML part.
    for kind in ('plain', 'html'):
        part = message.get_body(preferencelist=(kind,))
        if part is None:
            continue
        text = content(part)
        if kind == 'html':
            text = html_text(text)
        if text.strip():
            return text
    return ''


def fetch(conn, uid, validity, full):
    section = '' if full else 'HEADER.FIELDS (DATE FROM SUBJECT)'
    size = 131072 if full else 8192
    data = ok(conn.uid('FETCH', uid, f'(BODY.PEEK[{section}]<0.{size}>)'))
    raw = next(item[1] for item in data if isinstance(item, tuple))
    msg = email.message_from_bytes(raw, policy=email.policy.default)
    result = {key: str(msg.get(key, ''))[:240] for key in ('date', 'from', 'subject')}
    result['id'] = validity + ':' + uid
    if full:
        text = body(msg)
        result.update(body=text[:12000], truncated=len(raw) >= size or len(text) > 12000)
    return result


def query(conn, req):
    action = req['action']
    if action == 'folders':
        names = map(folder_name, ok(conn.list()))
        return [name for name in names if name is not None][:200]
    if action not in ('count', 'search', 'read'):
        raise ValueError()
    folder = utf7(quote(req.get('folder', 'INBOX')))
    ok(conn.select(folder, readonly=True))
    validity = conn.response('UIDVALIDITY')[1][0].decode('ascii')
    if action == 'read':
        epoch, uid = req['id'].split(':')
        if epoch != validity or not re.fullmatch('[1-9][0-9]{0,9}', uid):
            raise ValueError()
        return fetch(conn, uid, validity, True)
    limit = req.get('limit', 5)
    if type(limit) is not int or not 1 <= limit <= 20 or type(req.get('unread', False)) is not bool:
        raise ValueError()
    terms = ['UNSEEN' if req.get('unread') else 'ALL']
    for key, field in [('sender', 'FROM'), ('subject', 'SUBJECT')]:
        if key in req:
            terms.extend((field, quote(req[key]).encode('utf-8')))
    data = ok(conn.uid('SEARCH', 'CHARSET', 'UTF-8', *terms))
    ids = data[0].split()
    if action == 'count':
        return {'count': len(ids)}
    return [fetch(conn, uid.decode('ascii'), validity, False) for uid in reversed(ids[-limit:])]


def run(cfg, req):
    # Bridge uses a self-signed loopback certificate even across a cluster.
    # Trust only the configured certificate and compare the leaf before LOGIN.
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    ctx.check_hostname = False
    ctx.load_verify_locations(cadata=cfg['certificate'])
    with imaplib.IMAP4(cfg['host'], cfg.get('port', 1143), timeout=12) as conn:
        conn.starttls(ssl_context=ctx)
        if conn.sock.getpeercert(True) != ssl.PEM_cert_to_DER_cert(cfg['certificate']):
            raise ValueError()
        ok(conn.login(cfg['user'], cfg['password']))
        return query(conn, req)


if __name__ == '__main__':
    config, request = json.load(sys.stdin)
    print(json.dumps(run(json.loads(config), request), ensure_ascii=False))
