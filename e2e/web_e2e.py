#!/usr/bin/env python3
"""Checks the web UI in a real (headless) browser against a running pod.

    just run && just e2e-web

argv: base URL, password. It signs in, talks to a bot, and checks what
a unit test cannot: that the page loads without script errors under its
Content-Security-Policy, that a streamed answer is drawn, that markup in
a message stays text, and that the phone layout shows one pane at a
time, that /clear, the model-switch question and the Vi editor keys do
what they say, that an answer names its model and its speed, that the
context size shows, that the editor keys and the hidden side panel
are settings of the server, not of this browser's storage, that a sent
message can be copied and asked again, that Undo after /clear reopens
the chat, that "?" lists the keyboard shortcuts and they work, and that
/thinking leaves its note, and what API level 3 brought: a scheduled task
made with the rule builder and run, the picture switch and the profile
picture dialog, the picture viewer, the offer of deep research and the
chip of a file the bot wrote, and what level 4 brought: a temporary chat
that is marked, stored nowhere in the browser, cleared and ended. Needs google-chrome (or $CHROME). Talks to a
real model. With E2E_PICTURES=1 it also generates two pictures (a few
cents, and two of the day's pictures).
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request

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
    answer_meta(cdp, bot, live=True)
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
    answer_meta(cdp, bot, live=False)


FOOT = '[...document.querySelectorAll(".msg.assistant")][0].querySelector(".msg-foot %s")'


def answer_meta(cdp, bot, live):
    """The first answer's foot: its model and speed; the head: the context size."""
    when = 'while it is live' if live else 'after a reload'
    models = api(cdp, 'GET', '/api/models')['models']
    name = next((m['name'] for m in models if m['id'] == bot['model']), bot['model'].split('/')[-1])
    cdp.wait('!!' + FOOT % '.msg-model', 'the model label of the answer', 20)
    label = cdp.js(FOOT % '.msg-model' + '.textContent')
    check(label == name, 'the answer names its model as the picker does, %s: %s' % (when, label))
    check(cdp.js('[...document.querySelectorAll(".msg.assistant")].every(m => m.querySelectorAll(".msg-foot .msg-model:not(.msg-speed)").length === 1)'),
          'one model label per answer, %s' % when)
    speed = cdp.js('(%s || {}).textContent || ""' % (FOOT % '.msg-speed'))
    check('tok/s' in speed, 'the answer shows its speed, %s: %s' % (when, speed))
    if live:  # the time to the first token is measured, not stored
        check('first token' in speed, 'a live answer shows the time to its first token')
    cdp.wait('document.querySelector(".chat-head .context-size").textContent.length > 0', 'the context size in the head', 20)
    size = cdp.js('document.querySelector(".chat-head .context-size").textContent')
    check(('%)' in size and ' / ' in size) or 'tokens' in size, 'the context size is shown, %s: %s' % (when, size))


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
    cdp.wait('location.hash.endsWith("/c/" + %s) && [...document.querySelectorAll(".msg.assistant .md")].some(e => e.innerText.includes("hazelnut"))'
             % json.dumps(old), 'the restored chat on screen again', 30)
    check(True, 'Undo reopens the cleared chat with its messages')
    # Cleared again and left so: the draft is usable, a message sent
    # now makes a chat of its own.
    send(cdp, '/clear ')
    cdp.wait('location.hash.endsWith("/new") && !!document.querySelector(".welcome")', 'the cleared screen again', 20)
    say(cdp, 'pecan')
    check(chat_id(cdp) not in ('', old), 'after /clear the next message starts a new chat')


def message_actions(cdp, bot):
    """A sent message has its buttons: ask it again, edit it, copy it."""
    new_chat(cdp, bot)
    say(cdp, 'chestnut')
    mine = '[...document.querySelectorAll(".msg.user")]'
    labels = cdp.js('[...%s[0].querySelectorAll(".msg-foot button")].map(b => b.getAttribute("aria-label")).join("|")' % mine)
    check(labels == 'Ask again|Edit|Copy message', 'a sent message offers to be asked again and copied: %s' % labels)
    cdp.js('{ %s[0].querySelector(".copy-message").click() }' % mine)
    # A headless browser may refuse the clipboard: either way it says so.
    cdp.wait('[...document.querySelectorAll(".toast")].some(t => t.textContent === "Copied" || t.textContent.startsWith("Copying"))',
             'the notice of the copy', 10)
    check(True, 'the copy button of a message of mine answers')
    before = cdp.js('document.querySelectorAll(".msg.assistant").length')
    cdp.js('{ %s[0].querySelector(".ask-again").click() }' % mine)
    cdp.wait('%s.length === 2 && !document.querySelector(".msg.user.pending")' % mine, 'the message sent again', 30)
    check(cdp.js('(b => b[0] === b[1])(%s.map(m => m.querySelector(".bubble").textContent))' % mine),
          '"Ask again" sends the same message as a new one')
    cdp.wait('document.querySelectorAll(".msg.assistant").length > %d' % before, 'the second answer', 120)
    settled(cdp)
    check(answers(cdp).count('chestnut') >= 2, '"Ask again" is answered again')


def press(cdp, target, **key):
    """A key press as the page's shortcuts hear it, on the element the expression names."""
    cdp.js('{ %s.dispatchEvent(new KeyboardEvent("keydown", Object.assign(%s, {bubbles: true, cancelable: true}))) }' % (target, json.dumps(key)))


def shortcuts(cdp, bot):
    """"?" lists the keys; each of them does what the list says."""
    new_chat(cdp, bot)
    say(cdp, 'filbert')
    old = chat_id(cdp)
    listing = 'document.querySelector("dialog.shortcuts[open]")'
    box = 'document.querySelector(".composer textarea")'
    # In a text box "?" is a character, not a command.
    cdp.js(box + '.focus()')
    press(cdp, box, key='?', shiftKey=True)
    check(not cdp.js('!!' + listing), '"?" typed in the message box opens nothing')
    cdp.js('{ document.activeElement.blur() }')
    press(cdp, 'document.body', key='?', shiftKey=True)
    cdp.wait('!!' + listing, 'the list of shortcuts', 5)
    text = cdp.js(listing + '.innerText')
    check(all(k in text for k in ('Ctrl+Shift+O', 'Ctrl+K', 'Ctrl+\\', 'Esc', 'sidebar', 'new chat', 'Search', 'Stop', 'message box')),
          '"?" lists the shortcuts: sidebar, new chat, search, stop, message box')
    press(cdp, listing, key='?', shiftKey=True)
    check(not cdp.js('!!document.querySelector("dialog.shortcuts")'), '"?" again closes the list')
    cdp.click('.shortcuts-link')
    check(cdp.js('!!' + listing), 'the sidebar has a link to the list')
    cdp.js('{ %s.close() }' % listing)

    cdp.js('{ document.activeElement.blur() }')
    press(cdp, 'document.body', key='/')
    check(cdp.js('document.activeElement === ' + box), '"/" goes to the message box')
    press(cdp, box, key='k', ctrlKey=True)
    check(cdp.js('document.activeElement === document.querySelector(".sidebar input[type=search]")'), 'Ctrl+K goes to the search of the chats')
    cdp.js('{ document.activeElement.blur() }')
    press(cdp, box, key='O', ctrlKey=True, shiftKey=True)
    cdp.wait('location.hash.endsWith("/new") && !!document.querySelector(".welcome")', 'the new chat of Ctrl+Shift+O', 10)
    check(chat_id(cdp) != old, 'Ctrl+Shift+O starts a new chat')


def thinking_level(cdp, bot):
    """/thinking completes its levels and leaves a quiet note; the head follows."""
    new_chat(cdp, bot)
    say(cdp, 'macadamia')
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type('/thinking l')
    cdp.wait('!!document.querySelector(".suggest:not(.hidden) button")', 'the levels of /thinking')
    check(cdp.js('document.querySelector(".suggest").innerText').split() == ['low'], '/thinking completes its levels')
    cdp.type('ow')  # the whole level: Enter sends it
    cdp.enter()
    cdp.wait('[...document.querySelectorAll(".msg.note")].some(n => n.innerText.trim() === "Thinking: low")', 'the note of /thinking', 30)
    check(True, '/thinking low shows the note "Thinking: low"')
    check(cdp.js('document.querySelector(".chat-head .thinking-select").value') == 'low', 'the thinking select in the head follows')
    # The select uses the route; its change comes back as a note too.
    cdp.js('{ const s = document.querySelector(".chat-head .thinking-select"); s.value = "medium"; s.dispatchEvent(new Event("change")) }')
    cdp.wait('[...document.querySelectorAll(".msg.note")].some(n => n.innerText.trim() === "Thinking: medium")', 'the note of the select', 30)
    check(True, 'the thinking select changes the level of the chat')
    # The chat's info carries its level: a reload shows it, not the bot's.
    cdp.call('Page.reload')
    cdp.wait('!!document.querySelector(".msg.assistant .md") && document.querySelector(".chat-head .thinking-select").value === "medium"',
             'the thinking level after a reload', 30)
    check(True, 'the thinking select is right after a reload')


def theme_choice(cdp, bot):
    """Light or dark by choice, kept on the server like the other settings."""
    new_chat(cdp, bot)
    bg = 'getComputedStyle(document.body).backgroundColor'
    pick = '{ const s = document.querySelector(".theme-select"); s.value = %s; s.dispatchEvent(new Event("change")) }'
    try:
        cdp.js(pick % '"dark"')
        check(cdp.js(bg) == 'rgb(20, 22, 28)' and cdp.js('document.documentElement.dataset.theme') == 'dark', 'the theme "Dark" is dark')
        server_setting(cdp, 'theme', 'dark')
        cdp.js('localStorage.clear()')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".theme-select") && document.querySelector(".theme-select").value === "dark"', 'the theme after the reload', 30)
        check(cdp.js(bg) == 'rgb(20, 22, 28)' and cdp.js('localStorage.getItem("assistants.theme")') == 'dark',
              'the theme survives a cleared localStorage and a reload')
        cdp.js(pick % '"light"')
        check(cdp.js(bg) == 'rgb(246, 247, 251)', 'the theme "Light" is light')
    finally:
        cdp.js(pick % '"system"')
        api(cdp, 'PUT', '/api/settings', {'theme': 'system'})
    check(not cdp.js('document.documentElement.hasAttribute("data-theme")'), '"System" leaves the choice to the system')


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
    # The setting is the server's; what the browser stores is a copy.
    api(cdp, 'PUT', '/api/settings', {'editor_keys': 'vi'})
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
        standard_keys(cdp)


def standard_keys(cdp):
    api(cdp, 'PUT', '/api/settings', {'editor_keys': 'standard'})
    cdp.js('localStorage.removeItem("assistants.editorKeys")')
    cdp.call('Page.reload')
    cdp.wait('!!document.querySelector(".composer textarea")', 'the page with standard keys again', 30)


def server_setting(cdp, name, value):
    cdp.wait('fetch("/api/settings").then(r => r.json()).then(s => s[%s] === %s)' % (json.dumps(name), json.dumps(value)),
             'the server to have %s = %s' % (name, value), 15)


def keys_setting(cdp, bot):
    """The choice in the sidebar is kept on the server: it survives an emptied browser."""
    new_chat(cdp, bot)
    try:
        cdp.js('{ const s = document.querySelector(".editor-keys-select"); s.value = "helix"; s.dispatchEvent(new Event("change")) }')
        server_setting(cdp, 'editor_keys', 'helix')
        check(True, 'choosing editor keys saves them on the server')
        cdp.js('localStorage.clear()')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer .modal-mode:not(.hidden)")', 'the mode indicator after the reload', 30)
        check(cdp.js('document.querySelector(".editor-keys-select").value') == 'helix'
              and cdp.js('localStorage.getItem("assistants.editorKeys")') == 'helix',
              'the editor keys survive a cleared localStorage and a reload')
    finally:
        standard_keys(cdp)


def sidebar_toggle(cdp, bot):
    """Hiding the side panel gives the chat the width, and stays hidden."""
    new_chat(cdp, bot)
    shown = 'getComputedStyle(document.querySelector(".sidebar")).display !== "none"'
    width = 'document.querySelector(".main").getBoundingClientRect().width'
    toggle = 'document.querySelector(".chat-head .side-toggle")'
    try:
        before = cdp.js(width)
        check(cdp.js(shown) and cdp.js(toggle + '.getAttribute("aria-label")') == 'Hide sidebar'
              and cdp.js(toggle + '.getAttribute("aria-expanded")') == 'true', 'the side panel shows, with a button to hide it')
        cdp.click('.chat-head .side-toggle')
        check(not cdp.js(shown) and cdp.js(width) > before, 'hiding the side panel gives the chat the width')
        check(cdp.js(toggle + '.getAttribute("aria-label")') == 'Show sidebar' and cdp.js(toggle + '.getAttribute("aria-expanded")') == 'false',
              'the button stays in reach and offers to show it')
        server_setting(cdp, 'sidebar_hidden', True)
        cdp.js('localStorage.clear()')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer textarea") && !!%s' % toggle, 'the chat after the reload', 30)
        check(not cdp.js(shown), 'the side panel is still hidden after a cleared localStorage and a reload')
        cdp.click('.chat-head .side-toggle')
        check(cdp.js(shown) and cdp.js(toggle + '.getAttribute("aria-label")') == 'Hide sidebar', 'the button shows the side panel again')
        cdp.js('{ window.dispatchEvent(new KeyboardEvent("keydown", {key: "\\\\", code: "Backslash", ctrlKey: true, bubbles: true, cancelable: true})) }')
        check(not cdp.js(shown), 'Ctrl+\\ hides the side panel')
        cdp.js('{ window.dispatchEvent(new KeyboardEvent("keydown", {key: "\\\\", code: "Backslash", ctrlKey: true, bubbles: true, cancelable: true})) }')
        check(cdp.js(shown), 'Ctrl+\\ shows it again')
        server_setting(cdp, 'sidebar_hidden', False)
    finally:
        api(cdp, 'PUT', '/api/settings', {'sidebar_hidden': False})


def tools_and_stop(cdp, bot):
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".welcome")', 'a new chat')
    send(cdp, 'Run the bash command `sleep 20; echo done` and tell me its output.')
    cdp.wait('!!document.querySelector("details.tools")', 'the tool line', 60)
    check('Ran' in cdp.js('document.querySelector("details.tools").innerText') or 'command' in cdp.js('document.querySelector("details.tools").innerText'),
          'a tool call shows as one quiet line')
    check(cdp.js('!document.querySelector(".composer .stop").classList.contains("hidden")'), 'stop is offered while it answers')
    send(cdp, 'and then say pineapple')
    # The bubble reads "Sending…" until the server's ack makes it "Queued".
    cdp.wait('(document.querySelector(".msg.user.pending")?.innerText || "").includes("Queued")', 'the queued bubble', 15)
    check('Queued' in cdp.js('document.querySelector(".msg.user.pending").innerText'), 'a message sent meanwhile shows as queued')
    cdp.click('.composer .stop')
    cdp.wait('document.querySelector(".composer .stop").classList.contains("hidden")', 'the run to stop', 30)
    check('pineapple' in cdp.js('document.querySelector(".composer textarea").value'), 'stop puts the queued text back in the composer')
    time.sleep(2)
    check(cdp.js('document.querySelector(".composer .stop").classList.contains("hidden")'), 'nothing runs on after stop')


def read_while_writing(cdp, bot):
    """A small step up during an answer must hold: the list may not be
    pulled back to the end from under the reader."""
    new_chat(cdp, bot)
    send(cdp, 'Write 150 numbered short sentences about tea, one per line. No preamble.')
    L = 'document.querySelector(".messages")'
    cdp.wait(f'{L}.scrollHeight > {L}.clientHeight * 2', 'an answer longer than the screen', 90)
    top = cdp.js(f'{{ const l = {L}; l.scrollTop -= 30; l.scrollTop }}')
    height = cdp.js(f'{L}.scrollHeight')
    cdp.wait(f'{L}.scrollHeight > {height} + 200', 'the answer to grow', 60)
    check(abs(cdp.js(f'{L}.scrollTop') - top) < 2, 'a small scroll up holds while the answer grows')
    check(cdp.js('!document.querySelector(".new-pill").classList.contains("hidden")'), 'the jump-to-newest pill shows')
    cdp.js('document.querySelector(".new-pill").click()')
    time.sleep(0.5)
    check(cdp.js(f'{{ const l = {L}; l.scrollHeight - l.scrollTop - l.clientHeight < 8 }}'), 'the pill returns to the end')
    cdp.js('document.querySelector(".composer .stop").click()')
    time.sleep(1)


def branch_share_svg(cdp, bot, base):
    """Level 2: edit and branch, export, a public share link, an SVG."""
    new_chat(cdp, bot)
    say(cdp, 'walnut')
    say(cdp, 'hazelnut')
    old = chat_id(cdp)
    cdp.js('{ document.querySelectorAll(".msg.user")[1].querySelector(".edit-message").click() }')
    cdp.wait('!!document.querySelector(".branch-line") && document.querySelector(".composer textarea").value.includes("hazelnut")',
             'the branch with the old text in the composer', 30)
    check(chat_id(cdp) != old, '"Edit" opens a new chat')
    check('Branched from' in cdp.js('document.querySelector(".branch-line").innerText'), 'the branch says where it came from')
    cdp.wait('document.querySelector(".messages").innerText.includes("walnut")', 'the history of the branch', 20)
    check(cdp.js('document.querySelectorAll(".msg.user").length') == 1, 'the branch has the history before the edited message')
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input", {bubbles: true})) }')
    send(cdp, 'Draw a small red circle as an SVG in an svg code block. Nothing else.')
    settled(cdp)
    cdp.wait('(i => i && i.naturalWidth > 0)(document.querySelector(".svg-figure img.svg-img"))', 'the SVG drawn as a picture', 30)
    check(cdp.js('document.querySelector(".svg-figure img.svg-img").src.startsWith("blob:")'), 'an SVG answer is shown as a picture, not as markup')
    check(cdp.js('document.querySelector(".messages svg circle") === null'), 'the SVG is not part of the page')
    viewer(cdp, '.svg-figure img.svg-img', 'picture.svg')
    md = cdp.js('fetch("/api/bots/" + /\\/b\\/([^\\/]+)/.exec(location.hash)[1] + "/chats/%s/export?format=md").then(r => r.text())' % chat_id(cdp))
    check('walnut' in str(md) and 'svg' in str(md), 'the chat exports as Markdown: %s' % str(md)[:200])
    cdp.js('{ document.querySelector(".chat-menu-button").click() }')
    cdp.wait('!!document.querySelector(".menu .share-chat")', 'the chat menu', 10)
    check(cdp.js('!!document.querySelector(".menu .export-md") && !!document.querySelector(".menu .print-chat")'), 'the menu offers export and print')
    cdp.js('{ document.querySelector(".menu .share-chat").click() }')
    cdp.wait('!!document.querySelector("dialog.share-dialog .share-create")', 'the share dialog', 10)
    cdp.js('{ document.querySelector("dialog.share-dialog .share-create").click() }')
    try:
        cdp.wait('(i => !!i && i.value.includes("/s/"))(document.querySelector(".share-link"))', 'the share link', 20)
    except SystemExit:
        print('share dialog:', cdp.js('JSON.stringify([document.querySelector("dialog.share-dialog")?.innerText, [...document.querySelectorAll(".toast")].map(t => t.textContent)])'))
        raise
    link = cdp.js('document.querySelector(".share-link").value')
    path = link[link.index('/s/'):]
    shared = cdp.js('fetch("%s/data.json", {credentials: "omit"}).then(r => r.json()).then(d => JSON.stringify(d))' % path)
    check('walnut' in shared and 'tool' not in json.loads(shared)['messages'][0], 'the link shows the messages without a login')
    sid = path.split('/')[2]
    # Level 3: the list of links says whose chat each is.
    cdp.js('{ document.querySelector("dialog.share-dialog")?.close() }')
    cdp.call('Page.navigate', url=cdp.base + '/#/shares')
    cdp.wait('!!document.querySelector(".share-card .share-card-bot")', 'the list of shared links', 20)
    check(bot['name'] in cdp.js('document.querySelector(".share-card .share-card-bot").textContent'), 'a shared link names its bot')
    api(cdp, 'DELETE', '/api/shares/' + sid)
    # From outside the page: a 404 fetched in it would count as a console error.
    try:
        urllib.request.urlopen(base + path + '/data.json', timeout=10)
        gone = False
    except urllib.error.HTTPError as e:
        gone = e.code == 404
    check(gone, 'a revoked link is gone')
    cdp.js('{ document.querySelector("dialog.share-dialog")?.close() }')


LIGHTBOX = 'document.querySelector("dialog.lightbox[open]")'


def viewer(cdp, selector, ending):
    """A click on a picture opens the viewer over the page; Esc closes it."""
    hash_before = cdp.js('location.hash')
    cdp.js('{ document.querySelector(%s).click() }' % json.dumps(selector))
    cdp.wait('(i => !!i && i.naturalWidth > 0)(document.querySelector("dialog.lightbox[open] img.lightbox-img"))', 'the picture viewer', 20)
    check(cdp.js('location.hash') == hash_before, 'a click on a picture opens the viewer, not another page')
    check(cdp.js('document.querySelector(".lightbox-download").title').endswith(ending), 'the viewer offers the download with its ending (%s)' % ending)
    cdp.key('Escape', vk=27)
    cdp.wait('!%s' % LIGHTBOX, 'the viewer to close with Esc', 10)
    cdp.js('{ document.querySelector(%s).click() }' % json.dumps(selector))
    cdp.wait('!!%s' % LIGHTBOX, 'the viewer again', 10)
    cdp.js('{ %s.click() }' % LIGHTBOX)
    cdp.wait('!%s' % LIGHTBOX, 'the viewer to close with a click', 10)


def fill(cdp, selector, value):
    """Sets a form control as a person would: its value, then the events."""
    cdp.js('{ const e = document.querySelector(%s); e.value = %s; e.dispatchEvent(new Event("input", {bubbles: true}));'
           ' e.dispatchEvent(new Event("change", {bubbles: true})) }' % (json.dumps(selector), json.dumps(value)))


def text_of(cdp, selector):
    return cdp.js('(document.querySelector(%s) || {}).textContent || ""' % json.dumps(selector))


def scheduled_tasks(cdp, bot):
    """Level 3: a task made with the rule builder, switched off, edited, run now and deleted."""
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/schedules' % bot['id'])
    cdp.wait('!!document.querySelector(".schedules-page .schedule-new")', 'the page of scheduled tasks')
    check(cdp.js('!!document.querySelector(".side-foot .schedules-link")'), 'the sidebar links to the tasks of all bots')
    zone = api(cdp, 'GET', '/api/info')['timezone']
    check(zone in text_of(cdp, '.schedule-zone'), 'the page names the time zone of the clock times: %s' % zone)
    cdp.click('.schedule-new')
    cdp.wait('!!document.querySelector(".schedule-editor .schedule-kind")', 'the task editor')
    # A rule the server refuses: its sentence is shown as it is.
    fill(cdp, '.schedule-prompt', 'Reply with exactly: pistachio')
    fill(cdp, '.schedule-kind', 'once')
    fill(cdp, '.schedule-at', '2020-01-01T10:00')
    cdp.click('.schedule-save')
    cdp.wait('document.querySelector(".schedule-error").textContent.length > 0', "the server's words about a time that is past", 20)
    check('past' in text_of(cdp, '.schedule-error'), "a refused rule shows the server's sentence: %s" % text_of(cdp, '.schedule-error'))
    cdp.errors.clear()  # the refused save logged a 400, as it should
    fill(cdp, '.schedule-title-input', 'Nut of the day')
    fill(cdp, '.schedule-kind', 'weekdays')
    check(cdp.js('!document.querySelector(".schedule-days").classList.contains("hidden") && document.querySelector(".schedule-at").classList.contains("hidden")'),
          'the rule builder shows the controls of the chosen kind')
    for day in ('tue', 'wed', 'thu'):
        cdp.click('.schedule-days [data-day=%s]' % day)
    fill(cdp, '.schedule-time', '18:05')
    cdp.click('.schedule-save')
    cdp.wait('!!document.querySelector(".schedule-card")', 'the new task in the list', 20)
    check(text_of(cdp, '.schedule-title') == 'Nut of the day' and text_of(cdp, '.schedule-summary') == 'Mon, Fri at 18:05',
          'the task shows its title and the rule in the server\'s words: %s' % text_of(cdp, '.schedule-summary'))
    check(zone in text_of(cdp, '.schedule-next'), 'the next run is shown with the time zone: %s' % text_of(cdp, '.schedule-next'))
    cdp.click('.schedule-enabled')
    cdp.wait('!document.querySelector(".schedule-next") && !document.querySelector(".schedule-enabled").checked', 'the task switched off', 20)
    check(api(cdp, 'GET', '/api/bots/%s/schedules' % bot['id'])['schedules'][0]['enabled'] is False, 'the switch turns the task off on the server')
    cdp.click('.schedule-edit')
    cdp.wait('!!document.querySelector(".schedule-editor .schedule-kind")', 'the editor of the task')
    check(cdp.js('document.querySelector(".schedule-kind").value') == 'weekdays' and cdp.js('document.querySelector(".schedule-time").value') == '18:05'
          and cdp.js('[...document.querySelectorAll(".schedule-days [aria-pressed=true]")].map(c => c.dataset.day).join()') == 'mon,fri',
          'the editor shows the stored rule')
    fill(cdp, '.schedule-kind', 'hours')
    fill(cdp, '.schedule-hours', '6')
    cdp.click('.schedule-save')
    cdp.wait('(document.querySelector(".schedule-summary") || {}).textContent === "Every 6 hours"', 'the edited rule', 20)
    scheduled_run(cdp, bot)
    cdp.call('Page.navigate', url=cdp.base + '/#/schedules')
    cdp.wait('[...document.querySelectorAll(".schedule-card .schedule-bot")].some(e => e.textContent === %s)' % json.dumps(bot['name']),
             'the tasks of all bots, with the bot named', 20)
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/schedules' % bot['id'])
    cdp.click('.schedule-delete')
    cdp.click('dialog.confirm button.danger')
    cdp.wait('!document.querySelector(".schedule-card") && !!document.querySelector(".schedules-empty")', 'the task to be deleted', 20)
    check(api(cdp, 'GET', '/api/bots/%s/schedules' % bot['id'])['schedules'] == [], 'Delete, after the question, removes the task')


def scheduled_run(cdp, bot):
    """"Run now" shows a spinner until the run is over, then the result and its chat."""
    cdp.click('.schedule-run')
    cdp.wait('!!document.querySelector(".schedule-run:disabled .spinner")', 'the spinner of a run in flight', 20)
    cdp.wait('!document.querySelector(".schedule-run .spinner") && !!document.querySelector(".schedule-last")', 'the run to end', 180)
    check('worked' in text_of(cdp, '.schedule-last'), 'the last run is shown with how it went: %s %s' % (text_of(cdp, '.schedule-last'), text_of(cdp, '.schedule-run-error')))
    cdp.click('.schedule-chat')
    cdp.wait('!!document.querySelector(".sched-line:not(.hidden) .sched-link")', 'the chat of the run, with its line', 30)
    check(text_of(cdp, '.sched-line') == 'From the scheduled task Nut of the day', 'a chat a task made says so: %s' % text_of(cdp, '.sched-line'))
    cdp.wait('[...document.querySelectorAll(".msg.assistant .md")].some(e => e.innerText.includes("pistachio"))', 'the answer of the run', 30)
    cdp.wait('!!document.querySelector(".chat-row.current .scheduled-mark")', 'the clock mark in the chat list', 30)
    cdp.click('.sched-line .sched-link')
    cdp.wait('!!document.querySelector(".schedules-page .schedule-card")', 'the page of tasks from the chat\'s line', 20)


def pictures(cdp, bot):
    """Level 3: the picture switch, the pictures in the usage line, a profile picture from a prompt."""
    on = api(cdp, 'GET', '/api/info')['images']['enabled']
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/edit' % bot['id'])
    cdp.wait('!!document.querySelector(".page .bot-images")', 'the picture switch in the bot editor')
    check(cdp.js('document.querySelector(".bot-images").disabled') == (not on) and 'pictures' in text_of(cdp, '.bot-images-hint'),
          'the switch can be moved only where the server makes pictures: %s' % text_of(cdp, '.bot-images-hint'))
    check(('pictures' in cdp.js('document.querySelector(".side-foot .budget").title')) == on, "the usage line counts the day's pictures where there are any")
    check(cdp.js('!!document.querySelector(".avatar-gen-open")') == on, 'a profile picture can be generated only where the server makes pictures')
    if not on:
        return
    cdp.click('.avatar-gen-open')
    cdp.wait('(t => !!t && t.value.length > 0)(document.querySelector("dialog.avatar-gen[open] .avatar-prompt"))', 'the suggested prompt', 20)
    check(bot['name'] in cdp.js('document.querySelector(".avatar-prompt").value'), 'the prompt is prefilled from the bot')
    if os.environ.get('E2E_PICTURES') == '1':
        cdp.click('.avatar-generate')
        cdp.wait('!!document.querySelector(".avatar-stage .spinner") || !!document.querySelector(".avatar-preview")', 'the spinner while the picture is made', 10)
        cdp.wait('(i => !!i && i.naturalWidth > 0)(document.querySelector(".avatar-preview")) || document.querySelector(".avatar-error").textContent.length > 0',
                 'the preview', 150)
        check(cdp.js('!!document.querySelector(".avatar-preview")'), 'a picture is generated and previewed: %s' % text_of(cdp, '.avatar-error'))
        check(text_of(cdp, '.avatar-generate') == 'Try again', 'the picture can be tried again')
        cdp.click('.avatar-use')
        cdp.wait('!document.querySelector("dialog.avatar-gen")', 'the dialog to close after "Use"', 30)
        check(api(cdp, 'GET', '/api/bots/' + bot['id'])['avatar_version'] > 0, '"Use" makes the preview the bot\'s picture')
    else:
        cdp.click('.avatar-cancel')
        cdp.wait('!document.querySelector("dialog.avatar-gen")', 'the dialog to close')
    cdp.click('.bot-images')
    cdp.js('{ [...document.querySelectorAll(".page button.primary")].find(b => b.textContent === "Save").click() }')
    cdp.wait('location.hash.includes("/c/") || location.hash.endsWith("/new")', 'the chat after saving', 20)
    check(api(cdp, 'GET', '/api/bots/' + bot['id'])['images'] is True, 'the switch gives the bot the picture tool')
    if os.environ.get('E2E_PICTURES') == '1':
        generated_picture(cdp, bot)


def generated_picture(cdp, bot):
    """A picture the bot made is shown under its tool line and opens in the viewer."""
    new_chat(cdp, bot)
    send(cdp, 'Use the generate_image tool to make a picture of a red bicycle. Then say done.')
    settled(cdp, 240)
    cdp.wait('(i => !!i && i.naturalWidth > 0)(document.querySelector(".tool-images .home-image img"))', 'the generated picture', 30)
    check('Made a picture' in cdp.js('document.querySelector(".tools .tool-row b").textContent'), 'the tool line says what was made')
    name = cdp.js('document.querySelector(".home-image-download").download')
    check(name.endswith(('.jpg', '.jpeg', '.png')), 'the download keeps the ending of the picture: %s' % name)
    viewer(cdp, '.home-image-open', name[name.rindex('.'):])


def deep_research_offer(cdp, bot):
    """Level 3: /deepresearch is offered, as a command and as a suggestion of the empty chat."""
    # It needs the web tools; the page learns of the change with a reload.
    api(cdp, 'PATCH', '/api/bots/' + bot['id'], {'web': True})
    cdp.call('Page.reload')
    cdp.wait('!!document.querySelector(".bot-row")', 'the page after a reload')
    new_chat(cdp, bot)
    cdp.wait('[...document.querySelectorAll(".welcome .chip")].some(c => c.textContent === "Research a topic in depth")', 'the suggestion of deep research', 20)
    cdp.js('{ [...document.querySelectorAll(".welcome .chip")].find(c => c.textContent === "Research a topic in depth").click() }')
    check(cdp.js('document.querySelector(".composer textarea").value') == '/deepresearch ', 'the suggestion puts /deepresearch into the message box')
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")); t.focus() }')
    cdp.type('/deep')
    cdp.wait('!!document.querySelector(".suggest:not(.hidden) button")', 'slash command suggestions')
    check('/deepresearch' in cdp.js('document.querySelector(".suggest").innerText'), '/ suggests /deepresearch')
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")) }')


def written_file(cdp, bot):
    """Level 3: a file the bot wrote is a chip under its answer and opens in the file viewer."""
    new_chat(cdp, bot)
    send(cdp, 'Use the write tool to write the file notes/todo.md with the content "# Walnut list" and nothing else. Then say done.')
    settled(cdp, 180)
    cdp.wait('!!document.querySelector(".msg.assistant .chip.file")', 'the chip of the written file', 20)
    check(text_of(cdp, '.msg.assistant .chip.file') == 'todo.md', 'a written file is a chip under the answer')
    check(cdp.js('document.querySelectorAll(".msg.assistant .chip.file").length') == 1, 'one chip per file')
    cdp.click('.msg.assistant .chip.file')
    # md.ts draws a "#" line as a heading, one level down, as in an answer.
    cdp.wait('!!document.querySelector(".file-content .file-md h2")', 'the file in the viewer, as rendered Markdown', 20)
    check(text_of(cdp, '.file-md h2') == 'Walnut list' and text_of(cdp, '.file-name') == 'todo.md', 'the viewer shows the file')
    check(cdp.js('!!document.querySelector(".file-download")'), 'the viewer offers the download')
    cdp.click('.file-back')
    cdp.wait('!!document.querySelector(".file-list")', 'the list of files', 20)


TEMP_BANNER = 'document.querySelector(".temp-banner:not(.hidden)")'
TEMP_LINE = 'Temporary chat · Not saved on this server. Still sent to the model provider.'


def stored(needle):
    """An expression: does this browser's storage hold the text, as a key or a value?"""
    return ('Object.entries(localStorage).concat(Object.entries(sessionStorage)).some(([k, v]) => (k + "\\n" + v).includes(%s))'
            % json.dumps(needle))


def forgive_404(cdp, since):
    """Drops the browser's log lines of answers this check asked for: a temporary chat that ended answers 404."""
    cdp.errors[since:] = [e for e in cdp.errors[since:] if '404' not in e]


def temporary_opened(cdp, before=''):
    """Waits for a temporary chat other than `before` on screen; returns its id."""
    cdp.wait('!!%s && /\\/c\\/[^\\/]+$/.test(location.hash) && !location.hash.endsWith("/c/" + %s) && !!document.querySelector(".welcome")'
             % (TEMP_BANNER, json.dumps(before)), 'a new temporary chat', 20)
    return chat_id(cdp)


def temporary_chat(cdp, bot):
    """Level 4: a temporary chat is made at once, marked, kept nowhere in this browser, and ends."""
    new_chat(cdp, bot)
    first = temporary_made(cdp, bot)
    temporary_talk(cdp, bot, first)
    second = temporary_cleared(cdp, bot, first)
    temporary_ended(cdp, bot, second)
    temporary_list(cdp, bot)


def temp_rows(cdp):
    """The ids of the rows in the dialog of the open temporary chats."""
    return cdp.js('[...document.querySelectorAll("dialog.temp-list-dialog[open] .temp-row")].map(r => r.dataset.chat).join()')


def open_temp_ids(cdp):
    """The ids of the temporary chats that are open on the server."""
    return [c['id'] for c in api(cdp, 'GET', '/api/temporary')['chats']]


def temporary_list(cdp, bot):
    """The open temporary chats are listed and ended together; one that has ended says so after a reload."""
    dialog = 'document.querySelector("dialog.temp-list-dialog[open]")'
    try:
        api(cdp, 'DELETE', '/api/temporary')  # what the checks before left open
        made = [api(cdp, 'POST', '/api/bots/%s/chats' % bot['id'], {'temporary': True})['id'] for _ in range(2)]
        info = api(cdp, 'GET', '/api/temporary')
        check(sorted(c['id'] for c in info['chats']) == sorted(made) and info['limit'] >= 2
              and all(c['bot_name'] == bot['name'] and c['name'] == 'Temporary chat' for c in info['chats']),
              'the server lists the open temporary chats, by bot and without a title from the conversation')
        # The page hears of them when it loads, and its menu offers the list.
        cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".chat-menu-button")', 'the chat view after a reload', 30)
        temporary_menu(cdp, True)
        cdp.click('.menu .temp-list')
        cdp.wait('!!%s && %s.querySelectorAll(".temp-row").length === 2' % (dialog, dialog), 'the dialog of the open temporary chats', 10)
        check(sorted(temp_rows(cdp).split(',')) == sorted(made), 'the dialog lists them')
        check(cdp.js('[...%s.querySelectorAll(".temp-row")].every(r => r.querySelector(".name").textContent === %s'
                     ' && /^ends in (59|60) min$/.test(r.querySelector(".temp-row-ends").textContent)'
                     ' && !!r.querySelector(".temp-row-open") && !!r.querySelector(".temp-row-end"))' % (dialog, json.dumps(bot['name']))),
              'each row names the bot and when it ends, with "Open" and "End"')
        # One row's "End" ends that chat only.
        cdp.click('dialog.temp-list-dialog .temp-row[data-chat="%s"] .temp-row-end' % made[0])
        cdp.wait('%s.querySelectorAll(".temp-row").length === 1' % dialog, 'the list after one was ended', 10)
        check(open_temp_ids(cdp) == [made[1]], '"End" on a row ends that chat on the server')
        # "Open" shows the chat: the server serves it by its id while it lives.
        cdp.click('dialog.temp-list-dialog .temp-row-open')
        cdp.wait('!%s && location.hash.endsWith("/c/" + %s) && !!%s' % (dialog, json.dumps(made[1]), TEMP_BANNER), 'the chat opened from the list', 20)
        check(not cdp.js(stored(made[1])), 'the list leaves nothing in the browser\'s storage')
        temporary_end_all(cdp, bot, made[1])
        temporary_reloaded_ended(cdp, bot, made[1])
    finally:
        api(cdp, 'DELETE', '/api/temporary')  # the limit is free for whatever runs next


def temporary_menu(cdp, offered):
    """Opens the chat menu until it does (or does not) offer the list of the open temporary chats.

    The menu draws what the page last heard from the server and asks again as it opens: a second look is the fresh one."""
    want = '!!document.querySelector(".menu .temp-list")' if offered else '!document.querySelector(".menu .temp-list")'
    for attempt in range(5):
        if cdp.js('!document.querySelector(".menu")'):
            cdp.click('.chat-menu-button')
        cdp.wait('!!document.querySelector(".menu .print-chat")', 'the chat menu', 5)
        if cdp.js(want):
            break
        cdp.click('.chat-menu-button')  # closed; asked again on the next opening
        time.sleep(1)
    check(cdp.js(want), 'the chat menu %s "Temporary chats…"' % ('offers' if offered else 'no longer offers'))
    if not offered:
        cdp.click('.chat-menu-button')


def temporary_end_all(cdp, bot, chat):
    """"End all" from the dialog ends every open one; the open chat's view shows its end."""
    dialog = 'document.querySelector("dialog.temp-list-dialog[open]")'
    ended = 'document.querySelector(".temp-ended:not(.hidden)")'
    api(cdp, 'POST', '/api/bots/%s/chats' % bot['id'], {'temporary': True})  # a second one, known to no page
    temporary_menu(cdp, True)
    cdp.click('.menu .temp-list')
    cdp.wait('!!%s && %s.querySelectorAll(".temp-row").length === 2' % (dialog, dialog), 'the dialog with both', 10)
    cdp.click('dialog.temp-list-dialog .temp-end-all')
    cdp.wait('!!%s.querySelector(".temp-list-empty")' % dialog, 'the empty list after "End all"', 20)
    check(open_temp_ids(cdp) == [], '"End all" ends every temporary chat on the server')
    check(cdp.js('%s.querySelector(".temp-end-all").disabled' % dialog), 'with none open there is nothing to end')
    cdp.click('dialog.temp-list-dialog .temp-list-close')
    cdp.wait('!%s && !!%s' % (dialog, ended), 'the open chat shown as ended', 20)
    check(chat_id(cdp) == chat and 'This temporary chat has ended.' in cdp.js(ended + '.innerText'), 'the chat that was open says that it has ended')
    temporary_menu(cdp, False)


def temporary_reloaded_ended(cdp, bot, chat):
    """A reload on the address of an ended temporary chat shows the end, not "This chat no longer exists"."""
    ended = 'document.querySelector(".temp-ended:not(.hidden)")'
    since = len(cdp.errors)
    answer = cdp.js('fetch("/api/bots/%s/chats/%s").then(r => r.json())' % (bot['id'], chat))
    check(answer.get('code') == 'temporary_ended', 'the server answers 404 temporary_ended for it')
    cdp.call('Page.reload')
    cdp.wait('!!%s' % ended, 'the ended state after a reload', 30)
    check('This temporary chat has ended.' in cdp.js(ended + '.innerText')
          and cdp.js('document.querySelector(".composer").classList.contains("hidden") && !!document.querySelector(".temp-again")')
          and cdp.js('![...document.querySelectorAll(".toast")].some(t => t.textContent.includes("no longer exists"))')
          and chat_id(cdp) == chat,
          'a reload on an ended temporary chat shows the ended state, not "This chat no longer exists"')
    # The refused stream and the question that followed it are 404s the browser logs.
    cdp.errors[since:] = [e for e in cdp.errors[since:] if '404' not in e and 'WebSocket' not in e]
    cdp.click('.temp-back')
    cdp.wait('!%s' % ended, 'back to the chats', 10)


def temporary_made(cdp, bot):
    """The sidebar's button makes one on the server; the line, the mark and the expiry show."""
    check(cdp.js('document.querySelector(".side-title .new-temp").getAttribute("aria-label")') == 'New temporary chat'
          and not cdp.js('document.querySelector(".side-title .new-temp").hasAttribute("aria-disabled")'),
          'the sidebar offers "New temporary chat"')
    cdp.click('.side-title .new-temp')
    chat = temporary_opened(cdp)
    check(text_of(cdp, '.temp-banner .temp-text') == TEMP_LINE, 'a temporary chat says what it is for as long as it is open')
    cdp.wait('/^Ends after (59|60) min without activity$/.test(document.querySelector(".temp-expires").textContent)', 'when it ends', 10)
    check(cdp.js('!!document.querySelector(".main-inner.temporary .chat-head") && !!document.querySelector(".temp-banner svg")'
                 ' && getComputedStyle(document.querySelector(".chat-head")).borderBottomStyle === "dashed"'),
          'the chat view is marked: a dashed head and an icon')
    info = api(cdp, 'GET', '/api/bots/%s/chats/%s' % (bot['id'], chat))
    check(info.get('temporary') is True and bool(info.get('expires')), 'it was made on the server at once, not as a draft of the page')
    check(not cdp.js(listed(bot, chat)) and cdp.js('!document.querySelector(".chat-row.current")'), 'it is in no list of chats')
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type('pistachio draft')
    check(not cdp.js(stored(chat)) and not cdp.js(stored('pistachio draft')), 'neither its id nor its draft text is in the browser\'s storage')
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")) }')
    # A file goes up for this chat (?chat=), so the server keeps it with the chat.
    cdp.js('{ const d = new DataTransfer(); d.items.add(new File(["a note"], "note.txt", {type: "text/plain"}));'
           ' const i = document.querySelector(".composer input[type=file]"); i.files = d.files; i.dispatchEvent(new Event("change")) }')
    cdp.wait('!!document.querySelector(".tray .file-chip") && !document.querySelector(".tray .spinner")', 'the upload', 20)
    check(cdp.js('!document.querySelector(".tray .file-chip.bad")')
          and cdp.js('performance.getEntriesByType("resource").some(e => e.name.endsWith("/api/uploads?chat=" + %s))' % json.dumps(chat)),
          'a file for it is uploaded with ?chat=<id>')
    cdp.js('{ document.querySelector(".tray .file-chip button:last-child").click() }')
    return chat


def temporary_talk(cdp, bot, chat):
    """It answers like any chat; share and branch are not offered, export is; a reload shows it again."""
    say(cdp, 'pistachio')
    say(cdp, 'cashew')
    check(chat_id(cdp) == chat, 'the conversation stays in the temporary chat')
    check(cdp.js('!document.querySelector(".share-answer") && !document.querySelector(".edit-message")'), 'no share and no edit-and-branch in it')
    check(cdp.js('[...document.querySelectorAll(".msg.user")].map(m => !!m.querySelector(".ask-again")).join()') == 'false,true',
          'only the last question can be asked again')
    cdp.click('.chat-menu-button')
    cdp.wait('!!document.querySelector(".menu .print-chat")', 'the chat menu', 5)
    check(cdp.js('!!document.querySelector(".menu .export-md") && !document.querySelector(".menu .share-chat")'
                 ' && !!document.querySelector(".menu .new-temp-chat")'), 'its menu exports and prints, and does not share')
    cdp.click('.chat-menu-button')
    cdp.call('Page.reload')
    cdp.wait('!!%s && document.querySelectorAll(".msg.assistant .md").length >= 2' % TEMP_BANNER, 'the temporary chat after a reload', 30)
    check('pistachio' in answers(cdp) and not cdp.js(stored(chat)) and not cdp.js(listed(bot, chat)),
          'a reload shows it again from its address, and still nothing of it is stored or listed')
    check(cdp.js('!document.title.startsWith("(")'), 'it is not counted as unread in the title')


def temporary_cleared(cdp, bot, old):
    """/clear ends it and opens a new temporary chat, without an undo; so does the key."""
    send(cdp, '/clear ')
    second = temporary_opened(cdp, old)
    check(cdp.js('![...document.querySelectorAll(".toast button")].some(b => b.textContent === "Undo")'), '/clear in it offers no undo')
    since = len(cdp.errors)
    gone = cdp.js('fetch("/api/bots/%s/chats/%s").then(r => r.status)' % (bot['id'], old))
    forgive_404(cdp, since)
    check(gone == 404, '/clear removed the old temporary chat from the server')
    press(cdp, 'document.querySelector(".composer textarea")', key='L', ctrlKey=True, shiftKey=True)
    third = temporary_opened(cdp, second)
    cdp.js('{ document.activeElement.blur() }')
    press(cdp, 'document.body', key='?', shiftKey=True)
    cdp.wait('!!document.querySelector("dialog.shortcuts[open]")', 'the list of shortcuts', 5)
    check('Ctrl+Shift+L' in cdp.js('document.querySelector("dialog.shortcuts").innerText'), 'Ctrl+Shift+L starts a temporary chat, and "?" lists it')
    cdp.js('{ document.querySelector("dialog.shortcuts").close() }')
    api(cdp, 'DELETE', '/api/bots/%s/chats/%s' % (bot['id'], second))  # left behind by the key: ended here
    return third


def temporary_ended(cdp, bot, chat):
    """"End now" asks, then ends; an end from elsewhere is shown with the server's sentence; both offer the ways on."""
    ended = 'document.querySelector(".temp-ended:not(.hidden)")'
    cdp.click('.temp-end')
    cdp.wait('!!document.querySelector("dialog.confirm[open] .danger")', 'the question before the end', 5)
    check(cdp.js('!%s' % ended), '"End now" asks first')
    cdp.click('dialog.confirm .danger')
    cdp.wait('!!%s' % ended, 'the ended chat', 20)
    check('This temporary chat has ended.' in cdp.js(ended + '.innerText'), 'the end is said in the server\'s sentence')
    check(cdp.js('document.querySelector(".composer").classList.contains("hidden") && !%s'
                 ' && !!document.querySelector(".temp-again") && !!document.querySelector(".temp-back")' % TEMP_BANNER),
          'the composer is gone; "New temporary chat" and "Back to chats" are offered')
    since = len(cdp.errors)
    gone = cdp.js('fetch("/api/bots/%s/chats/%s").then(r => r.status)' % (bot['id'], chat))
    forgive_404(cdp, since)
    check(gone == 404, 'the ended chat is gone from the server')
    cdp.click('.temp-again')
    other = temporary_opened(cdp, chat)
    check(cdp.js('!%s && !document.querySelector(".composer").classList.contains("hidden")' % ended), '"New temporary chat" opens the next one')
    # Ended somewhere else (another device, the time to live): the stream says so.
    api(cdp, 'DELETE', '/api/bots/%s/chats/%s' % (bot['id'], other))
    cdp.wait('!!%s && %s.innerText.includes("This temporary chat has ended")' % (ended, ended), 'the end that came over the stream', 20)
    time.sleep(3)  # long enough for a reconnect to have been tried
    check(cdp.js('!document.querySelector(".banner:not(.hidden)")'), 'an ended chat is not reconnected to')
    forgive_404(cdp, since)
    cdp.click('.temp-back')
    cdp.wait('location.hash.endsWith("/new") && !document.querySelector(".main-inner.temporary")'
             ' && !document.querySelector(".composer").classList.contains("hidden")', 'an ordinary new chat', 10)
    check(cdp.js('!%s' % ended), '"Back to chats" leaves the ended chat for an ordinary draft')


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
            message_actions(cdp, bot)
            clear_command(cdp, bot)
            shortcuts(cdp, bot)
            thinking_level(cdp, bot)
            theme_choice(cdp, bot)
            model_switch(cdp, bot)
            vi_keys(cdp, bot)
            keys_setting(cdp, bot)
            sidebar_toggle(cdp, bot)
            tools_and_stop(cdp, bot)
            read_while_writing(cdp, bot)
            branch_share_svg(cdp, bot, base)
            pages(cdp, bot)
            info = api(cdp, 'GET', '/api/info')
            if info.get('api', 1) >= 3:
                scheduled_tasks(cdp, bot)
                deep_research_offer(cdp, bot)
                written_file(cdp, bot)
                pictures(cdp, bot)
            # Level 4, and a server that makes temporary chats right now.
            if info.get('api', 1) >= 4 and info.get('temporary'):
                temporary_chat(cdp, bot)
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
