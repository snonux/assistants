import 'package:assistants/chat/language.dart';
import 'package:assistants/chat/reader.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';

void main() {
  late FakeTts tts;
  late Reader reader;
  var settings = const ReadSettings();

  setUp(() {
    tts = FakeTts();
    settings = const ReadSettings();
    reader = Reader(tts, () => settings);
  });

  test('the speaker button reads the answer sentence by sentence, then is silent', () async {
    reader.toggle('a', '# Title\n\nOne. Two!\n\n```dart\nx\n```');
    expect(reader.isSpeaking('a'), isTrue);
    await settle();
    expect(tts.spoken, ['Title', 'One.', 'Two!', 'code block']);
    expect(reader.speaking, isNull);
  });

  test('a second tap stops; so does another answer starting', () async {
    tts.hold = true;
    reader.toggle('a', 'One. Two. Three.');
    await settle();
    expect(tts.spoken, ['One.']);
    reader.toggle('a', 'One. Two. Three.');
    await settle();
    expect(reader.speaking, isNull);
    expect(tts.spoken, ['One.'], reason: 'the rest is never said');

    reader.toggle('a', 'One. Two.');
    await settle();
    reader.toggle('b', 'Other.');
    await settle();
    expect(reader.isSpeaking('b'), isTrue);
    expect(tts.spoken.last, 'Other.');
  });

  test('a live answer is spoken as its sentences complete', () async {
    reader.feed('live', 'Hello the', done: false);
    await settle();
    expect(tts.spoken, isEmpty, reason: 'the only sentence may be half written');
    reader.feed('live', 'Hello there. How are', done: false);
    await settle();
    expect(tts.spoken, ['Hello there.']);
    expect(reader.isSpeaking('live'), isTrue, reason: 'more is to come');
    reader.feed('live', 'Hello there. How are you?', done: true);
    await settle();
    expect(tts.spoken, ['Hello there.', 'How are you?']);
    expect(reader.speaking, isNull);
  });

  test('a stopped live answer stays silent while it goes on', () async {
    reader.feed('live', 'One. Two. Thr', done: false);
    await settle();
    reader.stop();
    reader.feed('live', 'One. Two. Three. Four.', done: true);
    await settle();
    expect(tts.spoken, ['One.', 'Two.']);
    reader.feed('next', 'New answer. More', done: false);
    await settle();
    expect(tts.spoken.last, 'New answer.', reason: 'the next answer is read again');
  });

  test('losing the audio focus stops the reading', () async {
    tts.hold = true;
    reader.toggle('a', 'One. Two.');
    await settle();
    tts.interrupted!();
    await settle();
    expect(reader.speaking, isNull);
    expect(tts.spoken, ['One.']);
  });

  test('voice, language and rate come from the settings', () async {
    settings = const ReadSettings(rate: 1.5);
    reader.toggle('a', 'Das ist ein Satz und er ist nicht kurz.');
    await settle();
    expect(tts.languages, ['de'], reason: 'Automatic: the answer\'s language');
    expect(tts.rates, [1.5]);
    settings = const ReadSettings(voice: 'en-US|en-us-x-sfg');
    reader.toggle('b', 'Das ist ein Satz und er ist nicht kurz.');
    await settle();
    expect(tts.languages.last, 'en-US', reason: 'a chosen voice wins');
  });

  test('the language guess knows a few languages and says nothing when unsure', () {
    expect(guessLanguage('The weather is nice and it is not too cold for a walk.'), 'en');
    expect(guessLanguage('Das Wetter ist schön und es ist nicht zu kalt für einen Spaziergang.'), 'de');
    expect(guessLanguage('Le temps est beau et il ne fait pas trop froid pour une promenade dans le parc.'), 'fr');
    expect(guessLanguage('Времето е хубаво и не е твърде студено за разходка.'), 'bg');
    expect(guessLanguage('Погода хорошая, это был отличный день.'), 'ru');
    expect(guessLanguage('OK'), '');
    expect(guessLanguage('zxcv qwer asdf uiop hjkl'), '');
  });
}
