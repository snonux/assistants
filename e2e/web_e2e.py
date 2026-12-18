#!/usr/bin/env python3
"""Checks the web UI in a real (headless) browser against a running pod.

    just run && just e2e-web

argv: base URL, app token. It signs in, talks to a bot, and checks what
a unit test cannot: that the page loads without script errors under its
Content-Security-Policy, that a streamed answer is drawn, that markup in
a message stays text, and that the phone layout shows one pane at a
time. Needs google-chrome (or $CHROME). Talks to a real model.
"""
import json
import sys
import time

import devtools


def check(ok, what):
    print(('ok    ' if ok else 'FAIL  ') + what)
    if not ok:
        raise SystemExit(1)


def api(cdp, method, path, body=None):
    """A request from inside the page, with its session cookie."""
    return cdp.js('fetch(%s, {method: %s, headers: {"Content-Type": "application/json"}, body: %s})'
                  '.then(r => r.text()).then(t => t ? JSON.parse(t) : null)'
                  % (json.dumps(path), json.dumps(method), json.dumps(json.dumps(body)) if body is not None else 'undefined'))


def send(cdp, text):
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type(text)
    cdp.enter()


def answers(cdp):
    return cdp.js('[...document.querySelectorAll(".msg.assistant .md")].map(e => e.innerText).join("\\n---\\n")') or ''


def settled(cdp, seconds=120):
    """Waits until the bot has answered and nothing is in flight."""
    cdp.wait('document.querySelector(".composer .stop") && document.querySelector(".composer .stop").classList.contains("hidden")'
             ' && !document.querySelector(".msg.user.pending") && document.querySelectorAll(".msg.assistant .md").length > 0'
             ' && !document.querySelector(".md.cursor")', 'the answer to finish', seconds)


def sign_in(cdp, base, token):
    cdp.call('Page.navigate', url=base + '/')
    cdp.wait('!!document.querySelector(".login input[type=password]")', 'the login form')
    cdp.js('document.querySelector(".login input[type=password]").focus()')
    cdp.type('wrong-token-wrong-token')
    cdp.enter()
    cdp.wait('document.querySelector(".login .error").textContent.length > 0', 'the wrong-token message')
    check('not right' in cdp.js('document.querySelector(".login .error").textContent'), 'a wrong token is refused with a message')
    cdp.js('document.querySelector(".login input[type=password]").value = ""')
    cdp.type(token)
    cdp.enter()
    cdp.wait('!document.querySelector(".login") && !!document.querySelector(".bot-row")', 'the bot list after sign-in')
    check(True, 'sign-in shows the bots')
    cdp.errors.clear()  # the refused login logged a 401, as it should


def chat(cdp, bot):
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".welcome")', 'the empty chat')
    check(bot['name'] in cdp.js('document.querySelector(".welcome").innerText'), 'an empty chat greets with the bot name')
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type('/rem')
    cdp.wait('!!document.querySelector(".suggest:not(.hidden) button")', 'slash command suggestions')
    check('/remember' in cdp.js('document.querySelector(".suggest").innerText'), '/ suggests /remember')
    cdp.js('const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input"))')

    send(cdp, 'Reply with exactly: **walnut** and nothing else.')
    cdp.wait('!!document.querySelector(".msg.user .bubble")', 'my message in the chat', 10)
    settled(cdp)
    check('walnut' in answers(cdp), 'the streamed answer is shown')
    check(cdp.js('!!document.querySelector(".msg.assistant .md strong")'), 'Markdown is rendered (bold)')
    check('/c/' in cdp.js('location.hash'), 'the draft became a chat with its own address')
    cdp.wait('!!document.querySelector(".chat-row.current")', 'the chat in the sidebar', 20)

    # Markup in a message, mine or the model's, must stay text.
    send(cdp, 'Repeat this line exactly, as is, outside a code block: <img src=x onerror="window.pwned=1"> <b>bold</b>')
    settled(cdp)
    check(cdp.js('!window.pwned && !document.querySelector(".messages img[src=x]") && !document.querySelector(".messages b:not(.name)")'),
          'HTML in messages is not interpreted')

    # A reload draws the same conversation from the history.
    before = cdp.js('document.querySelectorAll(".msg").length')
    cdp.call('Page.reload')
    cdp.wait('document.querySelectorAll(".msg").length >= %d' % before, 'the conversation after a reload')
    check('walnut' in answers(cdp), 'a reload shows the same conversation')


def tools_and_stop(cdp, bot):
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".welcome")', 'a new chat')
    send(cdp, 'Run the bash command `sleep 20; echo done` and tell me its output.')
    cdp.wait('!!document.querySelector("details.tools")', 'the tool line', 60)
    check('Ran' in cdp.js('document.querySelector("details.tools").innerText') or 'command' in cdp.js('document.querySelector("details.tools").innerText'),
          'a tool call shows as one quiet line')
    check(cdp.js('!document.querySelector(".composer .stop").classList.contains("hidden")'), 'stop is offered while it answers')
    send(cdp, 'and then say pineapple')
    cdp.wait('!!document.querySelector(".msg.user.pending")', 'the queued bubble', 15)
    check('Queued' in cdp.js('document.querySelector(".msg.user.pending").innerText'), 'a message sent meanwhile shows as queued')
    cdp.click('.composer .stop')
    cdp.wait('document.querySelector(".composer .stop").classList.contains("hidden")', 'the run to stop', 30)
    check('pineapple' in cdp.js('document.querySelector(".composer textarea").value'), 'stop puts the queued text back in the composer')
    time.sleep(2)
    check(cdp.js('document.querySelector(".composer .stop").classList.contains("hidden")'), 'nothing runs on after stop')


def pages(cdp, bot):
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/memory' % bot['id'])
    cdp.wait('!!document.querySelector(".page .card")', 'the memory page')
    check('index' in cdp.js('document.querySelector(".page").innerText').lower(), 'the memory page shows the index')
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/edit' % bot['id'])
    cdp.wait('document.querySelectorAll(".page select").length >= 2', 'the bot editor')
    check(cdp.js('document.querySelector(".page input[type=text]").value') == bot['name'], 'the editor shows the bot')
    cdp.call('Page.navigate', url=cdp.base + '/#/library')
    cdp.wait('document.querySelectorAll(".page .card").length >= 3', 'skills and prompts')
    check('/remember' in cdp.js('document.querySelector(".page").innerText'), 'the library lists the prompts')


def phone(cdp, bot):
    cdp.viewport(390, 800, mobile=True)
    time.sleep(0.5)  # the new width reaches the page's media queries
    cdp.call('Page.navigate', url=cdp.base + '/#/')
    cdp.wait('!!document.querySelector(".bot-row")', 'the bot list on a phone')
    shown = 'getComputedStyle(document.querySelector("%s")).display !== "none"'
    check(cdp.js(shown % '.sidebar') and not cdp.js(shown % '.main'), 'a phone starts with the bot list alone')
    cdp.js('[...document.querySelectorAll(".bot-row")].find(r => r.innerText.includes(%s)).click()' % json.dumps(bot['name']))
    cdp.wait('!!document.querySelector(".composer textarea")', 'the chat on a phone')
    check(cdp.js(shown % '.main') and not cdp.js(shown % '.sidebar'), 'tapping a bot opens its chat alone')
    check(cdp.js('document.documentElement.scrollWidth <= innerWidth'), 'nothing is wider than the phone screen')


def main():
    base, token = sys.argv[1].rstrip('/'), sys.argv[2]
    chrome = devtools.Chrome()
    cdp = chrome.cdp
    cdp.base = base
    try:
        sign_in(cdp, base, token)
        bot = api(cdp, 'POST', '/api/bots', {'name': 'Webcheck %d' % (time.time() % 100000),
                                             'persona': 'You follow instructions exactly and answer in one short line.'})
        try:
            chat(cdp, bot)
            tools_and_stop(cdp, bot)
            pages(cdp, bot)
            phone(cdp, bot)
            # Taken before the bot is deleted: the page's next refresh of
            # that bot's chats answers 404, which the browser logs.
            errors = list(cdp.errors)
        finally:
            api(cdp, 'DELETE', '/api/bots/' + bot['id'])
        check(not errors, 'no script or console errors' + (': %s' % errors[:3] if errors else ''))
    finally:
        chrome.close()
    print('PASS')


if __name__ == '__main__':
    main()
