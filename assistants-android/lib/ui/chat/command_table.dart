// The table below is the list of testdata/commands.json as far as it is
// this app's; a test compares the two. Change the fixture, this table
// and the tables of the other clients together.

/// One slash command the app runs itself.
class AppCommand {
  const AppCommand(
    this.name,
    this.group,
    this.does, {
    this.aliases = const [],
    this.args = '',
    this.level = 1,
    this.feature = '',
  });
  final String name;

  /// Other names that mean the same ("delete" for "clear").
  final List<String> aliases;

  /// What may follow the name, as the list shows it: "[name]".
  final String args;

  /// chat, bot, bots or app: the heading it is listed under.
  final String group;
  final String does;

  /// The API level the server needs for it, and the feature that must
  /// be switched on there ("shares", "temporary", "browser", "vault",
  /// "group"), if any.
  final int level;
  final String feature;

  /// "/theme [name]".
  String get usage => args.isEmpty ? '/$name' : '/$name $args';
}

/// The headings of the groups, in the order of the list.
const commandGroups = {
  'chat': 'This chat',
  'bot': 'This bot',
  'bots': 'All bots',
  'app': 'App',
};

/// The app's part of the slash commands all three clients share.
const appCommands = <AppCommand>[
  AppCommand('new', 'chat', 'Start a new chat'),
  AppCommand(
    'temp',
    'chat',
    'Start a temporary chat: nothing of it is kept on the server',
    level: 4,
    feature: 'temporary',
  ),
  AppCommand(
    'saved',
    'chat',
    'Back to this bot\'s saved chats, out of a temporary one (which stays open)',
    aliases: ['kept'],
    level: 4,
  ),
  AppCommand(
    'branches',
    'chat',
    'The tree of this chat\'s branches: go to any of them',
    aliases: ['tree'],
    level: 2,
    feature: 'branches',
  ),
  AppCommand(
    'clear',
    'chat',
    'Delete this chat and start a fresh one (it can be brought back)',
    aliases: ['delete'],
  ),
  AppCommand('rename', 'chat', 'Give this chat another name', args: '[name]'),
  AppCommand(
    'model',
    'chat',
    'The model of this chat; without one, the list to pick from',
    args: '[provider/id]',
  ),
  AppCommand(
    'effort',
    'chat',
    'How much the model reasons in this chat',
    aliases: ['thinking'],
    args: '[off|minimal|low|medium|high]',
  ),
  AppCommand('search', 'chat', 'Search the chats of this bot', args: '[words]'),
  AppCommand('export', 'chat', 'Save this chat as Markdown', level: 2),
  AppCommand(
    'share',
    'chat',
    'A public link to this chat',
    level: 2,
    feature: 'shares',
  ),
  AppCommand(
    'settings',
    'bot',
    'The settings of this bot: name, persona, model, picture, skills',
  ),
  AppCommand('mem', 'bot', 'What this bot remembers: read and edit its memory'),
  AppCommand(
    'tasks',
    'bot',
    'Scheduled tasks of this bot (all: of every bot)',
    aliases: ['schedules', 'scheduled', 'cron'],
    args: '[all]',
    level: 3,
  ),
  AppCommand(
    'browser',
    'bot',
    'The browser of this bot: on or off, what it may send without asking, its saved logins',
    args: '[on|off]',
    level: 6,
    feature: 'browser',
  ),
  AppCommand('files', 'bot', 'The files the bots have written'),
  AppCommand(
    'bot',
    'bots',
    'Switch to another bot; without a name, the list',
    args: '[name]',
  ),
  AppCommand('newbot', 'bots', 'Create a bot', args: '[name]'),
  AppCommand(
    'group',
    'bots',
    'The group chat: one room with all bots',
    feature: 'group',
  ),
  AppCommand('skills', 'bots', 'The skills: what the bots know how to do'),
  AppCommand('prompts', 'bots', 'The prompts: the bots\' own slash commands'),
  AppCommand(
    'shares',
    'bots',
    'The public links, to open or revoke them',
    level: 2,
    feature: 'shares',
  ),
  AppCommand(
    'vault',
    'bots',
    'Saved logins: the sites the bots may sign in to',
    aliases: ['logins'],
    level: 6,
    feature: 'vault',
  ),
  AppCommand(
    'temps',
    'bots',
    'The temporary chats that are open: go back to one, or end it',
    level: 4,
  ),
  AppCommand(
    'usage',
    'bots',
    'Today\'s requests, tokens, cost and pictures against the limits',
  ),
  AppCommand(
    'keys',
    'app',
    'The editor keys of the message box',
    args: '[standard|vi|helix]',
  ),
  AppCommand(
    'theme',
    'app',
    'The colours of this app; without a name, the list with a preview',
    args: '[name]',
  ),
  AppCommand('speak', 'app', 'Read answers aloud', args: '[on|off]'),
  AppCommand('sidebar', 'app', 'Hide or show the list of bots and chats'),
  AppCommand('server', 'app', 'The server this app talks to'),
  AppCommand('logout', 'app', 'Sign out on this device'),
  AppCommand('about', 'app', 'The version of this app and of the server'),
  AppCommand('help', 'app', 'All commands, with one line each', args: '[word]'),
];
