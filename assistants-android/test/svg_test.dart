import 'dart:convert';
import 'dart:io';

import 'package:assistants/chat/svg.dart';
import 'package:assistants/ui/chat/markdown_view.dart';
import 'package:assistants/ui/chat/svg_block.dart';
import 'package:flutter/material.dart';
import 'package:flutter_svg/flutter_svg.dart';
import 'package:flutter_test/flutter_test.dart';

import 'chat_test.dart' show openChat;
import 'harness.dart';

String fixture(String name) => File('test/fixtures/svg/$name.svg').readAsStringSync();

String fenced(String name, [String language = 'svg']) => '```$language\n${fixture(name)}```';

/// Compiles [svg] as the widget does; throws what the parser throws.
Future<void> compile(WidgetTester tester, String svg) async {
  await tester.runAsync(() => SvgStringLoader(svg).loadBytes(null));
}

void main() {
  group('which block is a picture', () {
    test('the svg fence, and xml, html or none by content', () {
      expect(isSvgBlock('svg', 'anything'), isTrue);
      expect(isSvgBlock('SVG', ''), isTrue);
      expect(isSvgBlock('xml', fixture('chart')), isTrue, reason: '<?xml … <svg … </svg>');
      expect(isSvgBlock('html', ' <svg></svg>\n'), isTrue);
      expect(isSvgBlock('', '<svg viewBox="0 0 1 1"></svg>'), isTrue);
      expect(isSvgBlock('xml', '<note>hi</note>'), isFalse);
      expect(isSvgBlock('', '<svg viewBox="0 0 1 1">'), isFalse, reason: 'not closed');
      expect(isSvgBlock('dart', '<svg></svg>'), isFalse);
    });

    test('a fence the answer has not closed is known, a closed one is not', () {
      expect(unclosedFence('Here:\n\n```svg\n<svg>\n<rect/>'), '<svg>\n<rect/>');
      expect(unclosedFence('```svg\n<svg></svg>\n```\n\nDone.'), isNull);
      expect(unclosedFence('~~~\na\n```\nb'), 'a\n```\nb', reason: 'another fence character does not close it');
      expect(unclosedFence('no code'), isNull);
    });
  });

  group('what is refused', () {
    test('entities and document types', () {
      final check = inspectSvg(fixture('entity_bomb'));
      expect(check.ok, isFalse);
      expect(check.refusal, contains('entities'));
    });

    test('huge <use> nesting', () {
      expect(inspectSvg(fixture('use_nesting')).refusal, contains('<use>'));
    });

    test('more than 5000 elements, and more than 512 KB', () {
      final many = '<svg xmlns="http://www.w3.org/2000/svg">${'<rect/>' * 5001}</svg>';
      expect(inspectSvg(many).refusal, contains('5000 elements'));
      final big = '<svg xmlns="http://www.w3.org/2000/svg"><desc>${'x' * (512 * 1024)}</desc></svg>';
      expect(inspectSvg(big).refusal, contains('512 KB'));
    });

    test('the plain samples pass', () {
      for (final name in ['icon', 'chart', 'no_xmlns', 'style_block', 'script', 'external_image']) {
        expect(inspectSvg(fixture(name)).ok, isTrue, reason: name);
      }
    });
  });

  group('cleaning', () {
    test('nothing that points outside survives', () {
      for (final name in ['external_image', 'style_block', 'script']) {
        final clean = inspectSvg(fixture(name)).svg;
        // The namespace declarations are names, not addresses to load.
        final rest = clean.replaceAll(RegExp(r'xmlns(:\w+)?="[^"]*"'), '');
        expect(rest, isNot(contains('http')), reason: name);
      }
    });

    test('fragments and embedded images stay', () {
      final clean = inspectSvg(fixture('external_image')).svg;
      expect(clean, contains('href="#dot"'));
      expect(clean, contains('data:image/png;base64,'));
      expect(clean, isNot(contains('data:text/html')));
      expect(cleanSvg('<svg><rect fill="url(#g)"/><rect fill="url(\'#h\')"/></svg>'), contains('url(#g)'));
      expect(cleanSvg('<svg><rect fill="url(\'#h\')"/></svg>'), contains("url('#h')"));
    });

    test('scripts and event handlers go', () {
      final clean = inspectSvg(fixture('script')).svg;
      expect(clean, isNot(contains('<script')));
      expect(clean, isNot(contains('alert')));
      expect(clean, contains('<rect'));
    });

    test('xmlns is added when missing, once', () {
      final clean = inspectSvg(fixture('no_xmlns')).svg;
      expect('xmlns="http://www.w3.org/2000/svg"'.allMatches(clean), hasLength(1));
      expect('xmlns='.allMatches(inspectSvg(fixture('icon')).svg), hasLength(1));
    });

    test('style, filter and foreignObject are noted as inexact', () {
      expect(inspectSvg(fixture('style_block')).inexact, isTrue);
      expect(inspectSvg('<svg><filter id="f"/></svg>').inexact, isTrue);
      expect(inspectSvg('<svg><foreignObject><p>x</p></foreignObject></svg>').inexact, isTrue);
      expect(inspectSvg(fixture('icon')).inexact, isFalse);
    });
  });

  test('the PNG is at most 2048 px on the long side; small drawings are enlarged', () {
    expect(pngSize(24, 24), (1024, 1024));
    expect(pngSize(320, 200), (1024, 640));
    expect(pngSize(4096, 1024), (2048, 512));
    expect(pngSize(1500, 1000), (1500, 1000));
    expect(pngSize(0, 0), (1024, 1024));
    expect(pngSize(100000, 1), (2048, 1));
  });

  test('the pictures of an answer are its drawable SVG blocks', () {
    final answer = 'A:\n\n${fenced('icon')}\n\nB:\n\n${fenced('entity_bomb')}\n\n```xml\n<note/>\n```\n\n${fenced('chart', 'xml')}';
    expect(svgPictures(answer), hasLength(2));
    expect(svgPictures('```svg\n<svg>'), isEmpty, reason: 'not closed yet');
  });

  testWidgets('every sample that passes the scan compiles with the renderer', (tester) async {
    for (final name in ['icon', 'chart', 'no_xmlns', 'style_block', 'script', 'external_image']) {
      await compile(tester, inspectSvg(fixture(name)).svg);
    }
  });

  testWidgets('an SVG block of a finished answer is a picture with its actions', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'draw');
    app.fake.answer(chat, 'Here you go:\n\n${fenced('chart', 'xml')}');
    await frames(tester);
    expect(find.byType(SvgPicture), findsOneWidget);
    expect(find.text('Show source'), findsOneWidget);
    expect(find.text(svgInexactNote), findsNothing);

    await tapAndWait(tester, find.text('Show source'));
    expect(find.byType(CodeBlock), findsOneWidget);
    expect(find.text('Hide source'), findsOneWidget);

    await tapAndWait(tester, find.text('Save SVG'));
    expect(utf8.decode(app.saver.saved['Sales-per-quarter.svg']!), contains('<svg'));
    await tapAndWait(tester, find.text('Save PNG'));
    expect(app.saver.saved.keys, contains('Sales-per-quarter.png'));
    await tapAndWait(tester, find.text('Share PNG'));
    expect(app.share.files.keys, ['Sales-per-quarter.png']);
  });

  testWidgets('while the block streams it is code; closed, it becomes the picture', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'draw');
    final svg = fixture('icon');
    app.fake.emit(chat, {
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': '```svg\n$svg'},
    });
    await frames(tester);
    expect(find.byType(SvgPicture), findsNothing, reason: 'the fence is still open');
    expect(find.byType(CodeBlock), findsOneWidget);
    app.fake.emit(chat, {
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': '```\n'},
    });
    await frames(tester);
    expect(find.byType(SvgPicture), findsOneWidget);
  });

  testWidgets('a refused SVG stays a code block with one line of why', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'draw');
    app.fake.answer(chat, fenced('entity_bomb'));
    await frames(tester);
    expect(find.byType(SvgPicture), findsNothing);
    expect(find.byType(CodeBlock), findsOneWidget);
    expect(find.textContaining('Not drawn: the SVG declares a document type or entities'), findsOneWidget);
  });

  testWidgets('an SVG the renderer cannot read falls back to code', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'draw');
    app.fake.answer(chat, '```svg\n<svg xmlns="http://www.w3.org/2000/svg"><g><rect width="1" height="1"></svg>\n```');
    await frames(tester, 12);
    expect(find.text(svgUnreadable), findsOneWidget);
    expect(find.byType(CodeBlock), findsOneWidget);
  });

  testWidgets('a style block gets the note; a tap shows the picture full screen', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'draw');
    app.fake.answer(chat, fenced('style_block'));
    await frames(tester);
    expect(find.text(svgInexactNote), findsOneWidget);
    await tapAndWait(tester, find.byType(SvgPicture));
    expect(find.byType(SvgView), findsOneWidget);
    expect(find.byType(InteractiveViewer), findsOneWidget);
  });
}
