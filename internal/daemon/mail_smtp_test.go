package daemon

import (
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

// Exercise the actual MIME builder against an in-memory SMTP sink. Even
// on a machine configured for Bridge this test cannot deliver email.
func TestApprovedMailEnvelope(t *testing.T) {
	s := httptest.NewTLSServer(nil)
	defer s.Close()
	cert := s.Certificate()
	cfg, _ := json.Marshal(map[string]string{"certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})), "host": "test.invalid", "user": "sender@example.org", "password": "fixture"})
	cmd := exec.Command("python3", "-I", "-c", strings.Split(mailSender, "if __name__")[0]+smtpSink)
	cmd.Stdin = strings.NewReader(string(cfg))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

const smtpSink = `
import email, email.policy
cfg = json.load(sys.stdin)
draft = dict(to='to@example.org', subject='Hello ✓ \U0001f468\u200d\U0001f469 '+'я'*150, body='First\t\n.second\n\tПривет \U0001f468\u200d\U0001f469')
received = []
class Sink:
    def __init__(self, host, port, timeout):
        assert host == 'test.invalid' and port == 1025
        self.sock = self
    def __enter__(self): return self
    def __exit__(self, *exc): pass
    def starttls(self, context):
        assert context.verify_mode == ssl.CERT_REQUIRED
        self.tls = True
    def getpeercert(self, binary):
        assert binary and self.tls
        return pin
    def login(self, user, password):
        assert self.tls and user == cfg['user'] and password == cfg['password']
        self.logged_in = True
    def send_message(self, message, from_addr, to_addrs):
        assert self.logged_in and from_addr == cfg['user'] and to_addrs == [draft['to']]
        received.append(email.message_from_bytes(message.as_bytes(), policy=email.policy.default))
smtplib.SMTP = Sink
pin = b'wrong'
try:
    submit(cfg, draft)
    raise AssertionError('wrong certificate accepted')
except ValueError:
    pass
pin = ssl.PEM_cert_to_DER_cert(cfg['certificate'])
submit(cfg,draft)
msg, = received
assert msg['To'] == draft['to'] and msg['From'] == cfg['user'] and not msg['Bcc'] and not msg['Cc']
assert msg['Subject'] == draft['subject'] and msg.get_content() == draft['body']+'\n'
`
