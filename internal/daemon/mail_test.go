package daemon

import (
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/llmproxy"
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
`
