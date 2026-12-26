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
that is marked, stored nowhere in the browser, cleared and ended, and
what level 6 brought: a saved login made, changed and deleted, a bot
with the browser, a form declined and then sent through the question
above the message box, and a sign-in with the saved login (these need
the test site of `just run`). Needs google-chrome (or $CHROME). Talks to a
real model. E2E_MODEL selects the test bot’s model. With E2E_PICTURES=1 it also generates two pictures (a few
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
    cdp.wait('!!document.querySelector(".messages .welcome")', 'the empty chat')
    check(bot['name'] in cdp.js('document.querySelector(".messages .welcome").innerText'), 'an empty chat greets with the bot name')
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
    # Wait for the second answer itself: with the first one on the page
    # "settled" is true before this run has begun.
    cdp.wait('document.querySelectorAll(".msg.assistant .md").length >= 2', 'the second answer', 120)
    settled(cdp)
    check(cdp.js('!window.pwned && !document.querySelector(".messages img[src=x]") && !document.querySelector(".messages b:not(.name)")'),
          'HTML in messages is not interpreted')

    # A reload draws the same conversation from the history.
    before = cdp.js('document.querySelectorAll(".msg").length')
    cdp.call('Page.reload')
    cdp.wait('document.querySelectorAll(".msg").length >= %d' % before, 'the conversation after a reload')
    check('walnut' in answers(cdp), 'a reload shows the same conversation')
    answer_meta(cdp, bot, live=False)
    reload_into_run(cdp, bot)


def reload_into_run(cdp, bot):
    """A reload while the bot answers: the answer arrives in the reloaded page, and reading it there marks it read.

    The person stays until the answer is complete, as one who waits for
    it does. (Leaving the chat before that makes the answer unread, by
    the rule of docs/API.md: nobody was shown it. An earlier version of
    this check left too early and then met that chat as "(1)" in the
    title at the very end.)
    """
    chat = chat_id(cdp)
    count = cdp.js('document.querySelectorAll(".msg.assistant").length')
    mine = cdp.js('document.querySelectorAll(".msg.user").length')
    send(cdp, 'Reply with exactly: almond')
    # Counted, not looked for at the end: a fast answer is below it at once.
    cdp.wait('document.querySelectorAll(".msg.user").length > %d && !document.querySelector(".msg.user.pending")' % mine, 'my message taken', 20)
    cdp.call('Page.reload')
    cdp.wait('document.querySelectorAll(".msg.assistant").length > %d' % count, 'the answer in the reloaded page', 120)
    settled(cdp)
    check('almond' in answers(cdp), 'an answer that was on its way during a reload is shown')
    cdp.wait('fetch("/api/unread").then(r => r.json()).then(d => !d.chats.some(c => c.chat === %s))' % json.dumps(chat),
             'the chat to be read', 15)
    cdp.wait('!!document.querySelector(".chat-row.current") && !document.querySelector(".chat-row.current.unread")', 'the chat\'s row without the unread mark', 20)
    check(True, 'an answer that ended after a reload is read')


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
    cdp.wait('!!document.querySelector(".messages .welcome") && location.hash.endsWith("/new")', 'a new chat')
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
    cdp.wait('!document.querySelector(".msg.user .bubble") && !!document.querySelector(".messages .welcome")', 'the cleared screen', 20)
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
    cdp.wait('location.hash.endsWith("/new") && !!document.querySelector(".messages .welcome")', 'the cleared screen again', 20)
    say(cdp, 'pecan')
    check(chat_id(cdp) not in ('', old), 'after /clear the next message starts a new chat')


def message_actions(cdp, bot):
    """A sent message has its buttons: ask it again, edit it, copy it."""
    new_chat(cdp, bot)
    say(cdp, 'chestnut')
    mine = '[...document.querySelectorAll(".msg.user")]'
    labels = cdp.js('[...%s[0].querySelectorAll(".msg-foot button")].map(b => b.getAttribute("aria-label")).join("|")' % mine)
    check(labels == 'Ask again|Edit|Delete message|Copy message', 'a sent message offers retry, edit, delete and copy: %s' % labels)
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
    # Reopen to select by stored ID even though the two prompts are identical.
    url = cdp.js('location.href')
    new_chat(cdp, bot)
    cdp.call('Page.navigate', url=url)
    cdp.wait('%s.length === 2' % mine, 'both saved questions', 20)
    settled(cdp)
    cdp.js('{ window.originalConfirm = window.confirm; window.confirm = () => true; '
           '%s[0].querySelector(".delete-message").click() }' % mine)
    cdp.wait('%s.length === 1' % mine, 'the selected duplicate removed', 30)
    cdp.js('window.confirm = window.originalConfirm')
    check(answers(cdp).count('chestnut') >= 2, 'deleting a duplicate preserves the answers')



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
    menu_pick(cdp, '.shortcuts-link')
    check(cdp.js('!!' + listing), 'the menu has an entry for the list')
    cdp.type('sidbar')  # a letter forgotten, and it is a command as well as a key
    found = '[...document.querySelectorAll("dialog.shortcuts .pick-row b")].map(b => b.textContent)'
    cdp.wait(found + '.length < 6', 'the help to narrow', 5)
    check(all(k in cdp.js(found) for k in ('/sidebar', 'Ctrl+\\')), 'the search of the help finds the key and the command, with a typing mistake')
    cdp.key('Escape', vk=27)
    check(not cdp.js('!!document.querySelector("dialog.shortcuts")'), 'Escape closes the help')

    cdp.js('{ document.activeElement.blur() }')
    press(cdp, 'document.body', key='/')
    check(cdp.js('document.activeElement === ' + box), '"/" goes to the message box')
    press(cdp, box, key='k', ctrlKey=True)
    check(cdp.js('document.activeElement === document.querySelector(".sidebar input[type=search]")'), 'Ctrl+K goes to the search of the chats')
    cdp.js('{ document.activeElement.blur() }')
    press(cdp, box, key='O', ctrlKey=True, shiftKey=True)
    cdp.wait('location.hash.endsWith("/new") && !!document.querySelector(".messages .welcome")', 'the new chat of Ctrl+Shift+O', 10)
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


def menu_pick(cdp, selector):
    """Opens the main menu of the sidebar and chooses the entry the selector names."""
    cdp.click('.main-menu-button')
    cdp.wait('!!document.querySelector(".main-menu %s")' % selector, 'the menu entry %s' % selector, 10)
    cdp.click('.main-menu ' + selector)


def command(cdp, line):
    """Types a slash command into the message box and sends it."""
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = ""; t.dispatchEvent(new Event("input")); t.focus() }')
    cdp.type(line)
    cdp.enter()


def theme_choice(cdp, bot):
    """/theme: light, dark or a named theme, kept on the server; the list previews."""
    new_chat(cdp, bot)
    bg = 'getComputedStyle(document.body).backgroundColor'
    palette = 'document.documentElement.dataset.palette'
    try:
        command(cdp, '/theme dark')
        cdp.wait('document.documentElement.dataset.theme === "dark"', 'the dark theme', 10)
        check(cdp.js(bg) == 'rgb(20, 22, 28)', 'the theme "Dark" is dark')
        server_setting(cdp, 'theme', 'dark')
        cdp.js('localStorage.clear()')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer textarea") && localStorage.getItem("assistants.theme") === "dark"', 'the theme after the reload', 30)
        check(cdp.js(bg) == 'rgb(20, 22, 28)', 'the theme survives a cleared localStorage and a reload')
        command(cdp, '/theme light')
        cdp.wait('document.documentElement.dataset.theme === "light"', 'the light theme', 10)
        check(cdp.js(bg) == 'rgb(246, 247, 251)', 'the theme "Light" is light')
        command(cdp, '/theme cyber')
        cdp.wait(palette + ' === "cyber"', 'the theme Cyber', 10)
        check(cdp.js(bg) == 'rgb(8, 6, 15)' and cdp.js('document.documentElement.dataset.theme') == 'dark', 'a named theme paints the page: Cyber')
        server_setting(cdp, 'theme', 'cyber')
        theme_picker(cdp, bg)
        command(cdp, '/theme system paper midnight')
        server_setting(cdp, 'theme_light', 'paper')
        server_setting(cdp, 'theme_dark', 'midnight')
        check(cdp.js(palette) in ('paper', 'midnight'), '"system" uses the two themes chosen for it: %s' % cdp.js(palette))
    finally:
        api(cdp, 'PUT', '/api/settings', {'theme': 'system', 'theme_light': 'light', 'theme_dark': 'dark'})
        cdp.js('{ for (const k of ["assistants.theme", "assistants.themeLight", "assistants.themeDark"]) localStorage.removeItem(k) }')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer textarea")', 'the page with the theme of the system again', 30)


def theme_picker(cdp, bg):
    """The list of themes tries one on while the keys move, and Escape puts the old one back."""
    command(cdp, '/theme')
    cdp.wait('!!document.querySelector("dialog.pick-theme[open]")', 'the list of themes', 10)
    names = cdp.js('[...document.querySelectorAll("dialog.pick-theme .pick-row")].map(r => r.dataset.id)')
    check(len(names) >= 15 and 'solarized-dark' in names and names[0] == 'system', 'the list has "System" and %d themes' % (len(names) - 3))
    check(cdp.js('document.querySelector("dialog.pick-theme .pick-row.active").dataset.id') == 'cyber', 'it starts at the theme in use')
    cdp.key('ArrowDown', vk=40)
    cdp.wait('document.documentElement.dataset.palette === "retro-future"', 'the preview of the next theme', 10)
    check(cdp.js(bg) == 'rgb(29, 26, 22)', 'moving through the list tries a theme on: Retro Future')
    cdp.key('Escape', vk=27)
    cdp.wait('!document.querySelector("dialog.pick-theme")', 'the list to close', 10)
    check(cdp.js('document.documentElement.dataset.palette') == 'cyber' and cdp.js(bg) == 'rgb(8, 6, 15)', 'Escape puts back the theme that was there')
    check(cdp.js('fetch("/api/settings").then(r => r.json()).then(s => s.theme)') == 'cyber', 'a preview is not saved')


def pick_model(cdp, model):
    cdp.js('{ const s = document.querySelector(".chat-head select"); s.value = %s; s.dispatchEvent(new Event("change")) }' % json.dumps(model))


def model_hosts(cdp, bot):
    """Every model selector says where each model is hosted, in the row itself."""
    models = api(cdp, 'GET', '/api/models')['models']
    check(all(m.get('host', {}).get('label') and m.get('hosted') and m.get('hosted_short') for m in models),
          'the server says where every model is hosted')
    by_id = {m['id']: m for m in models}
    options = 'JSON.stringify([...document.querySelectorAll(%s)].filter((o) => o.value).map((o) => [o.value, o.textContent]))'

    def rows_carry(selector, field, what):
        rows = [r for r in json.loads(cdp.js(options % json.dumps(selector))) if r[0] in by_id]
        check(len(rows) == len(models) and all(by_id[v][field] in text for v, text in rows), what)

    new_chat(cdp, bot)
    rows_carry('.chat-head select[aria-label=Model] option', 'hosted_short', "the chat's model list names the host in every row")
    chosen = cdp.js('{ const s = document.querySelector(".chat-head select[aria-label=Model]"); s.selectedOptions[0].textContent }')
    check(by_id[bot['model']]['hosted_short'] in chosen, 'the chosen model shows its host too: %s' % chosen)
    command(cdp, '/model')
    cdp.wait('!!document.querySelector("dialog.pick-model[open]")', 'the list of /model')
    listed = cdp.js('document.querySelector("dialog.pick-model").textContent')
    check(all(m['hosted'] in listed for m in models if m['available']), 'the list of /model names the host of every model')
    cdp.key('Escape', vk=27)
    cdp.wait('!document.querySelector("dialog.pick-model[open]")', 'the list to close')
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/edit' % bot['id'])
    cdp.wait('!!document.querySelector(".page select option")', "the bot's settings")
    rows_carry('.page select option', 'hosted', "the bot's settings name the host in every row of the model list")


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
        check(cdp.js('location.hash.endsWith("/new") && !!document.querySelector(".messages .welcome")'), 'Vi keys: /clear sent from normal mode leaves a clean draft')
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
    """The choice of /keys is kept on the server: it survives an emptied browser."""
    new_chat(cdp, bot)
    try:
        command(cdp, '/keys helix')
        server_setting(cdp, 'editor_keys', 'helix')
        check(True, 'choosing editor keys saves them on the server')
        cdp.js('localStorage.clear()')
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".composer .modal-mode:not(.hidden)")', 'the mode indicator after the reload', 30)
        check(cdp.js('localStorage.getItem("assistants.editorKeys")') == 'helix',
              'the editor keys survive a cleared localStorage and a reload')
    finally:
        standard_keys(cdp)


def main_menu(cdp, bot):
    """The sidebar keeps bots and chats; the rest is one menu, and every entry is a command too."""
    new_chat(cdp, bot)
    side = 'document.querySelector(".sidebar")'
    check(cdp.js(side + '.querySelectorAll("select, input[type=checkbox], .side-foot button").length') == 0,
          'the sidebar has no settings of its own any more')
    check(cdp.js(side + """.querySelector('.side-title .icon-button[aria-label="New chat"]') !== null""")
          and cdp.js(side + '.querySelector("input[type=search]") !== null'), 'it keeps "New chat" and the search of the chats')
    button = 'document.querySelector(".main-menu-button")'
    check(cdp.js(button + '.getAttribute("aria-haspopup")') == 'menu' and cdp.js(button + '.getAttribute("aria-expanded")') == 'false',
          'the menu button says what it is to a screen reader')
    cdp.click('.main-menu-button')
    cdp.wait('!!document.querySelector(".main-menu[role=menu]")', 'the menu', 10)
    check(cdp.js('[...document.querySelectorAll(".main-menu .menu-heading")].map(h => h.textContent)') == ['This bot', 'All bots', 'App'],
          'the menu has three groups: This bot, All bots, App')
    check(cdp.js('[...document.querySelectorAll(".main-menu [role=group]")].every(g => !!document.getElementById(g.getAttribute("aria-labelledby")))')
          and cdp.js(button + '.getAttribute("aria-expanded")') == 'true', 'each group is named by its heading, and the button says the menu is open')
    # The sidebar is drawn again on a timer (every ten seconds), also while
    # the menu is open: a round must leave the menu and the focus in it.
    time.sleep(11)
    check(cdp.js('!!document.querySelector(".main-menu[role=menu]")') and cdp.js('document.activeElement?.closest(".main-menu") !== null')
          and cdp.js(button + '.getAttribute("aria-expanded")') == 'true',
          'a refresh of the sidebar while the menu is open leaves it open')
    entries = cdp.js('[...document.querySelectorAll(".main-menu [role=menuitem]")].map(b => b.dataset.command)')
    check(all(e in entries for e in ('temp', 'settings', 'mem', 'tasks', 'files', 'newbot', 'skills', 'shares', 'theme', 'keys', 'sidebar', 'shortcuts', 'help', 'logout')),
          'every group can be reached: %d entries' % len(entries))
    check(cdp.js('[...document.querySelectorAll(".main-menu [role=menuitem]")].every(b => b.querySelector("code").textContent === "/" + b.dataset.command)'),
          'each entry shows its slash command')
    focused = 'document.activeElement.dataset.command'
    check(cdp.js(focused) == entries[0], 'the first entry has the focus')
    cdp.key('ArrowDown', vk=40)
    check(cdp.js(focused) == entries[1], 'the arrow keys move through the entries')
    cdp.key('End', vk=35)
    cdp.key('Tab', vk=9)
    check(cdp.js(focused) == entries[0], 'Tab stays inside the menu: after the last entry comes the first')
    cdp.key('Escape', vk=27)
    check(not cdp.js('!!document.querySelector(".main-menu")') and cdp.js('document.activeElement === ' + button), 'Escape closes the menu and gives the focus back')
    menu_pick(cdp, '[data-command=mem]')
    cdp.wait('location.hash.endsWith("/memory")', 'the memory page from the menu', 10)
    check(True, 'an entry of the menu opens its page: Memory')
    typed_commands(cdp, bot)


def typed_commands(cdp, bot):
    """The same actions typed into the message box, and the list of them."""
    new_chat(cdp, bot)
    cdp.js('document.querySelector(".composer textarea").focus()')
    cdp.type('/')
    cdp.wait('document.querySelectorAll(".suggest:not(.hidden) button").length > 20', 'the commands under the message box', 10)
    listed = cdp.js('[...document.querySelectorAll(".suggest button b")].map(b => b.textContent.split(" ")[0])')
    check(all(c in listed for c in ('/new', '/temp', '/settings', '/mem', '/tasks', '/bot', '/newbot', '/theme', '/keys', '/logout', '/help')),
          'typing "/" lists the commands of the page: %d' % len(listed))
    cdp.type('the')
    cdp.wait('document.querySelector(".suggest button b").textContent.startsWith("/theme")', 'the list to narrow', 10)
    check(True, 'the list narrows while typing')
    command(cdp, '/settings')
    cdp.wait('location.hash.endsWith("/edit") && !!document.querySelector(".page .bot-save")', 'the bot settings of /settings', 10)
    check(True, '/settings opens the settings of the bot')
    new_chat(cdp, bot)
    command(cdp, '/newbot Typed Name')
    cdp.wait('!!document.querySelector(".page .bot-name") && document.querySelector(".page .bot-name").value === "Typed Name"', 'the form of /newbot', 10)
    check(True, '/newbot with a name opens the form with that name')
    new_chat(cdp, bot)
    command(cdp, '/bot')
    cdp.wait('!!document.querySelector("dialog.pick-bot[open] .pick-row")', 'the list of bots of /bot', 10)
    check(cdp.js('document.querySelector("dialog.pick-bot .pick-row.active").dataset.id') == bot['id'], '/bot without a name lists the bots, this one marked')
    cdp.key('Escape', vk=27)
    command(cdp, '/help')
    cdp.wait('!!document.querySelector("dialog.pick-help[open] .pick-row")', 'the list of /help', 10)
    rows = 'document.querySelectorAll("dialog.pick-help .pick-row").length'
    total = cdp.js(rows)
    cdp.type('theme')
    cdp.wait('%s < %d && %s >= 1' % (rows, total, rows), 'the list of /help to narrow', 10)
    check(total > 25, '/help lists all commands (%d) and narrows while typing' % total)
    cdp.enter()
    cdp.wait('document.querySelector(".composer textarea").value.startsWith("/theme")', 'the chosen command in the message box', 10)
    check(True, 'a command chosen in /help is put into the message box')
    command(cdp, '/about')
    cdp.wait('!!document.querySelector("dialog.about-note[open]")', 'the dialog of /about', 10)
    check('API level' in cdp.js('document.querySelector("dialog.about-note").innerText'), '/about names the version and the API level')
    cdp.js('{ document.querySelector("dialog.about-note").close() }')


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
    cdp.wait('!!document.querySelector(".messages .welcome")', 'a new chat')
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


EDIT_BAR = '(e => e.classList.contains("hidden") ? "" : e.innerText)(document.querySelector(".edit-bar"))'


def edit_in_place(cdp, chat):
    """↑ walks through one's messages, Enter takes one into the box, Esc gives the draft back: all without a new chat."""
    box = 'document.querySelector(".composer textarea")'
    cdp.js(box + '.focus()')
    press(cdp, box, key='ArrowUp')
    check('2 of 2' in cdp.js(EDIT_BAR) and 'hazelnut' in cdp.js('document.querySelector(".msg.picked").innerText'), 'Up in the empty box marks the last message')
    press(cdp, box, key='ArrowUp')
    check('1 of 2' in cdp.js(EDIT_BAR) and 'walnut' in cdp.js('document.querySelector(".msg.picked").innerText'), 'Up again marks the one before it')
    press(cdp, box, key='Escape')
    check(cdp.js(EDIT_BAR) == '' and not cdp.js('!!document.querySelector(".msg.picked")'), 'Esc leaves the picking')
    press(cdp, box, key='ArrowUp')
    press(cdp, box, key='Enter')
    check('hazelnut' in cdp.js(box + '.value') and 'Editing' in cdp.js(EDIT_BAR), 'Enter takes the message into the box')
    check(cdp.js('document.querySelectorAll(".msg.after-edit").length') == 1, 'what came after it is faint')
    press(cdp, box, key='Escape')
    check(cdp.js(box + '.value') == '' and not cdp.js('!!document.querySelector(".msg.after-edit")'), 'Esc gives the box back')
    # A draft waits while another message is edited, over a reload too.
    cdp.type('half a thought')
    cdp.js('document.querySelector(".msg.user .edit-message").click()')
    check('walnut' in cdp.js(box + '.value'), 'the pencil edits any message')
    cdp.js('document.querySelector(".edit-cancel").click()')
    check(cdp.js(box + '.value') == 'half a thought' and chat_id(cdp) == chat, 'Cancel gives the draft back, and no chat was made')
    cdp.js('{ const t = %s; t.value = ""; t.dispatchEvent(new Event("input", {bubbles: true})) }' % box)


def branch_tree(cdp, old, branch):
    """The tree shows the branch below the chat it left, each with its own message, and goes there and back by key and by command."""
    rows = 'document.querySelectorAll("dialog.tree-dialog[open] .tree-row")'
    cdp.wait('!!document.querySelector(".branch-line .branch-tree")', 'the button for the tree', 10)
    cdp.click('.branch-line .branch-tree')
    cdp.wait('%s.length === 2' % rows, 'the tree', 10)
    check(cdp.js('[...%s].map(r => r.dataset.chat + r.getAttribute("aria-level")).join()' % rows) == '%s1,%s2' % (old, branch), 'the tree has the branch below its origin')
    check('chestnut' in cdp.js('%s[1].innerText' % rows) and 'you are here' in cdp.js('%s[1].innerText' % rows), 'the branch is named by its own message, and marked as the open chat')
    press(cdp, 'document.activeElement', key='ArrowLeft')
    press(cdp, 'document.activeElement', key='Enter')
    cdp.wait('location.hash.endsWith("/c/%s") && !document.querySelector("dialog.tree-dialog")' % old, 'the origin, opened from the tree', 10)
    cdp.wait('/1 branch/.test(document.querySelector(".branch-line:not(.hidden)")?.innerText)', 'the origin says that it has a branch', 10)
    settled(cdp)
    send(cdp, '/branches ')
    cdp.wait('%s.length === 2' % rows, 'the tree, by command', 10)
    cdp.js('{ %s[1].click() }' % rows)
    cdp.wait('location.hash.endsWith("/c/%s")' % branch, 'the branch again', 10)
    cdp.wait('document.querySelector(".messages").innerText.includes("chestnut")', 'its history', 10)
    settled(cdp)


def branch_share_svg(cdp, bot, base):
    """Level 2: edit and branch, export, a public share link, an SVG."""
    new_chat(cdp, bot)
    say(cdp, 'walnut')
    say(cdp, 'hazelnut')
    old = chat_id(cdp)
    edit_in_place(cdp, old)
    # Sent, the changed message goes on in a branch.
    cdp.js('document.querySelectorAll(".msg.user")[1].querySelector(".edit-message").click()')
    cdp.wait('document.querySelector(".composer textarea").value.includes("hazelnut")', 'the message in the box', 10)
    cdp.js('{ const t = document.querySelector(".composer textarea"); t.value = "Reply with exactly: chestnut"; t.dispatchEvent(new Event("input", {bubbles: true})) }')
    cdp.enter()
    # (The line is there from the start, hidden until the name of the old chat is known.)
    cdp.wait('!!document.querySelector(".branch-line:not(.hidden)")', 'the branch', 30)
    cdp.wait('[...document.querySelectorAll(".msg.assistant .md")].some(e => e.innerText.includes("chestnut"))', 'the answer in the branch', 120)
    settled(cdp)
    check(chat_id(cdp) != old, 'the edited message goes out in a new chat')
    check('Branched from' in cdp.js('document.querySelector(".branch-line").innerText'), 'the branch says where it came from')
    check('walnut' in answers(cdp) and 'hazelnut' not in cdp.js('document.querySelector(".messages").innerText'),
          'the branch has the history before the edited message and not what followed')
    check(cdp.js('document.querySelector(".composer textarea").value') == '' and cdp.js(EDIT_BAR + ' === ""'), 'the box is empty again')
    check(len(api(cdp, 'GET', '/api/bots/%s/chats/%s/messages' % (bot['id'], old))['entries']) >= 4, 'the old chat has all its messages')
    branch_tree(cdp, old, chat_id(cdp))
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
    cdp.click('.main-menu-button')
    check(cdp.js('!!document.querySelector(".main-menu .schedules-link")'), 'the menu links to the tasks of all bots')
    cdp.key('Escape', vk=27)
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
    cdp.click('.schedule-deepresearch')
    fill(cdp, 'select.schedule-thinking', 'high')
    fill(cdp, '.schedule-title-input', 'Nut of the day')
    fill(cdp, '.schedule-keep', '100')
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
    check_retention(cdp, bot)
    check(cdp.js('document.querySelector(".schedule-kind").value') == 'weekdays' and cdp.js('document.querySelector(".schedule-time").value') == '18:05'
          and cdp.js('[...document.querySelectorAll(".schedule-days [aria-pressed=true]")].map(c => c.dataset.day).join()') == 'mon,fri',
          'the editor shows the stored rule')
    check(cdp.js('document.querySelector(".schedule-deepresearch").checked && document.querySelector("select.schedule-thinking").value === "high"'),
          'deep research and high thinking survive a save')
    check(cdp.js('document.querySelector(".schedule-prompt").value') == 'Reply with exactly: pistachio', 'the prompt stays editable without the prefix')
    cdp.click('.schedule-deepresearch')
    fill(cdp, 'select.schedule-thinking', '')
    fill(cdp, '.schedule-kind', 'hours')
    fill(cdp, '.schedule-hours', '6')
    cdp.click('.schedule-save')
    cdp.wait('(document.querySelector(".schedule-summary") || {}).textContent === "Every 6 hours"', 'the edited rule', 20)
    scheduled_run(cdp, bot)
    if api(cdp, 'GET', '/api/info').get('api', 1) >= 5:
        tasks_overview(cdp, bot)
    cdp.call('Page.navigate', url=cdp.base + '/#/schedules')
    cdp.wait('[...document.querySelectorAll(".schedule-card .schedule-bot")].some(e => e.textContent === %s)' % json.dumps(bot['name']),
             'the tasks of all bots, with the bot named', 20)
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/schedules' % bot['id'])
    cdp.wait('!!document.querySelector(".schedule-delete")', 'the task on the page of its bot', 20)
    cdp.click('.schedule-delete')
    cdp.click('dialog.confirm button.danger')
    cdp.wait('!document.querySelector(".schedule-card") && !!document.querySelector(".schedules-empty")', 'the task to be deleted', 20)
    check(api(cdp, 'GET', '/api/bots/%s/schedules' % bot['id'])['schedules'] == [], 'Delete, after the question, removes the task')


def tasks_overview(cdp, bot):
    """Level 5: /tasks in a chat opens this bot's tasks; the switch to all bots; a task's model; its past runs."""
    other = api(cdp, 'POST', '/api/bots', {'name': 'e2e other tasks %d' % os.getpid()})
    api(cdp, 'POST', '/api/bots/%s/schedules' % other['id'], {'title': 'Not mine', 'prompt': 'x', 'rule': {'kind': 'daily', 'time': '03:00'}, 'enabled': False})
    try:
        new_chat(cdp, bot)
        cdp.js('document.querySelector(".composer textarea").focus()')
        cdp.type('/tas')
        cdp.wait('!!document.querySelector(".suggest:not(.hidden) button")', 'slash command suggestions')
        check('/tasks' in cdp.js('document.querySelector(".suggest").innerText'), '/ suggests /tasks')
        cdp.type('ks ')  # with the space the popup is gone and Enter sends
        cdp.enter()
        cdp.wait('!!document.querySelector(".schedules-page .schedule-card")', 'the tasks after /tasks', 20)
        titles = 'JSON.stringify([...document.querySelectorAll(".schedule-title")].map(e => e.textContent))'
        check(cdp.js('location.hash') == '#/b/%s/schedules' % bot['id'] and json.loads(cdp.js(titles)) == ['Nut of the day'],
              '/tasks opens the tasks of the chat\'s bot only: %s' % cdp.js(titles))
        check(cdp.js('document.querySelector(".schedule-scope-bot").getAttribute("aria-pressed")') == 'true', 'the switch says whose tasks are shown')
        cdp.click('.schedule-scope-all')
        cdp.wait('[...document.querySelectorAll(".schedule-title")].some(e => e.textContent === "Not mine")', 'the tasks of all bots', 20)
        check('Nut of the day' in cdp.js(titles) and cdp.js('location.hash') == '#/schedules/' + bot['id'], 'the switch shows the tasks of all bots')
        cdp.click('.schedule-scope-bot')
        cdp.wait('location.hash.endsWith("/schedules") && !!document.querySelector(".schedule-card") '
                 '&& ![...document.querySelectorAll(".schedule-title")].some(e => e.textContent === "Not mine")', 'this bot\'s tasks again', 20)
        task_model(cdp, bot)
        cdp.click('.schedule-history')
        cdp.wait('!!document.querySelector(".schedule-history-view .schedule-run-row")', 'the past runs of the task', 20)
        check('worked' in text_of(cdp, '.schedule-run-line') and cdp.js('!!document.querySelector(".schedule-run-row .schedule-chat")'),
              'the past runs list the run with a link to its chat: %s' % text_of(cdp, '.schedule-run-line'))
        cdp.click('.schedule-history-back')
        cdp.wait('!!document.querySelector(".schedule-card")', 'the tasks after the past runs', 20)
    finally:
        api(cdp, 'DELETE', '/api/bots/' + other['id'])


def task_model(cdp, bot):
    """The editor's model picker: the bot's default first, a model of the task's own, and back."""
    own = api(cdp, 'GET', '/api/bots/' + bot['id'])['model']
    check(not cdp.js('!!document.querySelector(".schedule-card .schedule-model")'), 'a task on the bot\'s default names no model in the list')
    cdp.click('.schedule-edit')
    cdp.wait('!!document.querySelector(".schedule-editor .schedule-model")', 'the model picker of the task')
    first = cdp.js('document.querySelector(".schedule-model").options[0].textContent')
    check(cdp.js('document.querySelector(".schedule-model").value') == '' and first.startswith("Bot's default (currently "),
          'the picker starts on the bot\'s default, named with its model: %s' % first)
    fill(cdp, '.schedule-model', own)
    cdp.click('.schedule-save')
    cdp.wait('!!document.querySelector(".schedule-card .schedule-model")', 'the model in the list', 20)
    check(api(cdp, 'GET', '/api/bots/%s/schedules' % bot['id'])['schedules'][0].get('model') == own, 'the task is stored with its model')
    cdp.click('.schedule-edit')
    cdp.wait('(s => !!s && s.value === %s)(document.querySelector(".schedule-model"))' % json.dumps(own), 'the editor with the task\'s model')
    fill(cdp, '.schedule-model', '')
    cdp.click('.schedule-save')
    cdp.wait('!!document.querySelector(".schedule-card") && !document.querySelector(".schedule-card .schedule-model")', 'the task back on the default', 20)
    check('model' not in api(cdp, 'GET', '/api/bots/%s/schedules' % bot['id'])['schedules'][0], 'the bot\'s default clears the task\'s model')


def check_retention(cdp, bot):
    """An invalid retention count must never replace the owner's choice."""
    for value in ('', '0', '1.5', '501'):
        fill(cdp, '.schedule-keep', value)
        cdp.click('.schedule-save')
        check(cdp.js('!!document.querySelector(".schedule-error:not(.hidden)")'),
              'invalid retention %r stays in the editor' % value)
    tasks = api(cdp, 'GET', '/api/bots/%s/schedules' % bot['id'])['schedules']
    check(tasks[0]['keep'] == 100, 'invalid retention preserves the stored count')
    fill(cdp, '.schedule-keep', '100')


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
    cdp.wait('[...document.querySelectorAll(".messages .welcome .chip")].some(c => c.textContent === "Research a topic in depth")', 'the suggestion of deep research', 20)
    cdp.js('{ [...document.querySelectorAll(".messages .welcome .chip")].find(c => c.textContent === "Research a topic in depth").click() }')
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
    chat = cdp.js('location.hash')
    cdp.click('.msg.assistant .chip.file')
    # md.ts draws a "#" line as a heading, one level down, as in an answer.
    cdp.wait('!!document.querySelector(".file-content .file-md h2")', 'the file in the viewer, as rendered Markdown', 20)
    check(text_of(cdp, '.file-md h2') == 'Walnut list' and text_of(cdp, '.file-name') == 'todo.md', 'the viewer shows the file')
    check(cdp.js('!!document.querySelector(".file-download")'), 'the viewer offers the download')
    cdp.click('.chat-head [aria-label="Back"]')
    cdp.wait('location.hash === %s && !!document.querySelector(".msg.assistant .chip.file")' % json.dumps(chat),
             'the file viewer returns to the originating chat', 20)
    cdp.click('.msg.assistant .chip.file')
    cdp.wait('!!document.querySelector(".file-back")', 'the viewer opens again')
    cdp.click('.file-back')
    cdp.wait('!!document.querySelector(".file-list")', 'the list of files', 20)
    cdp.click('.chat-head [aria-label="Back"]')
    cdp.wait('location.hash === %s && !!document.querySelector(".composer")' % json.dumps(chat),
             'All files also returns to the originating chat', 20)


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
    cdp.wait('!!%s && /\\/c\\/[^\\/]+$/.test(location.hash) && !location.hash.endsWith("/c/" + %s) && !!document.querySelector(".messages .welcome")'
             % (TEMP_BANNER, json.dumps(before)), 'a new temporary chat', 20)
    return chat_id(cdp)


def temporary_chat(cdp, bot):
    """Level 4: a temporary chat is made at once, marked, kept nowhere in this browser, and ends."""
    kind_switch(cdp, bot)
    new_chat(cdp, bot)
    first = temporary_made(cdp, bot)
    temporary_talk(cdp, bot, first)
    second = temporary_cleared(cdp, bot, first)
    temporary_ended(cdp, bot, second)
    temporary_list(cdp, bot)


def kind_switch(cdp, bot):
    """Every chat says whether it is saved or temporary, and the switch goes to the other kind and back."""
    chosen = '[...document.querySelectorAll(".chat-head .kind-switch button")].filter(b => b.getAttribute("aria-pressed") === "true").map(b => b.innerText.trim()).join()'
    new_chat(cdp, bot)
    say(cdp, 'saffron')
    saved = chat_id(cdp)
    check(cdp.js(chosen) == 'Saved', 'an ordinary chat says that it is saved')
    cdp.click('.kind-temp')
    temp = temporary_opened(cdp)
    check(cdp.js(chosen) == 'Temporary', 'and a temporary one that it is temporary')
    cdp.click('.kind-saved')
    cdp.wait('location.hash.endsWith("/c/%s") && document.querySelector(".messages").innerText.includes("saffron")' % saved, 'the saved chat again', 20)
    check(cdp.js(chosen) == 'Saved' and open_temp_ids(cdp) == [temp], '"Saved" goes back to it and leaves the temporary chat open')
    check(cdp.js('!!document.querySelector(\'.temp-chat-row[data-chat="%s"]\')' % temp), 'the side panel lists it apart from the saved chats')
    cdp.click('.kind-temp')
    cdp.wait('location.hash.endsWith("/c/%s")' % temp, 'the same temporary chat again', 20)
    send(cdp, '/saved ')
    cdp.wait('location.hash.endsWith("/c/%s")' % saved, 'the saved chat, by command', 20)
    check(open_temp_ids(cdp) == [temp], 'and no second one was made')
    api(cdp, 'DELETE', '/api/bots/%s/chats/%s' % (bot['id'], temp))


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
        cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".chat-menu-button")', 'the chat view after a reload', 30)
        temporary_menu(cdp, False)
        made = [api(cdp, 'POST', '/api/bots/%s/chats' % bot['id'], {'temporary': True})['id'] for _ in range(2)]
        info = api(cdp, 'GET', '/api/temporary')
        check(sorted(c['id'] for c in info['chats']) == sorted(made) and info['limit'] >= 2
              and all(c['bot_name'] == bot['name'] and c['name'] == 'Temporary chat' for c in info['chats']),
              'the server lists the open temporary chats, by bot and without a title from the conversation')
        # Chats created outside this page appear on the first opening.
        temporary_menu(cdp, True)
        cdp.click('.menu .temp-list')
        cdp.wait('!!%s && %s.querySelectorAll(".temp-row").length === 2' % (dialog, dialog), 'the dialog of the open temporary chats', 10)
        check(sorted(temp_rows(cdp).split(',')) == sorted(made), 'the dialog lists them')
        check(cdp.js('[...%s.querySelectorAll(".temp-row")].every(r => r.querySelector(".name").textContent === %s'
                     ' && /^ends in (59|60) min$/.test(r.querySelector(".temp-row-ends").textContent)'
                     ' && !!r.querySelector(".temp-row-open") && !!r.querySelector(".temp-row-end"))' % (dialog, json.dumps(bot['name']))),
              'each row names the bot and when it ends, with "Open" and "End"')
        # One row's "End" ends that chat only.
        temporary_confirm(cdp, 'dialog.temp-list-dialog .temp-row[data-chat="%s"] .temp-row-end' % made[0],
                          'End this temporary chat?')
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
    """Checks the list entry on the first opening of the chat menu."""
    want = '!!document.querySelector(".menu .temp-list")' if offered else '!document.querySelector(".menu .temp-list")'
    cdp.click('.chat-menu-button')
    cdp.wait('!!document.querySelector(".menu .print-chat")', 'the chat menu', 5)
    cdp.wait(want, 'the temporary chats entry is %s' % ('shown' if offered else 'hidden'), 5)
    if not offered:
        cdp.click('.chat-menu-button')


def temporary_confirm(cdp, selector, title):
    """Cancels the first question, then confirms the action on a second click."""
    confirm = 'dialog.confirm[open]'
    before = open_temp_ids(cdp)
    cdp.click(selector)
    cdp.wait('!!document.querySelector(%s)' % json.dumps(confirm), title, 5)
    check(text_of(cdp, confirm + ' h2') == title, 'the confirmation names the action')
    check(open_temp_ids(cdp) == before, 'waiting for confirmation leaves chats open')
    cdp.click(confirm + ' button:first-child')
    check(open_temp_ids(cdp) == before, 'cancel leaves chats open')
    cdp.click(selector)
    cdp.click(confirm + ' button.danger')


def temporary_end_all(cdp, bot, chat):
    """"End all" from the dialog ends every open one; the open chat's view shows its end."""
    dialog = 'document.querySelector("dialog.temp-list-dialog[open]")'
    ended = 'document.querySelector(".temp-ended:not(.hidden)")'
    api(cdp, 'POST', '/api/bots/%s/chats' % bot['id'], {'temporary': True})  # a second one, known to no page
    temporary_menu(cdp, True)
    cdp.click('.menu .temp-list')
    cdp.wait('!!%s && %s.querySelectorAll(".temp-row").length === 2' % (dialog, dialog), 'the dialog with both', 10)
    temporary_confirm(cdp, 'dialog.temp-list-dialog .temp-end-all', 'End all temporary chats?')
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
    """The menu's entry makes one on the server; the line, the mark and the expiry show."""
    cdp.click('.main-menu-button')
    cdp.wait('!!document.querySelector(".main-menu .new-temp")', 'the menu', 10)
    check(cdp.js('document.querySelector(".main-menu .new-temp .menu-label").textContent') == 'New temporary chat'
          and not cdp.js('document.querySelector(".main-menu .new-temp").hasAttribute("aria-disabled")'),
          'the menu offers "New temporary chat"')
    cdp.click('.main-menu .new-temp')
    chat = temporary_opened(cdp)
    check(text_of(cdp, '.temp-banner .temp-text') == TEMP_LINE, 'a temporary chat says what it is for as long as it is open')
    cdp.wait('/^Ends after (59|60) min without activity$/.test(document.querySelector(".temp-expires").textContent)', 'when it ends', 10)
    check(cdp.js('!!document.querySelector(".main-inner.temporary .chat-head") && !!document.querySelector(".temp-banner svg")'
                 ' && getComputedStyle(document.querySelector(".chat-head")).borderBottomStyle === "dashed"'),
          'the chat view is marked: a dashed head and an icon')
    info = api(cdp, 'GET', '/api/bots/%s/chats/%s' % (bot['id'], chat))
    check(info.get('temporary') is True and bool(info.get('expires')), 'it was made on the server at once, not as a draft of the page')
    check(not cdp.js(listed(bot, chat)) and cdp.js('!document.querySelector(".chat-row.current:not(.temp-chat-row)")'), 'it is not among the saved chats')
    cdp.wait('!!document.querySelector(\'.temp-chat-row.current[data-chat="%s"]\')' % chat, 'its own row in the side panel', 10)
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
    title = cdp.js('document.title')
    waiting = [(c.get('bot_name'), c.get('name')) for c in api(cdp, 'GET', '/api/unread').get('chats', [])] if title.startswith('(') else []
    check(not title.startswith('('), 'it is not counted as unread in the title: %s %s' % (title, waiting))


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


def choose_picture_file(cdp):
    """Puts a small red PNG into the form's file input, as the file dialog would."""
    cdp.js('(async () => { const c = document.createElement("canvas"); c.width = c.height = 64;'
           ' const g = c.getContext("2d"); g.fillStyle = "#c00"; g.fillRect(0, 0, 64, 64);'
           ' const blob = await new Promise(ok => c.toBlob(ok, "image/png"));'
           ' const files = new DataTransfer(); files.items.add(new File([blob], "red.png", {type: "image/png"}));'
           ' const input = document.querySelector(".page .avatar-file"); input.files = files.files;'
           ' input.dispatchEvent(new Event("change")); return true })()')
    cdp.wait('(i => !!i && i.naturalWidth > 0)(document.querySelector(".page .avatar-pending"))', 'the chosen picture in the form', 20)


def draft_picture(cdp, name):
    """Level 5: a picture from a prompt before the bot exists. One is made only with E2E_PICTURES=1."""
    cdp.click('.avatar-gen-open')
    cdp.wait('(t => !!t && t.value.length > 0)(document.querySelector("dialog.avatar-gen[open] .avatar-prompt"))', 'the suggested prompt of a new bot', 20)
    check(name in cdp.js('document.querySelector(".avatar-prompt").value'), 'the prompt is made from the name typed into the form')
    if os.environ.get('E2E_PICTURES') != '1':
        cdp.click('.avatar-cancel')
        cdp.wait('!document.querySelector("dialog.avatar-gen")', 'the dialog to close')
        return
    cdp.js('{ document.querySelector(".page .avatar-pending").remove() }')  # the file's: the generated one must appear anew
    cdp.click('.avatar-generate')
    cdp.wait('(i => !!i && i.naturalWidth > 0)(document.querySelector(".avatar-preview")) || document.querySelector(".avatar-error").textContent.length > 0',
             'the preview', 150)
    check(cdp.js('!!document.querySelector(".avatar-preview")'), 'a picture is generated before the bot exists: %s' % text_of(cdp, '.avatar-error'))
    cdp.click('.avatar-use')
    cdp.wait('!document.querySelector("dialog.avatar-gen")', 'the dialog to close after "Use"', 30)
    cdp.wait('(i => !!i && i.naturalWidth > 0)(document.querySelector(".page .avatar-pending"))', 'the generated picture in the form', 20)


def named(cdp, name):
    return [b for b in api(cdp, 'GET', '/api/bots')['bots'] if b['name'] == name]


def new_bot(cdp, info):
    """The form of a new bot has what the editor has: a bot with a picture and settings that are not the defaults, in one go."""
    name = 'Newcheck %d' % (time.time() % 100000)
    cdp.call('Page.navigate', url=cdp.base + '/#/new-bot')
    # The skill boxes are drawn once the server's list arrives. Name the one
    # the next steps use: other groups of this class hold valued inputs too.
    cdp.wait('!!document.querySelector(".page .bot-save") && !!document.querySelector(".page .checks input[value=bots]")', 'the form of a new bot')
    check(cdp.js('!!document.querySelector(".page .avatar-pick")'), 'a new bot can be given a picture from a file')
    # The form is longer than the window: Create bot in the head is in view without scrolling.
    check(cdp.js('(() => { const e = document.querySelector(".chat-head .bot-save-head"); if (!e) return false; const r = e.getBoundingClientRect(); return e.textContent === "Create bot" && r.top >= 0 && r.bottom <= innerHeight && r.width > 0; })()'),
          'Create bot is in the head, in view')
    check(cdp.js('document.activeElement && document.activeElement.classList.contains("bot-name")'),
          'the name of a new bot is focused')
    generates = info.get('api', 1) >= 5 and info.get('images', {}).get('enabled', False)
    check(cdp.js('!!document.querySelector(".page .avatar-gen-open")') == generates, 'a new bot\'s picture can be generated where the server makes pictures')
    fill(cdp, '.bot-name', name)
    fill(cdp, '.bot-persona', 'You answer in one short line.')
    model = cdp.js('[...document.querySelector(".bot-model").options].filter(o => !o.disabled).pop().value')
    fill(cdp, '.bot-model', model)
    fill(cdp, '.bot-tools', 'noshell')
    if info.get('browser'):
        check(cdp.js('document.querySelector(".bot-browser").checked'), 'new bots start with browser access')
        cdp.click('.bot-browser')
    cdp.click('.bot-web')  # on by default: off
    cdp.js('{ document.querySelector(".page .checks input[value=bots]").click() }')  # on by default: off
    cdp.js('{ document.querySelectorAll(".page .swatches button")[1].click() }')
    choose_picture_file(cdp)
    if generates:
        draft_picture(cdp, name)
    check(not named(cdp, name), 'nothing is created before "Create bot"')
    cdp.click('.bot-save')
    cdp.wait('location.hash.includes("/c/") || location.hash.endsWith("/new")', 'the new bot\'s chat', 30)
    made = named(cdp, name)
    check(len(made) == 1, 'one bot is created')
    bot = made[0]
    try:
        if info.get('browser'):
            check(bot['browser'] is False, 'the browser opt-out was saved')
        check(bot['avatar_version'] > 0, 'the new bot has its picture')
        kind = cdp.js('fetch("/api/bots/%s/avatar").then(r => r.headers.get("Content-Type"))' % bot['id'])
        check(kind == 'image/png', 'the picture is served: %s' % kind)
        check(bot['persona'] == 'You answer in one short line.' and bot['model'] == model, 'persona and model are set: %s' % bot['model'])
        check(bot['web'] is False and bot['skills'] == [] and bot['disabled_tools'] == ['bash'],
              'web, skills and tools are as chosen: %s %s %s' % (bot['web'], bot['skills'], bot['disabled_tools']))
        check(bot['accent'] == '#0e9f8e', 'the colour is the one chosen: %s' % bot['accent'])
    finally:
        # Away from its chat first: a page that still looks at a deleted
        # bot asks for its chats and logs the 404.
        cdp.call('Page.navigate', url=cdp.base + '/#/library')
        cdp.wait('document.querySelectorAll(".page .card").length >= 1', 'the library, away from the new bot')
        api(cdp, 'DELETE', '/api/bots/' + bot['id'])


def bot_role(cdp, info):
    """A bot has a name and may have a role: both show wherever the bot does; a cleared role leaves the name."""
    if info.get('api', 1) < 5:
        return
    name = 'Dr. Lagos %d' % (time.time() % 100000)
    cdp.call('Page.navigate', url=cdp.base + '/#/new-bot')
    cdp.wait('!!document.querySelector(".page .bot-role-input")', 'the role in the form of a new bot')
    check(cdp.js('document.querySelector(".page .bot-role-input").placeholder') == 'e.g. Nutritionist', 'the form has "Role (optional)" with an example')
    cdp.click('.bot-save')
    check(not named(cdp, name) and cdp.js('location.hash') == '#/new-bot', 'a bot still needs a name')
    fill(cdp, '.bot-name', name)
    fill(cdp, '.bot-role-input', 'Nutritionist')
    # Enter in the name is how a person finishes a short form.
    cdp.js('document.querySelector(".bot-name").focus()')
    cdp.enter()
    cdp.wait('location.hash.includes("/c/") || location.hash.endsWith("/new")', 'the chat of the bot with a role', 30)
    bot = named(cdp, name)[0]
    row = '[...document.querySelectorAll(".bot-row")].find(r => r.querySelector(".name").textContent === %s)' % json.dumps(name)
    try:
        check(bot['role'] == 'Nutritionist', 'the server keeps the role')
        cdp.wait('!!%s && !!%s.querySelector(".role")' % (row, row), 'the role in the sidebar', 20)
        check(cdp.js(row + '.querySelector(".role").textContent') == 'Nutritionist', 'the sidebar shows the name and, under it, the role')
        check(text_of(cdp, '.chat-head .title b') == name + ' \u00b7 Nutritionist', 'the head of the chat shows both: %s' % text_of(cdp, '.chat-head .title b'))
        check(text_of(cdp, '.messages .welcome h1') == "Hi, I'm %s, your Nutritionist." % name, 'the greeting names the role')
        command(cdp, '/bot nutritionist')
        time.sleep(0.5)
        check(('/b/' + bot['id']) in cdp.js('location.hash'), '/bot finds the bot by its role')
        command(cdp, '/settings')
        cdp.wait('!!document.querySelector(".page .bot-role-input") && document.querySelector(".page .bot-role-input").value === "Nutritionist"', 'the role in the editor', 10)
        fill(cdp, '.bot-role-input', '')
        cdp.click('.bot-save')
        cdp.wait('!!%s && !%s.querySelector(".role")' % (row, row), 'the sidebar without the role', 20)
        check(named(cdp, name)[0]['role'] == '', 'the role can be cleared')
        cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
        cdp.call('Page.reload')
        cdp.wait('!!document.querySelector(".messages .welcome") && !!document.querySelector(".chat-head .title b")', 'the chat of the bot without a role', 30)
        check(text_of(cdp, '.chat-head .title b') == name and text_of(cdp, '.messages .welcome h1') == "Hi, I'm %s." % name, 'without a role only the name is shown')
    finally:
        cdp.call('Page.navigate', url=cdp.base + '/#/library')
        cdp.wait('document.querySelectorAll(".page .card").length >= 1', 'the library, away from the bot with a role')
        api(cdp, 'DELETE', '/api/bots/' + bot['id'])


FIXTURE = os.environ.get('E2E_FIXTURE_URL', 'http://127.0.0.1:8701')          # the test site as the bots' browser reaches it
FIXTURE_CONTROL = os.environ.get('E2E_FIXTURE_CONTROL', 'http://127.0.0.1:18701')  # and as this check does
FIXTURE_PASSWORD = 'lovelace-1815'  # internal/browser/fixture: the one account of its members' area
CARD = 'document.querySelector(".confirm-card")'


def fixture_posts():
    """What the test site received, or None where there is no test site."""
    try:
        with urllib.request.urlopen(FIXTURE_CONTROL + '/_fixture/received', timeout=5) as r:
            return json.load(r).get('posts') or []
    except (urllib.error.URLError, OSError, ValueError):
        return None


def press_at(cdp, selector):
    """A real click where the element is: it lands on whatever lies on top there."""
    x, y = cdp.js('(r => [r.x + r.width / 2, r.y + r.height / 2])(document.querySelector(%s).getBoundingClientRect())' % json.dumps(selector))
    for kind in ('mousePressed', 'mouseReleased'):
        cdp.call('Input.dispatchMouseEvent', type=kind, x=x, y=y, button='left', clickCount=1)


def on_top(cdp, selector):
    """An expression: is the element the topmost thing at its own centre?"""
    return ('(e => { const r = e.getBoundingClientRect(); const t = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);'
            ' return t === e || e.contains(t) })(document.querySelector(%s))' % json.dumps(selector))


def vault_entry(cdp):
    """A saved login made on its page, changed, and never shown again."""
    menu_pick(cdp, '[data-command=vault]')
    cdp.wait('location.hash === "#/vault" && !!document.querySelector(".vault-page .vault-new")', 'the page of saved logins from the menu', 20)
    cdp.click('.vault-new')
    cdp.wait('!!document.querySelector(".vault-form .vault-password")', 'the form of a new login')
    kind = cdp.js('(p => p.type + "|" + p.autocomplete)(document.querySelector(".vault-password"))')
    check(kind == 'password|new-password', 'the password box is one a browser treats as a password: %s' % kind)
    fill(cdp, '.vault-label', 'Webcheck paper')
    fill(cdp, '.vault-origins', 'ftp://example.org')
    cdp.click('.vault-save')
    check('not a site like' in text_of(cdp, '.vault-error'), 'a site that is none is refused with a sentence: %s' % text_of(cdp, '.vault-error'))
    fill(cdp, '.vault-origins', FIXTURE + '/login?next=1')
    fill(cdp, '.vault-username', 'ada')
    if FIXTURE.startswith('http://'):
        check('not encrypted' in text_of(cdp, '.vault-warning'), 'an http site is warned about')
    cdp.click('.vault-save')
    check(text_of(cdp, '.vault-error') == 'A login needs a password.', 'a new login needs a password')
    fill(cdp, '.vault-password', FIXTURE_PASSWORD)
    cdp.click('.vault-save')
    cdp.wait('[...document.querySelectorAll(".vault-card-label")].some(e => e.textContent === "Webcheck paper")', 'the new login in the list', 20)
    entry = next(e for e in api(cdp, 'GET', '/api/vault')['entries'] if e['label'] == 'Webcheck paper')
    check(entry['origins'] == [FIXTURE] and entry['username'] == 'ada', 'the site is cut down to its origin: %s' % entry['origins'])
    check('password' not in entry and FIXTURE_PASSWORD not in json.dumps(api(cdp, 'GET', '/api/vault')), 'the list holds no password')
    check(FIXTURE_PASSWORD not in cdp.js('document.documentElement.outerHTML') and not cdp.js(stored(FIXTURE_PASSWORD))
          and not cdp.js('[...document.querySelectorAll("input")].some(i => i.value === %s)' % json.dumps(FIXTURE_PASSWORD)),
          'the page keeps the typed password nowhere: not in the page, not in a box, not in its storage')
    # Changed: the label; the password is left alone and stays (the sign-in below uses it).
    cdp.js('{ document.querySelector(\'.vault-card[data-vault="%s"] .vault-edit\').click() }' % entry['id'])
    cdp.wait('!!document.querySelector(".vault-form .vault-replace")', 'the form of the login')
    check(cdp.js('document.querySelector(".vault-form .vault-password").closest(".field").classList.contains("hidden")'),
          'the password of a stored login is behind "Replace password"')
    fill(cdp, '.vault-label', 'Webcheck Gazette')
    cdp.click('.vault-save')
    cdp.wait('[...document.querySelectorAll(".vault-card-label")].some(e => e.textContent === "Webcheck Gazette")', 'the changed login', 20)
    check(True, 'a saved login is created and changed on its page')
    return entry


def browser_bot(cdp, bot, entry):
    """The browser part of the bot form: the switch, the policy with its warning, a domain, a saved login."""
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".messages .welcome")', 'a chat of the bot')
    command(cdp, '/browser ')
    cdp.wait('location.hash.endsWith("/edit/browser") && !!document.querySelector(".bot-login")', '/browser opens the browser settings', 20)
    check(cdp.js('document.querySelector(".bot-browser").checked && !document.querySelector(".browser-more").classList.contains("hidden")'),
          'the new bot has browser access and its settings are visible')
    cdp.click('.bot-browser')
    check(cdp.js('document.querySelector(".browser-more").classList.contains("hidden")'),
          'switching off the browser hides its settings')
    check(cdp.js('![...document.querySelectorAll(".page .checks input[value]")].some(b => ["browse", "vault"].includes(b.value) && !b.classList.contains("bot-login"))'),
          'the skills of the browser and the vault have no box of their own')
    cdp.click('.bot-browser')
    cdp.click('.bot-submit-allow-all')
    check(cdp.js('!document.querySelector(".browser-warning").classList.contains("hidden")')
          and text_of(cdp, '.browser-warning') == 'The bot may send anything it typed to any site without asking.', '"Allow everything" warns in plain words')
    cdp.click('.bot-submit-allow-domains')
    fill(cdp, '.browser-domain-input', '*.example.org')
    cdp.click('.browser-domain-add')
    check('No wildcards' in text_of(cdp, '.browser-domain-error'), 'a wildcard is refused: %s' % text_of(cdp, '.browser-domain-error'))
    fill(cdp, '.browser-domain-input', 'https://Example.org/path')
    cdp.click('.browser-domain-add')
    check(cdp.js('[...document.querySelectorAll(".browser-domain")].map(c => c.firstChild.textContent)') == ['example.org'], 'a pasted address becomes its host')
    cdp.js('{ document.querySelector(\'.bot-login[value="%s"]\').click() }' % entry['id'])
    cdp.click('.bot-save')
    cdp.wait('!location.hash.includes("/edit")', 'the form saved', 20)
    saved = api(cdp, 'GET', '/api/bots/' + bot['id'])
    check(saved.get('browser') is True and saved.get('browser_submit') == 'allow-domains' and saved.get('browser_domains') == ['example.org']
          and saved.get('vault') == [entry['id']], 'the bot has the browser, its policy, its domain and its saved login')
    command(cdp, '/browser off')
    cdp.wait('fetch("/api/bots/%s").then(r => r.json()).then(b => b.browser === false)' % bot['id'], '/browser off', 20)
    command(cdp, '/browser on')
    cdp.wait('fetch("/api/bots/%s").then(r => r.json()).then(b => b.browser === true)' % bot['id'], '/browser on', 20)
    check(True, '/browser on and off switch it')


def confirm_card(cdp, title, origin):
    """Waits for the question above the message box and checks what every question must show."""
    cdp.wait('!!%s && %s.querySelector(".confirm-title").textContent === %s' % (CARD, CARD, json.dumps(title)), 'the question "%s"' % title, 180)
    check(text_of(cdp, '.confirm-origin') == origin, 'the question names where the data goes, first and large: %s' % text_of(cdp, '.confirm-origin'))
    check(cdp.js('/^\\d:\\d\\d$/.test(document.querySelector(".confirm-time").textContent)'), 'it counts down to its end: %s' % text_of(cdp, '.confirm-time'))
    check(cdp.js('%s.querySelectorAll("a").length === 0' % CARD), 'nothing in it is a link')
    check(cdp.js('%s.nextElementSibling === null && document.querySelector(".confirm-dock").nextElementSibling.classList.contains("composer")' % CARD),
          'it stands directly above the message box')
    check(cdp.js('document.activeElement.classList.contains("confirm-no")'), 'the safe answer has the focus')
    api(cdp, 'GET', '/api/info')  # (a pause of one request)
    cdp.js('import("/js/dom.js").then(m => m.toast("A notice while the question waits", undefined, 4000)).then(() => true)')
    check(cdp.js(on_top(cdp, '.confirm-no')) and cdp.js(on_top(cdp, '.confirm-yes')), 'no notice covers its buttons')
    time.sleep(0.7)  # a card that was just drawn ignores clicks for a moment (a double click on the one before)


def browser_and_vault(cdp, bot):
    """Level 6: a saved login, a bot with the browser, a form declined and then sent through the question, and a sign-in with the saved login."""
    if fixture_posts() is None:
        print('skip  the browser checks: no test site at %s (just run starts it)' % FIXTURE_CONTROL)
        return
    urllib.request.urlopen(urllib.request.Request(FIXTURE_CONTROL + '/_fixture/reset', method='POST', data=b''), timeout=5).close()
    entry = vault_entry(cdp)
    try:
        browser_bot(cdp, bot, entry)
        # Asked for every send: the policy of the checks below.
        api(cdp, 'PATCH', '/api/bots/' + bot['id'], {'browser_submit': 'ask', 'browser_domains': []})
        form_declined_and_sent(cdp, bot)
        saved_login(cdp, bot, entry)
    finally:
        vault_deleted(cdp, bot, entry)


def form_declined_and_sent(cdp, bot):
    origin = FIXTURE
    new_chat(cdp, bot)
    send(cdp, 'Use the browser tool, one step per call: open %s/form , fill the fields Name with Ada and Email with ada@example.org , '
              'then click "Send message". Tell me in one line what happened.' % FIXTURE)
    confirm_card(cdp, 'Send this form?', origin)
    fields = cdp.js('(l => { const o = {}; l.querySelectorAll("dt").forEach(t => o[t.textContent] = t.nextElementSibling.textContent); return o })(%s)' % CARD)
    check(fields.get('Name') == 'Ada' and fields.get('Email') == 'ada@example.org', 'it lists what the browser typed, label by label: %s' % fields)
    check('csrf' in text_of(cdp, '.confirm-others') and text_of(cdp, '.confirm-others').startswith('Also in the request, not typed by the browser:'),
          'and names what else the request carries: %s' % text_of(cdp, '.confirm-others'))
    cdp.wait('!!document.querySelector(".chat-row.current .waiting-mark")', 'the chat marked as waiting in the sidebar', 15)
    check(text_of(cdp, '.status-line').startswith('Browser:'), 'the status line says what the browser does: %s' % text_of(cdp, '.status-line'))
    # Enter on "Send" is not a yes.
    cdp.js('document.querySelector(".confirm-yes").focus()')
    cdp.enter()
    time.sleep(1)
    check(cdp.js('!!%s' % CARD) and not any(p.get('path') == '/form' for p in fixture_posts()), 'Enter does not send')
    press_at(cdp, '.confirm-no')
    cdp.wait('!%s' % CARD, 'the question to close', 20)
    cdp.wait('[...document.querySelectorAll(".msg")].some(m => m.textContent.includes("Not sent: you declined."))', 'the line of the outcome', 20)
    settled(cdp, 180)
    check(not any(p.get('path') == '/form' for p in fixture_posts()), 'a declined form is not sent')
    check(cdp.js('!document.querySelector(".waiting-mark") && !document.body.classList.contains("confirming")'), 'the mark is gone with the question')

    send(cdp, 'I changed my mind. Fill the form again if it is empty, then click "Send message" again.')
    confirm_card(cdp, 'Send this form?', origin)
    press_at(cdp, '.confirm-yes')
    cdp.wait('!%s' % CARD, 'the question to close', 20)
    cdp.wait('[...document.querySelectorAll(".msg")].some(m => m.textContent.includes("You allowed sending to %s."))' % origin, 'the line of the outcome', 20)
    settled(cdp, 180)
    posts = [p for p in fixture_posts() if p.get('path') == '/form']
    check(len(posts) == 1 and 'Ada' in json.dumps(posts[0]), 'a confirmed form is sent, once: %s' % json.dumps(posts)[:200])
    cdp.js('{ document.querySelectorAll(".msg.assistant details.tools").forEach(d => d.open = true) }')
    rows = cdp.js('[...document.querySelectorAll(".msg.assistant .tool-row")].map(r => r.querySelector("b").textContent + " " + (r.querySelector("code") || {textContent: ""}).textContent)')
    check(any(r.startswith('Browser open ' + FIXTURE.split('://')[1]) for r in rows) and any(r.startswith('Browser click') for r in rows),
          'the calls of the browser read at a glance: %s' % rows[:6])
    check(cdp.js('[...document.querySelectorAll(".msg.assistant .tool-row > details")].every(d => !d.open)'), 'what the pages said stays folded')


def saved_login(cdp, bot, entry):
    new_chat(cdp, bot)
    send(cdp, 'Use the browser tool: open %s/login , then sign in with my saved login (action login). Then take a screenshot. '
              'Tell me in one line whether you are signed in.' % FIXTURE)
    confirm_card(cdp, 'Sign in with a saved login?', FIXTURE)
    card = cdp.js('%s.innerText' % CARD)
    check('Webcheck Gazette' in card and 'ada' in card and FIXTURE_PASSWORD not in card, 'it names the login and the user, never the password')
    press_at(cdp, '.confirm-yes')
    cdp.wait('!%s' % CARD, 'the question to close', 20)
    cdp.wait('[...document.querySelectorAll(".msg")].some(m => m.textContent.includes("You allowed the saved login Webcheck Gazette."))', 'the line of the outcome', 20)
    settled(cdp, 240)
    check(cdp.js('!%s' % CARD), 'the sign-in itself is covered by that yes: nothing more is asked')
    check(any(p.get('path') == '/login' for p in fixture_posts()), 'the site got the sign-in')
    check(FIXTURE_PASSWORD not in cdp.js('document.documentElement.outerHTML') and not cdp.js(stored(FIXTURE_PASSWORD)),
          'the password is nowhere in the chat or the page\'s storage')
    shots = cdp.js('[...document.querySelectorAll(".msg.assistant .tool-images img")].map(i => i.getAttribute("src"))')
    if shots:
        check('browser%2Fscreenshots' in shots[0] or 'browser/screenshots' in shots[0], 'a screenshot of the browser is shown under its call: %s' % shots[0][:120])
    else:
        print('note  the model took no screenshot: the picture under the call was not checked')


def vault_deleted(cdp, bot, entry):
    """Deleting a login asks first, says which bots lose it, and takes it off them."""
    cdp.call('Page.navigate', url=cdp.base + '/#/vault')
    card = '.vault-card[data-vault="%s"]' % entry['id']
    cdp.wait('!!document.querySelector(%s)' % json.dumps(card), 'the login on its page', 20)
    cdp.js('{ document.querySelector(%s).click() }' % json.dumps(card + ' .vault-delete'))
    cdp.wait('!!document.querySelector("dialog.confirm")', 'the question before the delete')
    said = cdp.js('document.querySelector("dialog.confirm").innerText')
    check('Delete the saved login Webcheck Gazette?' in said and ('These bots lose it: %s.' % bot['name'] in said or 'No bot uses it.' in said),
          'the question names the login and the bots that lose it: %s' % said.replace('\n', ' ')[:160])
    cdp.js('{ document.querySelector("dialog.confirm button.danger, dialog.confirm button.primary").click() }')
    cdp.wait('!document.querySelector(%s)' % json.dumps(card), 'the login gone from the page', 20)
    check(not any(e['id'] == entry['id'] for e in api(cdp, 'GET', '/api/vault')['entries'])
          and entry['id'] not in (api(cdp, 'GET', '/api/bots/' + bot['id']).get('vault') or []), 'it is deleted, and taken off the bot')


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
    # The screen's own width, not the window's inner width: a page wider than the
    # screen stretches the layout, and innerWidth then is that stretched width.
    check(cdp.js('document.documentElement.scrollWidth <= document.documentElement.clientWidth'), 'nothing is wider than the phone screen')


def head_fits(cdp, bot):
    """The head of a chat keeps to the width it has at every size, with the side panel shown and hidden: the chat's name is visible, the chat menu is on the screen, the kind of the chat is said in words, and what the head leaves out on a narrow screen is in its menu."""
    wide = cdp.js('innerWidth'), cdp.js('innerHeight')
    app = 'document.getElementById("app")'
    new_chat(cdp, bot)
    say(cdp, 'cinnamon')  # a chat with an answer: its head has the size of the context too
    page = '%s/#/b/%s/c/%s' % (cdp.base, bot['id'], chat_id(cdp))
    for width in (360, 390, 760, 800, 900, 1000, 1100, 1280):
        for side in (('shown', 'hidden') if width > 760 else ('hidden',)):
            cdp.viewport(width, 800, width < 500)
            cdp.call('Page.navigate', url=page)
            cdp.wait('!!document.querySelector(".chat-menu-button") && !!document.querySelector(".chat-head .context-size")?.textContent', 'the chat')
            cdp.js('%s.classList.toggle("side-hidden", %s); %s.classList.toggle("show-main", %s)' % (app, 'true' if side == 'hidden' else 'false', app, 'true' if side == 'hidden' and width <= 760 else 'false'))
            time.sleep(0.4)
            state = cdp.js('''({ head: Math.round(document.querySelector(".chat-head").getBoundingClientRect().width), name: Math.round(document.querySelector(".chat-head .title").getBoundingClientRect().width),
                menu: Math.round(document.querySelector(".chat-menu-button").getBoundingClientRect().right),
                kind: document.querySelector('.kind-switch [aria-pressed=true]')?.innerText.trim() ?? "Saved", line: Math.round(document.querySelector(".chat-menu-button").getBoundingClientRect().bottom - document.querySelector(".chat-head").getBoundingClientRect().top), screen: document.documentElement.clientWidth, page: document.documentElement.scrollWidth })''')
            fits = state['page'] <= state['screen'] and state['menu'] <= state['screen'] and state['name'] >= 40 and state['kind'] == 'Saved' and state['line'] < 70
            check(fits, 'the head fits at a width of %d with the side panel %s (head %d, name %d, menu ends at %d of %d)' % (width, side, state['head'], state['name'], state['menu'], state['screen']))
    cdp.viewport(1280, 800)
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".chat-head .head-wide")', 'the chat')
    check(cdp.js('document.querySelector(".chat-head .head-wide").getClientRects().length > 0'), 'a wide head shows the buttons for the memory and the editor')
    cdp.click('.chat-menu-button')
    cdp.wait('!!document.querySelector(".chat-head [role=menu]")', 'the chat menu', 10)
    check(cdp.js('[...document.querySelectorAll(".chat-head [role=menuitem]")].every(b => !["head-memory", "head-edit"].includes(b.className))'), 'and its menu needs no entry for them')
    cdp.key('Escape', vk=27)
    cdp.viewport(760, 800)
    cdp.call('Page.navigate', url=cdp.base + '/#/b/%s/new' % bot['id'])
    cdp.wait('!!document.querySelector(".chat-head .title") && !document.querySelector(".chat-head .head-wide").getClientRects().length', 'the narrow chat')
    cdp.click('.chat-menu-button')
    cdp.wait('!!document.querySelector(".chat-head [role=menuitem].head-memory") && !!document.querySelector(".chat-head [role=menuitem].head-edit")', 'the chat menu with both entries', 10)
    check(True, 'a narrow head leaves the memory and the editor to its menu')
    cdp.key('Escape', vk=27)
    cdp.viewport(wide[0], wide[1])


def main():
    base, password = sys.argv[1].rstrip('/'), sys.argv[2]
    chrome = devtools.Chrome()
    cdp = chrome.cdp
    cdp.base = base
    try:
        sign_in(cdp, base, password)
        profile = {'name': 'Webcheck %d' % (time.time() % 100000),
                   'persona': 'You follow instructions exactly and answer in one short line.'}
        if os.getenv('E2E_MODEL'):
            profile['model'] = os.environ['E2E_MODEL']
        bot = api(cdp, 'POST', '/api/bots', profile)
        try:
            # A bot made after the page's last refresh is first drawn as
            # the not-yet-known bot while the shell fetches its profile.
            # Let that settle before the empty chat's greeting is read.
            cdp.call('Page.navigate', url=base + '/#/b/%s/new' % bot['id'])
            cdp.wait('document.querySelector(".messages .welcome h1")'
                     ' && document.querySelector(".messages .welcome h1").textContent.includes(%s)' % json.dumps(bot['name']),
                     'the new bot in the empty chat', 20)
            chat(cdp, bot)
            message_actions(cdp, bot)
            clear_command(cdp, bot)
            shortcuts(cdp, bot)
            thinking_level(cdp, bot)
            theme_choice(cdp, bot)
            model_switch(cdp, bot)
            model_hosts(cdp, bot)
            vi_keys(cdp, bot)
            keys_setting(cdp, bot)
            sidebar_toggle(cdp, bot)
            main_menu(cdp, bot)
            tools_and_stop(cdp, bot)
            read_while_writing(cdp, bot)
            branch_share_svg(cdp, bot, base)
            pages(cdp, bot)
            info = api(cdp, 'GET', '/api/info')
            new_bot(cdp, info)
            bot_role(cdp, info)
            if info.get('api', 1) >= 3:
                scheduled_tasks(cdp, bot)
                deep_research_offer(cdp, bot)
                written_file(cdp, bot)
                pictures(cdp, bot)
            # Level 4, and a server that makes temporary chats right now.
            if info.get('api', 1) >= 4 and info.get('temporary'):
                temporary_chat(cdp, bot)
            # Level 6, and a server that has a browser and a vault.
            if info.get('api', 1) >= 6 and info.get('browser') and info.get('vault'):
                browser_and_vault(cdp, bot)
            phone(cdp, bot)
            head_fits(cdp, bot)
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
