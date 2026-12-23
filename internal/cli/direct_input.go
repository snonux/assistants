package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// directInput reads the user's messages of a Direct chat.
type directInput struct {
	term  *term.Terminal
	keys  *keyReader
	leave bool // Ctrl-C or Ctrl-D on an empty line
}

func newDirectInput(in io.Reader, out io.Writer) *directInput {
	d := &directInput{keys: &keyReader{in: in}}
	d.term = term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{d.keys, out}, "› ")
	d.term.AutoCompleteCallback = d.control
	return d
}

// next reads one message from the user's terminal, which is raw only
// meanwhile: answers, shell commands and questions need the usual modes.
func (d *directInput) next(prompt string) (string, bool, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", false, err
	}
	defer term.Restore(fd, state)
	if w, h, err := term.GetSize(fd); err == nil {
		_ = d.term.SetSize(w, h)
	}
	d.term.SetBracketedPasteMode(true)
	defer d.term.SetBracketedPasteMode(false)
	return d.read(prompt)
}

// read is next without the terminal's modes. Text with a pasted line
// break in it counts as pasted. io.EOF means that the user wants to leave.
func (d *directInput) read(prompt string) (line string, pasted bool, err error) {
	d.term.SetPrompt(prompt)
	line, err = d.term.ReadLine()
	if errors.Is(err, term.ErrPasteIndicator) {
		err = nil
	}
	if d.leave {
		d.leave = false
		return "", false, io.EOF
	}
	text := strings.ReplaceAll(line, pastedBreak, "\n")
	return text, text != line, err
}

// control handles Ctrl-C and Ctrl-D. The line editor answers both with the
// same io.EOF, Ctrl-C also when there is text, and a chat that lives only
// in memory must not end on the key that clears a line everywhere else.
// Both end the line with an Enter, so that the editor starts a fresh one.
func (d *directInput) control(line string, pos int, key rune) (string, int, bool) {
	switch {
	case key == keyInterrupt || key == keyDelete && line == "":
		d.leave = line == ""
		d.keys.out = append([]byte("\r"), d.keys.out...)
		return "", 0, true
	case key == keyDelete:
		_, size := utf8.DecodeRuneInString(line[pos:])
		return line[:pos] + line[pos+size:], pos, true
	}
	return "", 0, false
}

const (
	// Private-use characters carry the two keys past the line editor,
	// which would act on the real ones itself.
	keyInterrupt = '\uE003'
	keyDelete    = '\uE004'

	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	// pastedBreak stands for a line break inside a paste. The line editor
	// has one line and would hand over every pasted line as a message of
	// its own, before the user pressed Enter. A visible sign can be edited
	// like any other. The price: a typed or pasted ↵ becomes a line break.
	pastedBreak = "↵"
)

// keyReader puts pastedBreak in place of the line breaks between the
// marks of a bracketed paste, renames Ctrl-C and Ctrl-D outside of it,
// and passes everything else on.
type keyReader struct {
	in      io.Reader
	raw     []byte // read, but perhaps the beginning of a mark
	out     []byte // ready for the line editor
	pasting bool
	cr      bool // the last pasted byte was CR: a LF after it is no second break
	err     error
}

func (r *keyReader) Read(p []byte) (int, error) {
	for len(r.out) == 0 && r.err == nil {
		buf := make([]byte, 256)
		var n int
		n, r.err = r.in.Read(buf)
		r.raw = append(r.raw, buf[:n]...)
		r.filter()
	}
	if len(r.out) == 0 {
		// Later reads try again: the end of input (Ctrl-D in a cooked
		// terminal) need not be the last word.
		err := r.err
		r.err = nil
		return 0, err
	}
	// Hand over a renamed key alone: control may put an Enter behind it,
	// and at the end of a full buffer it would be cut in two.
	end := len(r.out)
	if i := bytes.IndexAny(r.out, string([]rune{keyInterrupt, keyDelete})); i > 0 {
		end = i
	} else if i == 0 {
		end = utf8.RuneLen(keyInterrupt)
	}
	n := copy(p, r.out[:end])
	r.out = r.out[n:]
	return n, nil
}

// filter moves raw to out, but for a beginning of a mark at its end.
func (r *keyReader) filter() {
	for len(r.raw) > 0 {
		mark := pasteStart
		if r.pasting {
			mark = pasteEnd
		}
		if bytes.HasPrefix(r.raw, []byte(mark)) {
			r.pasting, r.cr = !r.pasting, false
			r.out = append(r.out, mark...)
			r.raw = r.raw[len(mark):]
			continue
		}
		if r.err == nil && strings.HasPrefix(mark, string(r.raw)) {
			return // the rest of the mark may follow
		}
		b := r.raw[0]
		r.raw = r.raw[1:]
		switch {
		case r.pasting && b == '\n' && r.cr:
		case r.pasting && (b == '\r' || b == '\n'):
			r.out = append(r.out, pastedBreak...)
		case r.pasting && b == 0x1b:
			// The line editor would take it and the end mark behind it for
			// one unknown key, and stay in the paste.
		case !r.pasting && b == 3:
			r.out = utf8.AppendRune(r.out, keyInterrupt)
		case !r.pasting && b == 4:
			r.out = utf8.AppendRune(r.out, keyDelete)
		default:
			r.out = append(r.out, b)
		}
		r.cr = b == '\r'
	}
}
