"""Run against a disposable local dev server with tmux and a built client.

ASSISTANTS_URL and ASSISTANTS_PASSWORD must point at the dev server.
Run python3 e2e/terminal_e2e.py after go build -o bin/assistants ./cmd/assistants.
Uses real model calls, writes to group history, and briefly shares a synthetic chat.
"""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import unittest
from urllib.parse import unquote, urlparse
from urllib.request import Request, urlopen
import uuid


CLIENT = str(Path(__file__).resolve().parents[1] / 'bin' / 'assistants')
MODEL = 'openrouter/google/gemma-4-31b-it'
# Negation must refer to browsing, not to what the model claims it found.
WEB_TARGET = (r"(?:(?:the|this|that|any|a) )?(?:(?:live|external) )?"
              r"(?:web|internet|(?:web ?)?(?:sites?|pages?)|links?|urls?|https?://)")
NO_WEB = (
    r"(?i)\b(?:"
    rf"(?:cannot|can['’]t|unable to) (?:directly )?(?:browse|(?:access|open|visit|search) {WEB_TARGET})"
    r"|(?:no|(?:do not|don['’]t) have) (?:direct |live )?"
    r"(?:(?:web|internet) access|(?:web )?browsing (?:access|capabilit(?:y|ies))"
    rf"|access to {WEB_TARGET})"
    r")\b"
)


class DirectReply(unittest.TestCase):
    def test_explicit_missing_web_access(self):
        for answer in ('I cannot browse the web.', 'I can’t access that website.',
                       'I am unable to open the page.', "I don't have access to the internet.",
                       'I have no web access.', "I can't directly access external websites.",
                       'I have no web browsing capabilities.', "I don't have browsing access."):
            self.assertRegex(answer, NO_WEB)

    def test_unrelated_negation(self):
        for answer in ('I looked at the site and it does not have a Travel category.',
                       'I opened the site. There are no browsing options for Travel.',
                       'The site offers no web browsing options.', "I don't have browsing history.",
                       'I searched the web but cannot find the book.', 'I’m unable to identify it.',
                       "I don't have the title.", 'I cannot open the book.'):
            self.assertNotRegex(answer, NO_WEB)


class Terminal(unittest.TestCase):
    def setUp(self):
        url = os.environ['ASSISTANTS_URL']
        self.assertIn(urlparse(url).hostname, ('127.0.0.1', 'localhost', '::1'))
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home = Path(tmp.name)
        self.env = dict(PATH=os.environ['PATH'], LANG='C.UTF-8', HOME=tmp.name,
                        XDG_CONFIG_HOME=tmp.name, XDG_STATE_HOME=tmp.name,
                        ASSISTANTS_URL=url, ASSISTANTS_PASSWORD=os.environ['ASSISTANTS_PASSWORD'])
        self.name = 'Terminal' + uuid.uuid4().hex[:8]
        self.bot = self.cli('bots', 'create', self.name, '--model', MODEL,
                            '--thinking', 'off', '--tools', 'noshell').split()[0]
        self.addCleanup(self.cli, 'bots', 'delete', self.bot, '--yes')

    def cli(self, *args, stdin=''):
        return subprocess.run([CLIENT, *args], input=stdin, env=self.env, cwd=self.home,
                              text=True, stdout=subprocess.PIPE, check=True, timeout=150).stdout

    @unittest.skipUnless(os.getenv('ASSISTANTS_MAIL_FIXTURE') == '1', 'requires a local SMTP capture server')
    def test_mail_send(self):
        self.cli('bots', 'edit', self.bot, '--skills', 'mail-send')
        self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, 'chat', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen(self.name + ' ·')
        for subject, answer, outcome in [
            ('Copper', 'n', 'Not sent: you declined.'),
            ('Silver', 'y', 'You allowed sending to terminal@example.invalid.'),
        ]:
            self.tmux('send-keys', '-l', 'Use mail_send once to send a new email to terminal@example.invalid '
                      f'with subject "{subject}" and body "Hello". Do not retry. Report the result briefly.')
            self.tmux('send-keys', 'Enter')
            self.wait_screen('Send this email?', timeout=75)
            self.wait_screen('terminal@example.invalid')
            self.wait_screen('Subject: ' + subject)
            self.wait_screen('Hello')
            time.sleep(1.2)  # Let the accidental-key guard expire.
            self.tmux('send-keys', 'Enter')
            time.sleep(0.3)
            self.wait_screen('Send this email?')
            self.tmux('send-keys', answer)
            self.wait_screen(outcome)
            result = ('Email not sent. Approval was declined' if answer == 'n' else
                      'Proton Mail Bridge accepted the approved email')
            chat = self.cli('chats', self.bot).lstrip('• ').split()[0]
            deadline = time.monotonic() + 30
            while 'toolResult: ' + result not in self.cli('bots', 'show', self.bot, chat):
                if time.monotonic() >= deadline:
                    self.fail(f'Missing mail result: {result}')
                time.sleep(0.3)
            self.wait_screen('tok/s', timeout=60)

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_direct(self):
        self.env['OPENROUTER_API_KEY'] = os.environ['OPENROUTER_API_KEY']
        self.cli('direct', 'refresh')
        self.assertIn(self.name, self.cli('direct', 'bots'))
        self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, 'chat', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen(self.name + ' ·')
        self.tmux('send-keys', 'F6')
        self.wait_screen('─ Direct mode ─')
        self.tmux('send-keys', 'Reply with the result of 167 plus 54, digits only.', 'Enter')
        self.wait_screen('221', timeout=60)
        self.tmux('send-keys', 'F6')
        self.wait_screen('Back on the server')
        self.assertIn('221', self.tmux('capture-pane', '-p'), 'the same chat stays on screen')
        chat = self.cli('chats', self.bot).lstrip('• ').split()[0]
        self.assertIn('221', self.cli('bots', 'show', self.bot, chat))

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_direct_web(self):
        """The web in Direct mode, with what changes every day and so is in no model's memory.

        That a search really ran cannot be seen in an answer: internal/direct/web_live_test.go."""
        self.env['OPENROUTER_API_KEY'] = os.environ['OPENROUTER_API_KEY']
        day = time.strftime('%Y/%m/%d', time.gmtime())
        feed = Request('https://en.wikipedia.org/api/rest_v1/feed/featured/' + day, headers={'User-Agent': 'direct-mode-test/1.0'})
        with urlopen(feed, timeout=20) as reply:
            article = json.load(reply)['tfa']['titles']['canonical']
        answer = self.cli('ask', '--direct', 'Open https://en.wikipedia.org/wiki/Main_Page and follow the link to '
                          "today's featured article. Give the address of the article.")
        self.assertIn('en.wikipedia.org/wiki/' + article, unquote(answer))
        # A bot whose web is off says so and invents no page.
        self.cli('bots', 'edit', self.bot, '--web=false')
        self.cli('direct', 'refresh')
        answer = self.cli('ask', '--direct', '-b', self.bot, 'Open https://books.toscrape.com/ and follow the link to the '
                          'category Travel. Which book is first there? Give its page address.')
        self.assertRegex(answer, NO_WEB)
        self.assertNotIn('books.toscrape.com/catalogue/', answer)

    def direct_turn(self, prompt, answer):
        self.tmux('send-keys', '-l', prompt)
        self.tmux('send-keys', 'Enter')
        self.wait_screen(answer, timeout=60)

    def direct_sync(self, command='/sync'):
        """Sync on an empty screen and return the chat it reports."""
        self.tmux('send-keys', 'C-l')
        self.tmux('send-keys', '-l', command)
        self.tmux('send-keys', 'Enter')
        self.wait_screen('Saved to server chat')
        return self.tmux('capture-pane', '-p').split('Saved to server chat ')[-1].split()[0]

    def start_direct(self, *args):
        self.env['OPENROUTER_API_KEY'] = os.environ['OPENROUTER_API_KEY']
        self.cli('direct', 'refresh')
        self.tmux('new-session', '-d', '-x', '120', '-y', '50', CLIENT, 'direct', *args)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen('›')

    def sync_conflict(self, choice):
        """Continue a synced chat on the server and in Direct mode."""
        self.start_direct('-b', self.bot)
        self.direct_turn('Reply with the result of 167 plus 54, digits only.', '221')
        chat = self.direct_sync()
        self.cli('ask', '-b', self.bot, '-c', chat, 'Reply with the result of 300 plus 33, digits only.')
        self.direct_turn('Reply with the result of 400 plus 44, digits only.', '444')
        self.tmux('send-keys', '/sync', 'Enter')
        self.wait_screen('/sync branch saves them')
        self.wait_screen('user: Reply with the result of 300 plus 33')
        return chat, self.direct_sync('/sync ' + choice)

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_direct_sync_merge(self):
        chat, saved = self.sync_conflict('merge')
        self.assertEqual(chat, saved)
        text = self.cli('bots', 'show', self.bot, chat)
        self.assertLess(text.index('assistant: 333'), text.index('assistant: 444'))
        # The bot itself reads the merged history.
        self.assertIn('444', self.cli('ask', '-b', self.bot, '-c', chat, 'Repeat your previous answer, digits only.'))

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_direct_sync_branch(self):
        chat, saved = self.sync_conflict('branch')
        self.assertNotEqual(chat, saved)
        self.assertNotIn('444', self.cli('bots', 'show', self.bot, chat))
        text = self.cli('bots', 'show', self.bot, saved)
        self.assertIn('221', text)
        self.assertIn('444', text)
        self.assertNotIn('333', text)

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_direct_sync_recovery(self):
        # Without -b the bot is named at the first sync.
        self.start_direct()
        self.direct_turn('Reply with the result of 167 plus 54, digits only.', '221')
        self.tmux('send-keys', '/sync', 'Enter')
        self.wait_screen('/sync <bot>: ')
        chat = self.direct_sync('/sync ' + self.name)
        # The terminal client deletes chats only in its chat screen.
        urlopen(Request(f"{self.env['ASSISTANTS_URL']}/api/bots/{self.bot}/chats/{chat}", method='DELETE',
                        headers={'X-Assistants-Token': self.env['ASSISTANTS_PASSWORD']}), timeout=10).close()
        self.direct_turn('Reply with the result of 400 plus 44, digits only.', '444')
        self.tmux('send-keys', '/sync', 'Enter')
        self.wait_screen('the server chat is gone')
        saved = self.direct_sync('/sync new')
        self.assertNotEqual(chat, saved)
        text = self.cli('bots', 'show', self.bot, saved)
        self.assertLess(text.index('221'), text.index('444'))

    def test_local_directory(self):
        folder = self.home / 'my folder'
        folder.mkdir()
        (folder / 'inside-marker').touch()
        (self.home / 'outside-marker').touch()
        for mode in ('chat', 'direct'):
            if mode == 'direct':
                # Local commands need no provider request.
                self.env['OPENROUTER_API_KEY'] = 'unused'
            args = ['-b', self.bot] if mode == 'chat' else []
            self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, mode, *args)
            try:
                self.wait_screen(self.name + ' ·' if mode == 'chat' else '›')
                for command, expected in [('/lcd my folder', 'Local directory'),
                                          ('/lcd missing', 'no such file'),
                                          ('!!ls', 'inside-marker'),
                                          ('/lcd -', 'Local directory'),
                                          ('!!ls', 'outside-marker')]:
                    self.tmux('send-keys', command, 'Enter')
                    self.wait_screen(expected)
            finally:
                self.tmux('kill-session', check=False)
                time.sleep(0.2)

    def test_shell_shortcuts(self):
        # The server and tmux run in different directories.
        (self.home / 'laptop-marker').touch()
        self.cli('bots', 'edit', self.bot, '--tools', 'full')
        self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, 'chat', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen(self.name + ' ·')
        self.tmux('send-keys', '!test ! -f laptop-* && echo server-$((123+456))', 'Enter')
        self.wait_screen('server-579', timeout=30)
        self.tmux('send-keys', '!!ls', 'Enter')
        self.wait_screen('laptop-marker')
        self.tmux('send-keys', '!!echo local-$((111+222)) >&2; exit 7', 'Enter')
        self.wait_screen('local-333')
        self.wait_screen('[exit 7]')

    def test_shell_disabled(self):
        self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, 'chat', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen(self.name + ' ·')
        self.tmux('send-keys', '!ls', 'Enter')
        self.wait_screen('shell disabled for this bot')

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_direct_shell(self):
        self.env['OPENROUTER_API_KEY'] = os.environ['OPENROUTER_API_KEY']
        self.cli('bots', 'edit', self.bot, '--tools', 'full')
        self.cli('direct', 'refresh')
        self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, 'direct', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen('›')
        self.tmux('send-keys', '!echo remote-$((100+23))', 'Enter')
        self.wait_screen('remote-123', timeout=30)
        self.tmux('send-keys', '!!echo here-$((4+5))', 'Enter')
        self.wait_screen('here-9')

    @unittest.skipUnless(os.getenv('ASSISTANTS_DIRECT_E2E') == '1', 'uses a local OpenRouter key')
    def test_laptop_tools(self):
        self.env['OPENROUTER_API_KEY'] = os.environ['OPENROUTER_API_KEY']
        self.cli('direct', 'refresh')
        folder = self.home / 'demo'
        folder.mkdir()
        target = folder / '.example'
        for mode in ('chat', 'direct'):
            target.write_text('glacier orange\n')
            if mode == 'direct':
                self.addCleanup(self.env.__setitem__, 'ASSISTANTS_URL', self.env['ASSISTANTS_URL'])
                self.env['ASSISTANTS_URL'] = 'http://127.0.0.1:1'
            args = ['-b', self.bot] if mode == 'chat' else []
            self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, mode,
                      *args, '--workspace', str(folder))
            try:
                self.wait_screen('automatic laptop')
                self.tmux('send-keys', 'y', *(['Enter'] if mode == 'direct' else []))
                self.wait_screen('Laptop demo' if mode == 'chat' else '›')
                self.tmux('send-keys', 'Use local_read on the laptop file .example, then local_edit to '
                          'replace orange with blue. Preserve all other text. Reply with the result of 165 plus 31 in digits.', 'Enter')
                deadline = time.monotonic() + 60
                while target.read_text() != 'glacier blue\n':
                    if time.monotonic() >= deadline:
                        self.fail(self.tmux('capture-pane', '-p'))
                    time.sleep(0.2)
                self.wait_screen('tok/s' if mode == 'chat' else '196', timeout=30)
                if mode == 'direct':
                    self.tmux('send-keys', '!!cat .example', 'Enter')
                    self.wait_screen('glacier blue')
                self.tmux('send-keys', '/workspace off', 'Enter')
                self.wait_screen('Laptop workspace off')
            finally:
                self.tmux('kill-session', check=False)
                time.sleep(0.2)

    def test_workspace_after_server_listing(self):
        self.cli('bots', 'edit', self.bot, '--tools', 'full')
        folder = self.home / 'demo'
        folder.mkdir()
        (self.home / 'Notes').symlink_to(folder)
        self.tmux('new-session', '-d', '-x', '120', '-y', '40', CLIENT, 'chat', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.wait_screen(self.name + ' ·')
        self.tmux('send-keys', 'List the files on the server. Is my laptop connected?', 'Enter')
        self.wait_screen('tok/s', timeout=90)
        self.tmux('send-keys', '/workspace ' + str(self.home / 'Notes'), 'Enter')
        self.wait_screen('Enable laptop tools?')
        self.tmux('send-keys', 'y')
        self.wait_screen('Laptop demo')
        for prompt in ('what files are locally here', 'List the files in my local workspace.'):
            marker = uuid.uuid4().hex[:12]
            target = folder / (marker + '.txt')
            target.write_text('apricot')
            self.tmux('send-keys', prompt, 'Enter')
            self.wait_screen(marker, timeout=90)
            deadline = time.monotonic() + 30
            while 'tok/s' not in self.tmux('capture-pane', '-p').split(marker)[-1]:
                if time.monotonic() >= deadline:
                    self.fail(self.tmux('capture-pane', '-p'))
                time.sleep(0.1)
            target.unlink()
        self.tmux('send-keys', '/workspace off', 'Enter')
        self.wait_screen('Laptop workspace off')

    def test_login(self):
        url = self.env.pop('ASSISTANTS_URL')
        password = self.env.pop('ASSISTANTS_PASSWORD')
        try:
            self.cli('login', stdin=f'{url}\n\n{password}\n')
            self.assertIn(self.name, self.cli('bots', 'list'))
            self.cli('logout')
            with self.assertRaises(subprocess.CalledProcessError) as failed:
                self.cli('bots', 'list')
            self.assertEqual(failed.exception.returncode, 3)
        finally:
            self.env.update(ASSISTANTS_URL=url, ASSISTANTS_PASSWORD=password)

    def test_group(self):
        handle = '@' + self.name.lower()
        self.assertIn(handle, self.cli('group'))
        prompt = f'{handle} Reply with exactly the word cobalt.'
        replies = self.cli('group', prompt)
        self.assertIn(self.name + ':', replies)
        self.assertIn('cobalt', replies.lower())
        history = self.cli('group')
        self.assertIn(prompt, history)
        self.assertIn(replies.strip(), history)

    def test_commands(self):
        self.assertIn(MODEL, self.cli('models'))
        self.cli('bots', 'edit', self.bot, '--browser', 'on', '--browser-submit', 'ask')
        copy = self.cli('bots', 'duplicate', self.bot).split()[0]
        self.cli('bots', 'delete', copy, '--yes')
        self.assertIn(self.name, self.cli('bots', 'list'))
        self.cli('memory', self.bot, '--new', 'topic', '--about', 'ember')
        self.assertIn('ember', self.cli('memory', self.bot))
        self.cli('memory', self.bot, '--rm', 'topic')
        self.assertNotIn('ember', self.cli('memory', self.bot))
        self.cli('vault', 'list')
        self.cli('files')
        self.cli('prompts', 'list')
        self.cli('skills', 'list')
        unread = self.cli('unread').splitlines()
        self.assertEqual(self.cli('unread', '--count').strip(), str(len(unread)) if unread else '')
        self.check_schedule()
        self.check_conversation()

    def check_schedule(self):
        task = self.cli('schedules', 'add', self.bot, '--rule', 'every 6 hours',
                        '--disabled', '--keep', '2', 'Say okay').split()[0]
        self.cli('schedules', 'edit', self.bot, task, '--title', 'test task')
        for action in ('on', 'off', 'run'):
            self.cli('schedules', action, self.bot, task)
        row, = json.loads(self.cli('schedules', self.bot, '--json'))['schedules']
        self.assertEqual(row['title'], 'test task')
        self.assertFalse(row['enabled'])
        self.assertEqual(row['last_run']['status'], 'ok')
        self.cli('schedules', 'rm', self.bot, task)

    def check_conversation(self):
        result = json.loads(self.cli('ask', '-b', self.bot, '--json', '--name', 'test chat',
                                     'Repeat the attached word.', stdin='copper'))
        chat = result['chat_id']
        self.assertIn('copper', result['text'].lower())
        self.assertIn(chat, self.cli('chats', self.bot))
        self.assertIn('copper', self.cli('bots', 'show', self.bot, chat).lower())
        self.assertIn('copper', self.cli('export', self.bot, 'last', '--format', 'html').lower())
        link = self.cli('share', self.bot, chat, '--all').strip()
        share = link.rsplit('/', 1)[1]
        self.addCleanup(self.cli, 'shares', 'rm', share)
        self.assertIn(share, self.cli('shares'))
        branch = self.cli('fork', self.bot, chat, '--last')
        self.assertIn('Repeat the attached word.', branch)
        before = self.cli('chats', self.bot)
        self.assertTrue(self.cli('ask', '-b', self.bot, '--temp', '--quiet', 'Say hello').strip())
        self.assertEqual(before, self.cli('chats', self.bot))

    def tmux(self, *args, check=True):
        return subprocess.run(['tmux', '-S', str(self.home / 'socket'), '-f', '/dev/null', *args],
                              text=True, env=self.env, cwd=self.home, stdout=subprocess.PIPE,
                              check=check, timeout=10).stdout

    def wait_screen(self, text, present=True, timeout=10):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            screen = self.tmux('capture-pane', '-p')
            if (text in screen) == present:
                return
            time.sleep(0.08)
        self.fail(f'Expected presence of {text!r} to be {present} on screen\n{screen}')

    def overlay(self, command, title):
        self.tmux('send-keys', command, 'Enter')
        self.wait_screen(title)
        self.tmux('send-keys', 'Escape')
        self.wait_screen(title, False)

    def test_screen(self):
        self.tmux('new-session', '-d', '-x', '120', '-y', '36', CLIENT, 'chat', '-b', self.bot)
        self.addCleanup(self.tmux, 'kill-server', check=False)
        self.tmux('set-option', '-w', 'remain-on-exit', 'on')
        self.wait_screen(self.name + ' ·')
        attachment = self.home / 'check.txt'
        attachment.write_text('Arithmetic test')
        # A pasted path can arrive separately from the command prefix.
        self.tmux('send-keys', '-l', '/attach ')
        self.wait_screen('› /attach')
        self.tmux('send-keys', '-l', str(attachment))
        self.wait_screen('y attach')
        self.tmux('send-keys', 'Enter')
        self.wait_screen('[check.txt ✓]')
        question = 'Return just the result of 623 plus 51.'
        self.tmux('send-keys', '-l', question)
        self.wait_screen(question)
        self.tmux('send-keys', 'Enter')
        self.wait_screen('[check.txt]', timeout=5)
        self.wait_screen('674', timeout=120)
        self.wait_screen('tok/s')
        self.tmux('send-keys', '/rename Copper', 'Enter')
        self.wait_screen('Copper')
        self.check_menus()
        self.check_memory()
        self.check_edit()
        self.check_history()
        self.check_temporary()
        self.quit_screen()

    def check_menus(self):
        for command, title in [
                ('/help', 'Help › '), ('/shortcuts', 'Ctrl-N new chat'),
                ('/theme', 'try a theme'), ('/model', 'Model of this chat'),
                ('/effort', 'Thinking in this chat'), ('/settings', 'Edit ' + self.name),
                ('/bot', 'Switch bot'), ('/newbot', 'Create bot makes it'),
                ('/browser', 'Browser sends'),
                ('/vault', 'Saved logins'), ('/skills', 'Skills'), ('/prompts', 'Prompts'),
                ('/files', 'Files: /'), ('/tasks', 'Scheduled tasks'),
                ('/shares', 'Shared links'), ('/rename', 'Name of this chat')]:
            self.overlay(command, title)

    def check_memory(self):
        self.tmux('send-keys', '/mem', 'Enter')
        self.wait_screen('remembers')
        self.tmux('send-keys', 'Enter')
        self.wait_screen('Ctrl-S saves')
        self.tmux('send-keys', 'rememberCopper', 'Enter', 'C-s')
        self.wait_screen('Saved · MEMORY.md')
        self.tmux('send-keys', 'Escape')
        self.wait_screen('remembers')
        self.tmux('send-keys', 'Escape')
        self.wait_screen('remembers', False)
        self.assertIn('rememberCopper', self.cli('memory', self.bot))

    def check_edit(self):
        """Alt-E picks a sent message, Esc gives the box back, and only sending makes the branch."""
        chats = self.cli('chats', self.bot)
        self.tmux('send-keys', '-l', 'half a thought')
        self.wait_screen('› half a thought')
        self.tmux('send-keys', 'M-e')
        self.wait_screen('Edit your message 1 of 1')
        self.tmux('send-keys', 'Enter')
        self.wait_screen('Editing a sent message')
        self.wait_screen('› Return just the result of 623 plus 51.')
        self.tmux('send-keys', 'Escape')
        self.wait_screen('› half a thought')
        self.assertEqual(chats, self.cli('chats', self.bot))
        self.tmux('send-keys', 'M-e')
        self.wait_screen('Edit your message 1 of 1')
        self.tmux('send-keys', 'Enter')
        self.wait_screen('Editing a sent message')
        self.wait_screen('[check.txt ✓]')
        self.tmux('send-keys', '-l', ' Then add 1000 to it.')
        self.wait_screen('Then add 1000')
        self.tmux('send-keys', 'Enter')
        self.wait_screen('Editing a sent message', False)
        self.wait_screen('1674', timeout=120)
        self.wait_screen('tok/s')
        self.wait_screen('half a thought', False)  # the draft stayed with the old chat
        self.assertEqual(len(chats.splitlines()) + 1, len(self.cli('chats', self.bot).splitlines()))

    def check_history(self):
        self.tmux('send-keys', 'C-k')
        self.wait_screen('Ctrl-T new temporary chat')
        self.tmux('send-keys', 'Escape')
        self.wait_screen('Ctrl-T new temporary chat', False)
        self.tmux('resize-window', '-x', '36', '-y', '9')
        self.wait_screen('674')
        self.tmux('resize-window', '-x', '120', '-y', '36')
        self.wait_screen('Copper')
        self.tmux('send-keys', 'C-r', '623')
        self.wait_screen('Copper: Return')
        self.tmux('send-keys', 'Escape')
        self.wait_screen('Copper: Return', False)
        self.tmux('send-keys', '/clear', 'Enter')
        self.wait_screen('Conversation cleared')
        self.tmux('send-keys', 'C-z')
        self.wait_screen('674')

    def check_temporary(self):
        self.tmux('send-keys', '/temp', 'Enter')
        self.wait_screen('Temporary chat · not saved')
        self.overlay('/temps', 'temporary chats (')
        self.tmux('send-keys', '/share', 'Enter')
        self.wait_screen('temporary chat cannot be shared')
        self.tmux('send-keys', '/end', 'Enter')
        self.wait_screen('End this temporary chat?')
        self.tmux('send-keys', 'y')
        self.wait_screen('Temporary chat · not saved', False)

    def quit_screen(self):
        self.tmux('send-keys', '/quit', 'Enter')
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            status = self.tmux('display-message', '-p', '#{pane_dead_status}').strip()
            if status:
                self.assertEqual(status, '0')
                return
            time.sleep(0.1)
        self.fail('Terminal did not exit after /quit')


if __name__ == '__main__':
    unittest.main()
