package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// directInput reads the user's messages of a Direct chat.
type directInput struct {
	term *term.Terminal
}

func newDirectInput(in io.Reader, out io.Writer) *directInput {
	return &directInput{term: term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{&pasteReader{in: in}, out}, "› ")}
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
// break in it counts as pasted.
func (d *directInput) read(prompt string) (line string, pasted bool, err error) {
	d.term.SetPrompt(prompt)
	line, err = d.term.ReadLine()
	if errors.Is(err, term.ErrPasteIndicator) {
		err = nil
	}
	text := strings.ReplaceAll(line, pastedBreak, "\n")
	return text, text != line, err
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	// pastedBreak stands for a line break inside a paste. The line editor
	// has one line and would hand over every pasted line as a message of
	// its own, before the user pressed Enter. A visible sign can be edited
	// like any other. The price: a typed or pasted ↵ becomes a line break.
	pastedBreak = "↵"
)

// pasteReader puts pastedBreak in place of the line breaks between the
// marks of a bracketed paste, and passes everything else on.
type pasteReader struct {
	in      io.Reader
	raw     []byte // read, but perhaps the beginning of a mark
	out     []byte // ready for the line editor
	pasting bool
	cr      bool // the last pasted byte was CR: a LF after it is no second break
	err     error
}

func (r *pasteReader) Read(p []byte) (int, error) {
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
	n := copy(p, r.out)
	r.out = r.out[n:]
	return n, nil
}

// filter moves raw to out, but for a beginning of a mark at its end.
func (r *pasteReader) filter() {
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
		default:
			r.out = append(r.out, b)
		}
		r.cr = b == '\r'
	}
}
