package daemon

import (
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/llmproxy"
	"git.buetow.org/assistants/internal/replica"
)

func TestMailRequiresCurrentSkill(t *testing.T) {
	dir := t.TempDir()
	store, bot, profile := testToolBot(t, dir)
	profile(`{"model":"openrouter/model","skills":[]}`)
	manager, ticket := testChatTicket(t, dir, bot, store)
	srv := &api.Server{Bots: store, BotUsers: func() (bool, bool) { return false, true }}
	proxy := &llmproxy.Proxy{}
	newTools(srv, manager, proxy, "")
	check := func(id, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/tools/mail", strings.NewReader(body))
		r.Header.Set(ticketHeader, id)
		proxy.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("%d: %s", w.Code, w.Body)
		}
	}
	t.Setenv("ASSISTANTS_MAIL_CONFIG", "")
	check("", "{}", 401)
	check(ticket, "{}", 403)
	profile(`{"model":"openrouter/model","skills":["mail"]}`)
	check(ticket, "bad", 400)
	check(ticket, "{}", 503)
	t.Setenv("ASSISTANTS_MAIL_CONFIG", `{"password":"private"}`)
	check(ticket, `{"action":"count"}`, 502)
	profile(`{"model":"openrouter/model","skills":[]}`)
	check(ticket, "{}", 403)
}

func TestMailReadOnly(t *testing.T) {
	cmd := exec.Command("python3", "-I", "-c", strings.Split(mailReader, "if __name__")[0]+mailFixture)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

const mailFixture = `
class Fake:
    raw = b'Subject: Hi\r\nContent-Type: text/html\r\n\r\n<b>hello</b><script>hidden</script>'
    def list(self):
        return 'OK', [b'(\\HasNoChildren \\Inbox) "/" "INBOX"', b'() "/" "All Mail"']
    def select(self, folder, readonly):
        assert readonly and folder == '"INBOX"'
        return 'OK', [b'2']
    def response(self, key):
        assert key == 'UIDVALIDITY'
        return key, [b'17']
    def uid(self, command, *args):
        if command == 'SEARCH':
            assert 'UNSEEN' in args
            return 'OK', [b'4 7']
        assert command == 'FETCH' and args[0] == '7' and 'BODY.PEEK[' in args[1]
        return 'OK', [(b'', self.raw)]
c = Fake()
assert query(c,dict(action='folders')) == ['INBOX','All Mail']
assert query(c,dict(action='count',unread=True)) == {'count':2}
assert query(c,dict(action='search',limit=1,unread=True))[0]['id']=='17:7'
assert query(c,dict(action='read',id='17:7'))['body']=='hello'
for req in [dict(action='read',id='16:7'),dict(action='read',id='17:1:*'),
            dict(action='search',sender='x\r\nSTORE'),dict(action='delete'),
            dict(action='search',limit=25)]:
    try:
        query(c,dict(req,unread=True))
        raise AssertionError('unsafe request accepted')
    except ValueError:
        pass
def read(raw):
    c.raw = raw
    return query(c,dict(action='read',id='17:7'))['body']
# A label Python does not know, or knows but cannot decode with, must not
# hide the message. A known label still decides how the text is decoded.
for label in (b'utf8mb4', b'cp-850', b'x-unknown', b'base64', b'undefined', b''):
    got = read(b'Content-Type: text/plain; charset="'+label+b'"\r\n\r\ncaf\xc3\xa9 \xff')
    assert got == 'caf\u00e9 \ufffd', (label, got)
assert read(b'Content-Type: text/html; charset=x-unknown\r\n\r\n<b>caf\xc3\xa9</b>') == 'caf\u00e9'
assert read(b'Content-Type: text/plain; charset=iso-8859-1\r\n\r\ncaf\xe9') == 'caf\u00e9'
# Browsers accept a page that never closes its head. Only what is never
# shown (title, script, style) stays hidden, wherever it stands.
HTML = b'Content-Type: text/html\r\n\r\n'
for page, want in [
        (b'<html><head><meta charset=utf-8><body>The invoice is due.', 'The invoice is due.'),
        (b'<html><head><title>x</title><body><p>The invoice is due.</p>', 'The invoice is due.'),
        (b'<head><title>x</title><style>p{}</style></head><p>one<script>two</script></p><style>q{}</style>', 'one'),
        (b'<p>Fish & chips', 'Fish & chips'),
        (b'<p>shown</p><script>never closed & hidden', 'shown')]:
    got = read(HTML+page).strip()
    assert got == want, (page, got)
def alternative(plain, html):
    return read(b'Content-Type: multipart/alternative; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\n'
                +plain+b'\r\n--b\r\nContent-Type: text/html\r\n\r\n'+html+b'\r\n--b--\r\n').strip()
got = alternative(b' \r\n\t', b'<p>from html</p>')
assert got == 'from html', ('blank plain part', got)
assert alternative(b'from plain', b'<p>from html</p>') == 'from plain'
assert read(b'Content-Type: text/plain\r\n\r\n \r\n').strip() == ''
# IMAP folder names travel in modified UTF-7, quoted or as a literal. The
# bot sees the real name, and what folders returned can be opened.
class Folders(Fake):
    def list(self):
        return 'OK', [b'(\\HasNoChildren) "/" "Labels/B&APw-cher"',
                      b'(\\HasNoChildren) "/" "Folders/&BCEEPAQ1BEIEOgQ4-"',
                      b'(\\HasNoChildren) "/" "R&-D"',
                      b'(\\HasNoChildren) "/" "a\\"b\\\\c"',
                      b'(\\HasNoChildren) NIL Plain',
                      (b'(\\HasNoChildren) "/" {6}', b'x"y\\zw'), b'',
                      b'(\\Noselect) "/" "Labels"',
                      (b'(\\Noselect) "/" {3}', b'top'), b'',
                      b'() "/" "smile &2D3eAA-"',
                      b'() "/" "broken &AP"', None]
    def select(self, folder, readonly):
        assert readonly
        # imaplib sends arguments as ASCII and raises for anything else.
        self.selected = folder.encode('ascii')
        return 'OK', [b'2']
f = Folders()
names = query(f,dict(action='folders'))
want = ['Labels/B\u00fccher', 'Folders/\u0421\u043c\u0435\u0442\u043a\u0438', 'R&D', 'a"b\\c', 'Plain',
        'x"y\\zw', 'smile \U0001f600', 'broken &AP']
assert names == want, names
wire = [b'"Labels/B&APw-cher"', b'"Folders/&BCEEPAQ1BEIEOgQ4-"', b'"R&-D"', b'"a\\"b\\\\c"', b'"Plain"',
        b'"x\\"y\\\\zw"', b'"smile &2D3eAA-"']
for name, sent in zip(names, wire):
    query(f,dict(action='count',folder=name,unread=True))
    assert f.selected == sent, (name, f.selected)
for name in ['', 'x\r\nSTORE', '\u0421\n', 'x'*257, 7]:
    f.selected = None
    try:
        query(f,dict(action='count',folder=name,unread=True))
        raise AssertionError('unsafe folder accepted')
    except ValueError:
        assert f.selected is None
`

func TestCoordinatorMailRechecksProfileAndDraft(t *testing.T) {
	store, bot, profile := testToolBot(t, t.TempDir())
	handle := coordinatorMail(&api.Server{Bots: store})
	t.Setenv("ASSISTANTS_MAIL_CONFIG", "fixture")
	t.Setenv("ASSISTANTS_MAIL_SEND", "1")
	profile(`{"model":"openrouter/model","skills":[]}`)
	denied := func(skill, body string) {
		t.Helper()
		if msg, err := handle(t.Context(), bot, skill, []byte(body)); err != replica.ErrInvalid || msg != "" {
			t.Fatal("accepted", skill, err)
		}
	}
	denied("mail", `{"action":"count"}`)
	profile(`{"model":"openrouter/model","skills":["mail","mail-send"]}`)
	denied("mail-send", `{"to":"two@example.org,one@example.org","subject":"Hello","body":"Hi"}`)
	denied("mail", `null`)
	t.Setenv("ASSISTANTS_MAIL_SEND", "0")
	denied("mail-send", `{"to":"one@example.org","subject":"Hello","body":"Hi"}`)
}
