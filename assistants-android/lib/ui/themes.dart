/// The app's themes: which one is worn, and the Material colours made
/// from a theme's roles. The themes themselves are the shared list
/// (theme_table.dart, from testdata/themes.json): the same names and
/// colours as in the web UI and the terminal client.
library;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import 'theme_table.dart';

/// The logo's blue: the seed of the colours of Light and Dark.
const brandColor = Color(0xFF4F6BED);

/// "System": the phone's light or dark setting chooses.
const systemTheme = 'system';

/// The theme called [name]; null for "system" and for a name the app
/// does not have (a newer server's).
AppTheme? findTheme(Object? name) {
  for (final t in appThemes) {
    if (t.name == name) return t;
  }
  return null;
}

/// What the person chose: a theme, or "system" with the theme to wear
/// when the phone is light and the one when it is dark.
class ThemeChoice {
  const ThemeChoice({this.theme = systemTheme, this.light = 'light', this.dark = 'dark'});

  final String theme;
  final String light;
  final String dark;

  /// From the server's settings or the phone's copy of them. Anything
  /// unknown falls back to its default, so that a theme only a newer
  /// client has leaves this one usable.
  factory ThemeChoice.from(Object? theme, Object? light, Object? dark) => ThemeChoice(
        theme: theme == systemTheme || findTheme(theme) != null ? '$theme' : systemTheme,
        light: findTheme(light)?.dark == false ? '$light' : 'light',
        dark: findTheme(dark)?.dark == true ? '$dark' : 'dark',
      );

  /// As PUT /api/settings takes it.
  Map<String, String> toJson() => {'theme': theme, 'theme_light': light, 'theme_dark': dark};

  /// The theme worn on a phone that is [platform].
  AppTheme resolve(Brightness platform) =>
      findTheme(theme) ?? findTheme(platform == Brightness.dark ? dark : light) ?? appThemes.first;

  /// "Cyber", or "System (Paper / Midnight)".
  String get label {
    final named = findTheme(theme);
    if (named != null) return named.label;
    return 'System (${findTheme(light)?.label ?? light} / ${findTheme(dark)?.label ?? dark})';
  }

  @override
  bool operator ==(Object other) =>
      other is ThemeChoice && other.theme == theme && other.light == light && other.dark == dark;

  @override
  int get hashCode => Object.hash(theme, light, dark);
}

/// Reads what follows `/theme`: a theme's name or label ("cyber",
/// "Retro Future"), or "system" with up to two themes ("system paper
/// midnight"). Null when it names no theme; [now] gives what stays.
ThemeChoice? parseThemeChoice(String words, ThemeChoice now) {
  String key(String s) => s.toLowerCase().replaceAll(RegExp(r'[\s_]+'), '-');
  AppTheme? named(String s) {
    for (final t in appThemes) {
      if (t.name == key(s) || key(t.label) == key(s)) return t;
    }
    return null;
  }

  final whole = named(words.trim());
  if (whole != null) return ThemeChoice(theme: whole.name, light: now.light, dark: now.dark);
  final parts = words.trim().split(RegExp(r'\s+'));
  if (parts.first.toLowerCase() != systemTheme || parts.length > 3) return null;
  var light = now.light, dark = now.dark;
  for (final p in parts.skip(1)) {
    final t = named(p);
    if (t == null) return null;
    t.dark ? dark = t.name : light = t.name;
  }
  return ThemeChoice(light: light, dark: dark);
}

/// Black or white, whichever reads better on [c] (WCAG contrast: the
/// two are equal at a luminance of about 0.18).
Color _on(Color c) => c.computeLuminance() > 0.179 ? const Color(0xFF000000) : const Color(0xFFFFFFFF);

/// The Material 3 colours of a theme, role by role.
ColorScheme schemeOf(AppTheme t) {
  final c = t.colors;
  return ColorScheme(
    brightness: t.dark ? Brightness.dark : Brightness.light,
    primary: c.accent,
    onPrimary: c.accentText,
    primaryContainer: c.userBubble,
    onPrimaryContainer: c.text,
    secondary: c.accent,
    onSecondary: c.accentText,
    secondaryContainer: c.selection,
    onSecondaryContainer: c.text,
    tertiary: c.link,
    onTertiary: _on(c.link),
    tertiaryContainer: c.raised,
    onTertiaryContainer: c.text,
    error: c.danger,
    onError: _on(c.danger),
    errorContainer: Color.alphaBlend(c.danger.withValues(alpha: 0.18), c.surface),
    onErrorContainer: c.text,
    surface: c.background,
    onSurface: c.text,
    onSurfaceVariant: c.muted,
    surfaceDim: c.background,
    surfaceBright: c.surface,
    surfaceContainerLowest: c.background,
    surfaceContainerLow: c.surface,
    surfaceContainer: c.surface,
    surfaceContainerHigh: c.raised,
    surfaceContainerHighest: c.raised,
    outline: c.muted,
    outlineVariant: c.border,
    inverseSurface: c.text,
    onInverseSurface: c.background,
    inversePrimary: c.accent,
    surfaceTint: Colors.transparent, // the theme's own surfaces, not tinted ones
    shadow: const Color(0xFF000000),
    scrim: const Color(0xFF000000),
  );
}

/// The app's look in [t]. Light and Dark are what they always were
/// (Material's colours from the logo's blue); every other theme is
/// made from its roles.
ThemeData themeData(AppTheme t) {
  final brightness = t.dark ? Brightness.dark : Brightness.light;
  if (t.name == 'light' || t.name == 'dark') {
    return ThemeData(colorSchemeSeed: brandColor, brightness: brightness, useMaterial3: true);
  }
  final scheme = schemeOf(t);
  final c = t.colors;
  return ThemeData(
    colorScheme: scheme,
    useMaterial3: true,
    scaffoldBackgroundColor: c.background,
    canvasColor: c.background,
    dividerColor: c.border,
    appBarTheme: AppBarTheme(backgroundColor: c.surface, foregroundColor: c.text, surfaceTintColor: Colors.transparent),
    drawerTheme: DrawerThemeData(backgroundColor: c.surface),
    bottomSheetTheme: BottomSheetThemeData(backgroundColor: c.surface, surfaceTintColor: Colors.transparent),
    dialogTheme: DialogThemeData(backgroundColor: c.surface, surfaceTintColor: Colors.transparent),
    cardTheme: CardThemeData(color: c.surface, surfaceTintColor: Colors.transparent),
    textSelectionTheme:
        TextSelectionThemeData(cursorColor: c.accent, selectionColor: c.selection, selectionHandleColor: c.accent),
    snackBarTheme: SnackBarThemeData(
        backgroundColor: c.raised, contentTextStyle: TextStyle(color: c.text), actionTextColor: c.accent),
  );
}

/// The colours of the status bar and of the navigation bar under the
/// app: the theme's, with icons that can be read on them.
SystemUiOverlayStyle systemBars(ThemeData theme) {
  final dark = theme.brightness == Brightness.dark;
  final icons = dark ? Brightness.light : Brightness.dark;
  return SystemUiOverlayStyle(
    statusBarColor: Colors.transparent, // the app bar shows through
    statusBarIconBrightness: icons,
    statusBarBrightness: dark ? Brightness.dark : Brightness.light,
    systemNavigationBarColor: theme.scaffoldBackgroundColor,
    systemNavigationBarIconBrightness: icons,
    systemNavigationBarDividerColor: theme.scaffoldBackgroundColor,
  );
}
