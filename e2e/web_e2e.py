#!/usr/bin/env python3
"""Checks the web UI in a real (headless) browser against a running pod.

    just run && just e2e-web

argv: base URL, password. It signs in, talks to a bot, and checks what
a unit test cannot: that the page loads without script errors under its
Content-Security-Policy, that a streamed answer is drawn, that markup in
a message stays text, and that the phone layout shows one pane at a
time, that /clear, the model-switch question and the Vi editor keys do
what they say. Needs google-chrome (or $CHROME). Talks to a real model.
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


def sign_in(cdp, base, password):
    cdp.call('Page.navigate', url=base + '/')
    cdp.wait('!!document.querySelector(".login input[type=password]")', 'the login form')
    cdp.js('document.querySelector(".login input[type=password]").focus()')
    check(cdp.js('document.querySelector(".login input[type=password]").placeholder') == 'Password'
          and 'token' not in cdp.js('document.querySelector(".login").innerText').lower(), 'the login form asks for the password')
    cdp.type('wrong-password-wrong-password')
    cdp.enter()
    cdp.wait('document.querySelector(".login .error").textContent.length > 0', 'the wrong-password message')
    # The text is the server's: it says "password", never "token".
    check('password' in cdp.js('document.querySelector(".login .error").textContent').lower(), 'a wrong password is refused with the server\'s message')
    cdp.js('document.querySelector(".login input[type=password]").value = ""')
    cdp.type(password)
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
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")) }')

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


def chat_id(cdp):
    """The id of the chat in the address, or '' on a draft."""
    return cdp.js('(/\\/c\\/([^\\/]+)/.exec(location.hash) || ["", ""])[1]')


def new_chat(cdp, bot):
    """Opens an empty draft with an empty composer."""
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".welcome") && location.hash.endsWith("/new")', 'a new chat')
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")) }')


def say(cdp, word):
    """Sends a message and waits for the answer that holds the word."""
    send(cdp, 'Reply with exactly: %s' % word)
    cdp.wait('[...document.querySelectorAll(".msg.assistant .md")].some(e => e.innerText.includes(%s))' % json.dumps(word),
             'the answer "%s"' % word, 120)
    settled(cdp)


def listed(bot, chat):
    """An expression: is the chat in the bot's list on the server?"""
    return ('fetch("/api/bots/%s/chats").then(r => r.json()).then(d => d.chats.some(c => c.id === %s))'
            % (bot['id'], json.dumps(chat)))


def clear_command(cdp, bot):
    new_chat(cdp, bot)
    say(cdp, 'hazelnut')
    old = chat_id(cdp)
    check(bool(old), 'the chat to clear has an address')
    cdp.wait(listed(bot, old), 'the chat in the list', 20)
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type('/cle')
    cdp.wait('!!document.querySelector(".suggest:not(.hidden) button")', 'slash command suggestions')
    check('/clear' in cdp.js('document.querySelector(".suggest").innerText'), '/ suggests /clear')
    cdp.type('ar ')  # with the space the popup is gone and Enter sends
    cdp.enter()
    cdp.wait('!document.querySelector(".msg.user .bubble") && !!document.querySelector(".welcome")', 'the cleared screen', 20)
    check(cdp.js('location.hash.endsWith("/new")') and cdp.js('document.querySelector(".composer textarea").value.trim()') == '',
          '/clear removes the messages and opens a new draft')
    undo = '[...document.querySelectorAll(".toast button")].find(b => b.textContent === "Undo")'
    cdp.wait('!!%s' % undo, 'the toast with Undo', 10)
    cdp.wait('%s.then(yes => !yes)' % listed(bot, old), 'the chat to leave the list', 20)
    check(True, '/clear moves the chat to the trash')
    cdp.js('%s.click()' % undo)
    cdp.wait(listed(bot, old), 'the chat back in the list', 20)
    cdp.wait('[...document.querySelectorAll(".chat-row")].length > 0', 'the chat back in the sidebar', 20)
    check(True, 'Undo restores the cleared chat')
    # The draft is usable: a message sent now makes a chat of its own.
    say(cdp, 'pecan')
    check(chat_id(cdp) not in ('', old), 'after /clear the next message starts a new chat')


def pick_model(cdp, model):
    cdp.js('{ const s = document.querySelector(".chat-head select"); s.value = %s; s.dispatchEvent(new Event("change")) }' % json.dumps(model))


def model_switch(cdp, bot):
    models = [m for m in api(cdp, 'GET', '/api/models')['models'] if m['available'] and not m['simulated']]
    first = next((m for m in models if m['id'] == bot['model']), None)
    other = next((m for m in models if m['id'] != bot['model']), None)
    if not first or not other:
        print('skip  the model switch needs two available models')
        return
    selected = 'document.querySelector(".chat-head select").value'
    # A draft just takes the model: there is nothing to continue or to leave.
    new_chat(cdp, bot)
    pick_model(cdp, other['id'])
    time.sleep(0.3)  # a dialog would be up by now
    check(not cdp.js('!!document.querySelector("dialog.choose")') and cdp.js(selected) == other['id'], 'a draft switches the model without asking')
    pick_model(cdp, first['id'])

    say(cdp, 'almond')
    old = chat_id(cdp)
    pick_model(cdp, other['id'])
    cdp.wait('!!document.querySelector("dialog.choose[open]")', 'the model-switch question')
    text = cdp.js('document.querySelector("dialog.choose").innerText')
    check('Continue this conversation' in text and 'Start fresh' in text, 'switching the model mid-chat asks: continue or start fresh')
    check(cdp.js(selected) == first['id'], 'the model is not switched before the answer')
    puts = 'performance.getEntriesByType("resource").filter(e => e.name.endsWith("/model")).length'
    before = cdp.js(puts)
    cdp.click('dialog.choose [data-choice=continue]')
    # Until the server has answered the switch: the reload below must not cut it off.
    cdp.wait('%s > %d && !document.querySelector("dialog.choose") && %s === %s' % (puts, before, selected, json.dumps(other['id'])),
             'the switched model', 60)
    check(chat_id(cdp) == old and 'almond' in answers(cdp), '"Continue" keeps the chat and its messages')
    # The server has it too: a reload reads the model from the stream's opening.
    cdp.call('Page.reload')
    cdp.wait('!!document.querySelector(".msg.assistant .md") && %s === %s' % (selected, json.dumps(other['id'])), 'the switched model after a reload', 30)
    check(True, '"Continue" switched the model of the chat')

    pick_model(cdp, first['id'])
    cdp.click('dialog.choose [data-choice=fresh]')
    cdp.wait('!!document.querySelector(".msg.note.divider")', 'the divider line')
    divider = cdp.js('document.querySelector(".msg.note.divider").innerText')
    check('not in the context' in divider and other['name'] in divider, 'the divider names the earlier model: %s' % divider)
    check('almond' in answers(cdp) and cdp.js('document.querySelector(".messages").lastElementChild.classList.contains("divider")'),
          '"Start fresh" keeps the earlier messages on screen, above the divider')
    check(cdp.js('location.hash.endsWith("/new")') and cdp.js(selected) == first['id'], '"Start fresh" opens a draft with the chosen model')
    say(cdp, 'cashew')
    fresh = chat_id(cdp)
    check(fresh not in ('', old), 'the fresh start is a different chat')
    order = cdp.js('[...document.querySelector(".messages").children].map(e => e.classList.contains("divider") ? "|" :'
                   ' e.innerText.includes("almond") ? "a" : e.innerText.includes("cashew") ? "c" : "").join("")')
    check('a' in order.split('|')[0] and 'c' in order.split('|')[-1] and 'c' not in order.split('|')[0],
          'the earlier conversation is above the divider, the new one below (%s)' % order)
    cdp.wait('%s.then(a => a && %s)' % (listed(bot, old), listed(bot, fresh)), 'both chats in the list', 20)
    check(True, 'the earlier chat stays in the chat list')
    cdp.call('Page.reload')
    cdp.wait('[...document.querySelectorAll(".msg.assistant .md")].some(e => e.innerText.includes("cashew"))', 'the new chat after a reload', 30)
    check(not cdp.js('!!document.querySelector(".msg.note.divider")') and 'almond' not in answers(cdp),
          'after a reload the new chat shows only its own messages')


def vi_keys(cdp, bot):
    mode = 'document.querySelector(".composer .modal-mode").dataset.mode'
    value = 'document.querySelector(".composer textarea").value'
    cdp.js('localStorage.setItem("assistants.editorKeys", "vi")')
    try:
        new_chat(cdp, bot)
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer .modal-mode:not(.hidden)")', 'the mode indicator of the Vi keys', 30)
        cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")); t.focus() }')
        cdp.type('hello world')
        cdp.key('Escape', vk=27)
        cdp.wait('%s === "normal"' % mode, 'normal mode after Esc')
        cdp.key('d')  # no text: in normal mode the key is a command
        cdp.key('d')
        cdp.wait('%s === ""' % value, 'the composer emptied by dd')
        check(True, 'Vi keys: Esc then dd empties the composer')
        cdp.key('i')
        cdp.wait('%s === "insert"' % mode, 'insert mode after i')
        cdp.type('again')
        check(cdp.js(value) == 'again', 'Vi keys: i types again')
        # A command of the client, sent from normal mode: Enter sends
        # there, and the composer is back in insert mode for the next one.
        cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = "/clear "; t.dispatchEvent(new Event("input")) }')
        cdp.key('Escape', vk=27)
        cdp.wait('%s === "normal"' % mode, 'normal mode before Enter')
        cdp.enter()
        cdp.wait('%s.trim() === "" && %s === "insert"' % (value, mode), 'the command taken in normal mode')
        check(cdp.js('location.hash.endsWith("/new") && !!document.querySelector(".welcome")'), 'Vi keys: /clear sent from normal mode leaves a clean draft')
    finally:
        cdp.js('localStorage.removeItem("assistants.editorKeys")')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer textarea")', 'the page with standard keys again', 30)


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
    base, password = sys.argv[1].rstrip('/'), sys.argv[2]
    chrome = devtools.Chrome()
    cdp = chrome.cdp
    cdp.base = base
    try:
        sign_in(cdp, base, password)
        bot = api(cdp, 'POST', '/api/bots', {'name': 'Webcheck %d' % (time.time() % 100000),
                                             'persona': 'You follow instructions exactly and answer in one short line.'})
        try:
            chat(cdp, bot)
            clear_command(cdp, bot)
            model_switch(cdp, bot)
            vi_keys(cdp, bot)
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
