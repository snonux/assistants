package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"

	"git.buetow.org/assistants/internal/client"
)

// Exit codes of the one-shot commands. Scripts rely on them, so they
// are part of the interface: `assistants ask` can be told apart a bad
// call, a bad token and a dead server without parsing messages.
const (
	exitOK          = 0
	exitError       = 1   // the request failed or the bot answered with an error
	exitUsage       = 2   // the command line is wrong
	exitAuth        = 3   // not signed in, or the server refused the credentials (401, 403)
	exitUnreachable = 4   // no connection to the server
	exitUnconfirmed = 5   // the bot asked to send a form or sign in and nobody answered in time
	exitTimeout     = 124 // --timeout ran out (the same code as timeout(1))
	exitInterrupted = 130 // Ctrl-C (128 + SIGINT)
)

// usageError is a mistake in the command line.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(msg string) error { return &usageError{msg: msg} }

var (
	errInterrupted = errors.New("interrupted")
	errTimeout     = errors.New("timed out")
	// errUnconfirmed ends an ask whose answer came, but without something
	// the prompt asked for: a confirmation ran out with nobody there. A
	// script must be able to tell that from a run that did everything.
	errUnconfirmed = errors.New("not confirmed: a confirmation waited and nobody answered in time")
)

// reportExit treats help as success and prints a command error before
// mapping it to the process exit code.
func reportExit(err error, stderr io.Writer) int {
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		fmt.Fprintln(stderr, "assistants:", client.Printable(err.Error()))
	}
	return exitCode(err)
}

// exitCode maps an error to the process exit code.
func exitCode(err error) int {
	var (
		usage  *usageError
		apiErr *client.Error
		netErr net.Error
	)
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &usage):
		return exitUsage
	case errors.Is(err, errInterrupted), errors.Is(err, context.Canceled):
		return exitInterrupted
	case errors.Is(err, errTimeout), errors.Is(err, context.DeadlineExceeded):
		return exitTimeout
	case errors.Is(err, errUnconfirmed):
		return exitUnconfirmed
	case errors.Is(err, errNotSignedIn):
		return exitAuth
	case errors.As(err, &apiErr):
		// IsAuth, not the bare status: 403 temporary_off is the server
		// making no temporary chats, not a refused password.
		if client.IsAuth(err) {
			return exitAuth
		}
		return exitError
	case errors.As(err, &netErr):
		return exitUnreachable
	}
	return exitError
}
