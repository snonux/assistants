/// Choosing the app's theme: the sheet behind "Theme" in the settings
/// and behind /theme. A tap on a theme wears it at once, as a preview;
/// "Use" keeps it, anything else puts back what was worn before.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'theme_table.dart';
import 'themes.dart';

/// Shows the sheet. The chosen theme is kept on the phone and on the
/// server; a server that did not take it is said once.
Future<void> pickTheme(BuildContext context, WidgetRef ref) async {
  final messenger = ScaffoldMessenger.of(context);
  final notifier = ref.read(themeProvider.notifier);
  final before = ref.read(themeProvider);
  final chosen = await showModalBottomSheet<ThemeChoice>(
    context: context,
    isScrollControlled: true,
    showDragHandle: true,
    builder: (_) => const _ThemeSheet(),
  );
  if (chosen == null) return notifier.preview(before); // closed: what was worn before
  final error = await notifier.set(chosen);
  if (error != null) {
    messenger.showSnackBar(SnackBar(content: Text('Not saved on the server ($error). It applies on this phone only.')));
  }
}

/// Keeps [choice] (from `/theme <name>`); what the server said against
/// it, or null.
Future<String?> setTheme(WidgetRef ref, ThemeChoice choice) => ref.read(themeProvider.notifier).set(choice);

class _ThemeSheet extends ConsumerWidget {
  const _ThemeSheet();

  /// "When the phone is light" or dark: the themes of that kind.
  Future<void> _pickFor(BuildContext context, WidgetRef ref, {required bool dark}) async {
    final now = ref.read(themeProvider);
    final picked = await showDialog<String>(
      context: context,
      builder: (context) => SimpleDialog(
        title: Text(dark ? 'When the phone is dark' : 'When the phone is light'),
        children: [
          for (final t in appThemes.where((t) => t.dark == dark))
            ListTile(
              leading: ThemeSwatch(t),
              title: Text(t.label),
              trailing: t.name == (dark ? now.dark : now.light) ? const Icon(Icons.check) : null,
              onTap: () => Navigator.pop(context, t.name),
            ),
        ],
      ),
    );
    if (picked == null) return;
    ref
        .read(themeProvider.notifier)
        .preview(ThemeChoice(light: dark ? now.light : picked, dark: dark ? picked : now.dark));
  }

  /// Under "System": the theme it wears when the phone is light, or dark.
  Widget _systemRow(BuildContext context, WidgetRef ref, String when, String name, {required bool dark}) => ListTile(
        contentPadding: const EdgeInsets.only(left: 72, right: 16),
        title: Text('$when: ${findTheme(name)?.label ?? name}'),
        trailing: const Icon(Icons.chevron_right),
        onTap: () => unawaited(_pickFor(context, ref, dark: dark)),
      );

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final now = ref.watch(themeProvider);
    final system = now.theme == systemTheme;
    void wear(String theme) =>
        ref.read(themeProvider.notifier).preview(ThemeChoice(theme: theme, light: now.light, dark: now.dark));
    return SafeArea(
      child: SizedBox(
        height: MediaQuery.sizeOf(context).height * 0.8,
        child: Column(children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
            child: Row(children: [
              Expanded(child: Text('Theme', style: Theme.of(context).textTheme.titleMedium)),
              TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
              FilledButton(onPressed: () => Navigator.pop(context, now), child: const Text('Use')),
            ]),
          ),
          Expanded(
            child: ListView(children: [
              ListTile(
                selected: system,
                leading: const Icon(Icons.brightness_auto_outlined),
                title: const Text('System'),
                subtitle: const Text('Follows the phone\'s light or dark setting.'),
                trailing: system ? const Icon(Icons.check) : null,
                onTap: () => wear(systemTheme),
              ),
              if (system) _systemRow(context, ref, 'When light', now.light, dark: false),
              if (system) _systemRow(context, ref, 'When dark', now.dark, dark: true),
              for (final t in appThemes)
                ListTile(
                  selected: now.theme == t.name,
                  leading: ThemeSwatch(t),
                  title: Text(t.label),
                  subtitle: Text(t.dark ? 'dark' : 'light'),
                  trailing: now.theme == t.name ? const Icon(Icons.check) : null,
                  onTap: () => wear(t.name),
                ),
            ]),
          ),
        ]),
      ),
    );
  }
}

/// A theme at a glance: its background with a stripe of its accent and
/// a dot of its text colour.
class ThemeSwatch extends StatelessWidget {
  const ThemeSwatch(this.theme, {super.key});
  final AppTheme theme;

  @override
  Widget build(BuildContext context) {
    final c = theme.colors;
    return ExcludeSemantics(
      child: Container(
        width: 40,
        height: 28,
        decoration: BoxDecoration(
            color: c.background, border: Border.all(color: c.border), borderRadius: BorderRadius.circular(6)),
        child: Row(mainAxisAlignment: MainAxisAlignment.spaceEvenly, children: [
          Container(width: 8, height: 8, decoration: BoxDecoration(color: c.text, shape: BoxShape.circle)),
          Container(width: 14, height: 8, decoration: BoxDecoration(color: c.accent, borderRadius: BorderRadius.circular(3))),
        ]),
      ),
    );
  }
}

/// "Theme" in the settings: what is worn, and the sheet to change it.
class ThemeSetting extends ConsumerWidget {
  const ThemeSetting({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) => Padding(
        padding: const EdgeInsets.only(top: 24),
        child: ListTile(
          contentPadding: EdgeInsets.zero,
          leading: const Icon(Icons.palette_outlined),
          title: const Text('Theme'),
          subtitle: Text('${ref.watch(themeProvider).label}. The same in the web UI; /theme in a chat.'),
          trailing: const Icon(Icons.chevron_right),
          onTap: () => unawaited(pickTheme(context, ref)),
        ),
      );
}
