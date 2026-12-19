# speechText(markdown) → sentences

`speech_cases.json` is run by the web UI (TypeScript), the Android app
(Dart) and the terminal client (Go): the three must read an answer
aloud the same way. The reference is `web/src/speech.ts`. The rules:

**Lines.** `\r\n` and `\r` are `\n`. From every line the quote marks
are removed first (`^( {0,3}> ?)+`). Then, line by line, the first that
fits:

1. A blank line ends the paragraph.
2. A fence (`^ {0,3}(```+|~~~+)(.*)$`, the rest trimmed is the language
   and matches `^[\w+#.-]*$`) ends the paragraph and runs to its
   closing fence (same character, at least as many, no language) or the
   end of the text. It says `picture` when the language is `svg`, or
   when the language is `xml`, `html` or none and the trimmed content
   starts with `<svg`, or with `<?xml` and holds `<svg`, and ends with
   `</svg>` (languages compared in lower case); otherwise `code block`.
3. A heading (`^ {0,3}#{1,6}\s+(.*)$`, trailing `#` and spaces removed)
   ends the paragraph and is ONE sentence: cleaned, not split.
4. A rule (`^ {0,3}([-*_])(\s*\1){2,}\s*$`) ends the paragraph, says
   nothing.
5. A list item (`^\s*([-*+]|\d{1,9}[.)])\s+(.*)$`) ends the paragraph
   and starts a new one with its text, without a task mark
   (`^\[[ xX]\]\s+`). The lines after it continue it like any paragraph.
6. A table: the line holds `|` and the next line is a separator (it
   holds `-`; trimmed, without one leading and one trailing `|`, every
   cell trimmed is `^:?-+:?$`). It ends the paragraph and takes the
   following lines that are not blank and hold `|` as rows. It says
   `Table, N rows` (`Table, 1 row`), the head not counted.
7. Anything else joins the paragraph.

**A paragraph** is its lines joined by one space, cleaned, then split.

**Cleaning**, in this order:

1. `!?\[text\](address)` becomes `text` (the text has no `]` and at
   most 1000 characters; the address has no spaces and may hold one
   level of parentheses; an optional `"title"` after it):
   `!?\[([^\]]{0,1000})\]\((?:[^()\s]|\([^()\s]*\))*(?:\s+"[^"]*")?\s*\)`.
2. `<[A-Za-z/][^<>]*>` (HTML tags, autolinks) becomes a space.
3. Bare URLs are removed: `https?://[^\s<>]*[^\s<>.,;:!?)\]"']`.
4. Empty `()` and `[]` (spaces inside allowed) are removed.
5. Every `` ` `` and `*` and every `~~` is removed; a `_` is removed
   unless the characters on both sides are letters or digits.
6. Emojis are removed: U+1F000–1FAFF, U+2300–23FF, U+2600–27BF,
   U+2B00–2BFF, U+FE00–FE0F, U+200D, U+20E3, U+E0020–E007F.
7. Runs of white space become one space; then the space before one of
   `.,;:!?` is removed when white space or the end follows that mark
   (`done .` is `done.`, but ` ./...` stays); the ends are trimmed.

**Splitting.** A sentence ends after a run of `.`, `!`, `?`, `…`
followed by any of `"')]”’»`, when white space follows and the next
character after it is not a lowercase letter (Unicode `Ll`), or at the
end of the text. There is no list of abbreviations. A sentence (or
heading) without a letter or digit (Unicode `L`, `N`) is dropped.

A speaker cuts long sentences for its engine itself; that is not part
of this function.
