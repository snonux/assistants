#!/usr/bin/env python3
"""Regenerates assets/screenshot.png from a running local pod.

    just run          # the local pod on :18480
    just screenshot

argv: base URL, app token, output PNG. It signs in with headless Chrome
(the DevTools client is e2e/devtools.py), creates three demo bots, has a
real conversation with one of them and captures the window in the dark
theme. The demo bots are deleted afterwards. Talks to a real model.
"""
import json
import os
import sys
import time

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', 'e2e'))
import devtools  # noqa: E402

BOTS = [
    {'name': 'Chef', 'accent': '#d9480f', 'persona': 'You are a friendly cook who knows nutrition. You answer briefly.'},
    {'name': 'Tutor', 'accent': '#0e9f8e', 'persona': 'You are a patient language tutor. You answer briefly.'},
    {'name': 'Ada', 'accent': '#4f6bed', 'web': True, 'persona': 'You are a curious research assistant. You answer briefly and name your sources.'},
]
WARMUP = [('Chef', 'Give me one idea for a quick dinner with lentils. One sentence.'),
          ('Tutor', 'How do I say "good morning" in Bulgarian? One line.')]
QUESTION = 'Search the web: when was the Go programming language first released, and who designed it? A short table please.'


def call(cdp, method, path, body=None):
    """A request from inside the page, with its session cookie."""
    return cdp.js('fetch(%s, {method: %s, headers: {"Content-Type": "application/json"}, body: %s})'
                  '.then(r => r.text()).then(t => t ? JSON.parse(t) : null)'
                  % (json.dumps(path), json.dumps(method), json.dumps(json.dumps(body)) if body is not None else 'undefined'))


def ask(cdp, base, bot, text, seconds=180):
    """Opens a new chat with the bot, sends text and waits for the answer."""
    cdp.call('Page.navigate', url='%s/#/b/%s/new' % (base, bot['id']))
    cdp.wait('!!document.querySelector(".welcome")', 'a new chat')
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type(text)
    cdp.enter()
    cdp.wait('document.querySelector(".composer .stop").classList.contains("hidden")'
             ' && document.querySelectorAll(".msg.assistant .md").length > 0 && !document.querySelector(".md.cursor")'
             ' && !document.querySelector(".msg.user.pending")', 'the answer', seconds)


def main():
    base, token, out = sys.argv[1].rstrip('/'), sys.argv[2], sys.argv[3]
    chrome = devtools.Chrome('about:blank', '--force-dark-mode', '--window-size=1280,800')
    cdp = chrome.cdp
    made = []
    try:
        cdp.call('Emulation.setEmulatedMedia', features=[{'name': 'prefers-color-scheme', 'value': 'dark'}])
        cdp.viewport(1280, 800)
        cdp.call('Page.navigate', url=base + '/')
        cdp.wait('!!document.querySelector(".login input[type=password]")', 'the login form')
        call(cdp, 'POST', '/api/login', {'token': token})
        for spec in BOTS:
            made.append(call(cdp, 'POST', '/api/bots', spec))
        by_name = {b['name']: b for b in made}
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".bot-row")', 'the bots')
        for name, text in WARMUP:
            ask(cdp, base, by_name[name], text)
        ask(cdp, base, by_name['Ada'], QUESTION)
        cdp.js('document.querySelector(".messages").scrollTop = 0')
        time.sleep(11)  # one refresh of the sidebar, so every row shows its last line
        with open(out, 'wb') as f:
            f.write(cdp.screenshot())
        print('wrote', out)
    finally:
        for bot in made:
            call(cdp, 'DELETE', '/api/bots/' + bot['id'])
        chrome.close()


if __name__ == '__main__':
    main()
