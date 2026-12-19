package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strconv"
	"syscall"
	"time"

	"math/rand/v2"
)

// pandocFormats names the input format for pandoc, which cannot tell
// it from a file name when the document comes on its standard input.
var pandocFormats = map[string]string{".docx": "docx", ".odt": "odt", ".epub": "epub", ".rtf": "rtf", ".html": "html", ".htm": "html"}

// converter returns the command that turns a document of this kind,
// read from its standard input, into text on its standard output.
func converter(ctx context.Context, ext string) (*exec.Cmd, error) {
	if ext == ".pdf" {
		return exec.CommandContext(ctx, "pdftotext", "-layout", "-", "-"), nil
	}
	if format, ok := pandocFormats[ext]; ok {
		return exec.CommandContext(ctx, "pandoc", "--sandbox", "-f", format, "-t", "plain", "--wrap=none"), nil
	}
	return nil, fmt.Errorf("no converter for %s", ext)
}

// convert turns an uploaded document into text the bot can read. The
// parsers (poppler, pandoc) run here, in the container without secrets,
// because a document from outside is exactly what parsers get exploited
// with. They get the document and the place for the text as two open
// files and nothing else: they run under a uid of their own that owns
// nothing, not as the bot whose document it is and not as the runner,
// one at a time, and whatever they leave running is killed after each.
func (p place) convert(from, to string) error {
	cmd, cancel, err := p.converterFor(from)
	if err != nil {
		return err
	}
	defer cancel()
	tmp := to + ".tmp-" + strconv.FormatUint(rand.Uint64(), 36)
	var in, out *os.File
	err = p.s.sw.as(p.who, func() (err error) {
		if in, err = p.root.OpenFile(from, os.O_RDONLY|syscall.O_NONBLOCK, 0); err != nil {
			return err
		}
		if st, err := in.Stat(); err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file", from)
		}
		if err := p.root.MkdirAll(path.Dir(to), 0o755); err != nil {
			return err
		}
		out, err = p.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		return err
	})
	if in != nil {
		defer in.Close()
	}
	if err != nil {
		return err
	}
	err = p.s.sandboxed(cmd, in, out)
	out.Close()
	return p.s.sw.as(p.who, func() error {
		if err != nil {
			_ = p.root.Remove(tmp)
			return err
		}
		return p.root.Rename(tmp, to)
	})
}

func (p place) converterFor(from string) (*exec.Cmd, context.CancelFunc, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	cmd, err := converter(ctx, path.Ext(from))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return cmd, cancel, nil
}

// sandboxed runs a document parser between two open files, as the
// converters' uid.
func (s *Server) sandboxed(cmd *exec.Cmd, in, out *os.File) error {
	s.convertMu.Lock()
	defer s.convertMu.Unlock()
	stderr := &tailBuffer{max: 300}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, stderr
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "LANG=C.UTF-8"}
	if s.sw.on {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: ConvertUID, Gid: ConvertUID}}
		// The next document is another bot's: nothing of this run may
		// still be there to look at it.
		defer func() { _ = s.sw.signal(ConvertUID, -1, syscall.SIGKILL) }()
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %v: %s", cmd.Path, err, stderr.String())
	}
	return nil
}
