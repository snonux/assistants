"""Submit exactly one approved email from the configured Bridge account."""
from email.message import EmailMessage
from email.utils import formatdate, make_msgid
import json
import smtplib
import ssl
import sys


def submit(cfg, draft):
    message = EmailMessage()
    message['From'] = cfg['user']
    message['To'] = draft['to']
    message['Subject'] = draft['subject']
    message['Date'] = formatdate()
    message['Message-ID'] = make_msgid(domain=cfg['user'].split('@')[-1])
    message.set_content(draft['body'], cte='quoted-printable')
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    ctx.check_hostname = False
    ctx.load_verify_locations(cadata=cfg['certificate'])
    with smtplib.SMTP(cfg['host'], cfg.get('smtp_port', 1025), timeout=12) as client:
        client.starttls(context=ctx)
        if client.sock.getpeercert(True) != ssl.PEM_cert_to_DER_cert(cfg['certificate']):
            raise ValueError()
        client.login(cfg['user'], cfg['password'])
        client.send_message(message, from_addr=cfg['user'], to_addrs=[draft['to']])


if __name__ == '__main__':
    config, draft = json.load(sys.stdin)
    submit(json.loads(config), draft)
