package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"git.buetow.org/assistants/internal/client"
)

// `assistants vault`: the saved logins of API level 6 (docs/API.md,
// "Browser and vault"). A password is never an argument: an argument
// lands in the shell's history and in the list of processes. It is
// asked for without echo, or read from a pipe, sent in the one request
// and kept nowhere on this machine. The server never gives one back.

const vaultUsage = `usage:
  assistants vault [list] [--json]         the saved logins: label, sites, user name (never a password)
  assistants vault add <label> --site https://example.org [--site …] [--user name] [--notes text]
      asks for the password without showing it; or pipe it in:
      pass show gazette | assistants vault add Gazette --site https://gazette.example --user ada
  assistants vault edit <label|id> [--label L] [--site … (replaces the list)] [--user U] [--notes N] [--new-password]
      --new-password asks for it (or reads it from a pipe); without it the stored one stays
  assistants vault rm <label|id> [--yes]   says which bots lose it, and asks
A bot uses a saved login only after you allowed it: assistants bots edit <bot> --vault-entries Label,…`

// textNoPasswordArg is the refusal of a password on the command line.
const textNoPasswordArg = "A password on the command line would land in the shell's history and in the list of processes, so --password is not taken. Leave it out: the command asks for the password without showing it, or reads it from a pipe (pass show x | assistants vault add …)."

// level6 connects and checks that the server has what 0.5.0 added.
func level6() (*client.Client, *client.Info, error) {
	c, err := connect()
	if err != nil {
		return nil, nil, err
	}
	info, err := c.Info()
	if err != nil {
		return nil, nil, err
	}
	if !info.Supports(6) {
		return nil, nil, client.ErrTooOld6
	}
	return c, info, nil
}

// passwordArg reports an argument that tries to hand over a password:
// --password, -password, --password=x, --pass, -p.
func passwordArg(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		return strings.HasPrefix(a, "-") && slices.Contains([]string{"password", "pass", "pw", "p", "secret"}, strings.ToLower(name))
	})
}

// vaultFlags are the fields of a saved login that add and edit set.
type vaultFlags struct {
	fs                 *flag.FlagSet
	label, user, notes string
	sites              stringList
	newPassword, yes   bool
	asJSON             bool
}

func newVaultFlags(cmd string, stderr io.Writer) *vaultFlags {
	v := &vaultFlags{fs: flag.NewFlagSet("vault "+cmd, flag.ContinueOnError)}
	v.fs.SetOutput(stderr)
	v.fs.Usage = func() { fmt.Fprintln(stderr, vaultUsage) }
	v.fs.StringVar(&v.label, "label", "", "edit: the new label")
	v.fs.Var(&v.sites, "site", "a site the login is for, like https://example.org (repeatable)")
	v.fs.StringVar(&v.user, "user", "", "the user name")
	v.fs.StringVar(&v.notes, "notes", "", "notes for yourself")
	v.fs.BoolVar(&v.newPassword, "new-password", false, "edit: ask for a new password")
	v.fs.BoolVar(&v.yes, "yes", false, "rm: do not ask")
	v.fs.BoolVar(&v.asJSON, "json", false, "list: print the server's entries as JSON")
	return v
}

// runVault is `assistants vault …`.
func runVault(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if passwordArg(args) {
		return usagef(textNoPasswordArg)
	}
	cmd := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	if !slices.Contains([]string{"list", "add", "edit", "rm"}, cmd) {
		return usagef(vaultUsage)
	}
	v := newVaultFlags(cmd, stderr)
	words, err := parseInterleaved(v.fs, args)
	if err != nil {
		return err
	}
	if (cmd == "list") != (len(words) == 0) || len(words) > 1 {
		return usagef(vaultUsage)
	}
	c, info, err := level6()
	if err != nil {
		return err
	}
	if off := info.VaultOff(); off != "" {
		return errors.New(off)
	}
	switch cmd {
	case "add":
		return vaultAdd(c, v, words[0], stdin, stdout, stderr)
	case "edit":
		return vaultEdit(c, v, words[0], stdin, stdout, stderr)
	case "rm":
		return vaultRemove(c, v, words[0], stdin, stdout)
	}
	return vaultList(c, v.asJSON, stdout)
}

func vaultList(c *client.Client, asJSON bool, stdout io.Writer) error {
	list, err := c.Vault()
	if err != nil {
		return err
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No saved logins. `assistants vault add <label> --site https://…` saves one.")
		return nil
	}
	for _, e := range list {
		fmt.Fprintf(stdout, "%s  %s  %s  %s  changed %s\n", oneLine(e.ID), oneLine(e.Label), oneLine(strings.Join(e.Origins, ", ")),
			oneLine(orDash(e.Username)), e.Updated.Local().Format("2006-01-02"))
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// readPassword asks for a password on a terminal without showing it,
// or takes the first line of a pipe as it is. It is not trimmed inside:
// a password may begin or end with a space.
func readPassword(label string, stdin io.Reader, stderr io.Writer) (string, error) {
	p := newPrompter(stdin, stderr)
	if p.fd < 0 {
		text, err := p.in.ReadString('\n')
		if err != nil && (err != io.EOF || text == "") {
			return "", errors.New("no password: type it when asked, or pipe it in")
		}
		return strings.TrimRight(text, "\r\n"), nil
	}
	fmt.Fprintf(stderr, "%s (not shown): ", label)
	data, err := term.ReadPassword(p.fd)
	fmt.Fprintln(stderr)
	return string(data), err
}

// warnPlainSites says, for a site that is not https, what that means.
// The server decides whether it takes the site; this is so that it is
// not taken unnoticed.
func warnPlainSites(sites []string, stderr io.Writer) {
	for _, s := range sites {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "http://") {
			fmt.Fprintf(stderr, "assistants: warning: %s is not https: the password is sent to that site without encryption\n", oneLine(s))
		}
	}
}

func vaultAdd(c *client.Client, v *vaultFlags, label string, stdin io.Reader, stdout, stderr io.Writer) error {
	label = strings.TrimSpace(label)
	if label == "" || len(v.sites) == 0 {
		return usagef("A saved login needs a label and at least one --site.\n" + vaultUsage)
	}
	warnPlainSites(v.sites, stderr)
	password, err := readPassword("Password for "+oneLine(label), stdin, stderr)
	if err != nil {
		return err
	}
	if password == "" {
		return errors.New("no password was given: nothing was saved")
	}
	sites := []string(v.sites)
	made, err := c.CreateVaultEntry(client.VaultChange{Label: &label, Origins: &sites, Username: &v.user, Notes: &v.notes, Password: &password})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s  Saved the login %s for %s. Allow it for a bot: assistants bots edit <bot> --vault-entries %q\n",
		oneLine(made.ID), oneLine(made.Label), oneLine(strings.Join(made.Origins, ", ")), made.Label)
	return nil
}

func vaultEdit(c *client.Client, v *vaultFlags, which string, stdin io.Reader, stdout, stderr io.Writer) error {
	list, err := c.Vault()
	if err != nil {
		return err
	}
	entry, err := client.PickVaultEntry(list, which)
	if err != nil {
		return err
	}
	var change client.VaultChange
	changed := v.newPassword
	v.fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "label":
			change.Label, changed = &v.label, true
		case "site":
			sites := []string(v.sites)
			warnPlainSites(sites, stderr)
			change.Origins, changed = &sites, true
		case "user":
			change.Username, changed = &v.user, true
		case "notes":
			change.Notes, changed = &v.notes, true
		}
	})
	if !changed {
		return usagef("Nothing to change: name a field.\n" + vaultUsage)
	}
	if v.newPassword {
		password, err := readPassword("New password for "+oneLine(entry.Label), stdin, stderr)
		if err != nil {
			return err
		}
		if password == "" {
			return errors.New("no password was given: the stored one was kept and nothing was changed")
		}
		change.Password = &password
	}
	saved, err := c.UpdateVaultEntry(entry.ID, change)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Saved the login %s.\n", oneLine(saved.Label))
	return nil
}

// vaultUsers names the bots that may use an entry.
func vaultUsers(c *client.Client, id string) ([]string, error) {
	list, err := c.Bots()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, b := range list {
		if slices.Contains(b.Vault, id) {
			names = append(names, oneLine(b.Name))
		}
	}
	return names, nil
}

func vaultRemove(c *client.Client, v *vaultFlags, which string, stdin io.Reader, stdout io.Writer) error {
	list, err := c.Vault()
	if err != nil {
		return err
	}
	entry, err := client.PickVaultEntry(list, which)
	if err != nil {
		return err
	}
	users, err := vaultUsers(c, entry.ID)
	if err != nil {
		return err
	}
	loses := "No bot uses it."
	if len(users) > 0 {
		loses = "These bots lose it: " + strings.Join(users, ", ") + "."
	}
	if !v.yes {
		answer, err := newPrompter(stdin, stdout).line(fmt.Sprintf("Delete the saved login %s? %s [y/N]", oneLine(entry.Label), loses), "")
		if err != nil && err != io.EOF {
			return err
		}
		if a := strings.ToLower(answer); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "not deleted")
			return nil
		}
	}
	if err := c.DeleteVaultEntry(entry.ID); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Deleted the saved login %s. %s\n", oneLine(entry.Label), loses)
	return nil
}

// ---- assistants confirm ----

const confirmUsage = `usage:
  assistants confirm <bot> <chat|last>            list pending approvals, including email drafts
  assistants confirm <bot> <chat|last> yes|no [--id ID]    answer the oldest or the named request
  Email approval requires yes --id ID for the exact draft you reviewed.`

// runConfirm is `assistants confirm`: the answer to what a bot's
// browser asks before it sends something, for a run that nobody sits
// in front of (`assistants ask` in a script prints this command).
func runConfirm(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("confirm", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, confirmUsage) }
	id := fs.String("id", "", "the question to answer (required to approve an email)")
	words, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	answer := ""
	if len(words) == 3 {
		answer, words = strings.ToLower(words[2]), words[:2]
		if answer != "yes" && answer != "no" {
			return usagef(`The answer is "yes" or "no".` + "\n" + confirmUsage)
		}
	}
	c, _, err := level6()
	if err != nil {
		return err
	}
	botID, chatID, err := botAndChat(c, words, confirmUsage)
	if err != nil {
		return err
	}
	list, err := c.Confirmations(botID, chatID)
	if err != nil {
		return err
	}
	if answer == "" {
		return printConfirmations(list, stdout)
	}
	return answerConfirmation(c, botID, chatID, list, *id, answer == "yes", stdout)
}

func printConfirmations(list []client.Confirmation, stdout io.Writer) error {
	if len(list) == 0 {
		fmt.Fprintln(stdout, "Nothing is waiting for an answer in this chat.")
		return nil
	}
	for _, q := range list {
		fmt.Fprintf(stdout, "%s  (id %s)\n", q.Title(), q.ID)
		for _, row := range confirmLines(q, time.Now()) {
			fmt.Fprintln(stdout, "  "+row)
		}
	}
	fmt.Fprintln(stdout, "Append yes or no and --id ID to answer a specific request. Email approval requires the ID.")
	return nil
}

// confirmLines is a question as lines of text: where to, what, and
// how long it waits. The strings are a page's; they were made
// printable when the question was read (client.Confirmation.Clean).
func confirmLines(q client.Confirmation, now time.Time) []string {
	lines := []string{"To: " + q.Origin()}
	lines = append(lines, q.Body()...)
	if left := q.ExpiresAt.Sub(now); !q.ExpiresAt.IsZero() && left > 0 {
		lines = append(lines, "Waits for another "+left.Round(time.Second).String()+".")
	}
	return lines
}

func answerConfirmation(c *client.Client, botID, chatID string, list []client.Confirmation, id string, yes bool, stdout io.Writer) error {
	var q *client.Confirmation
	for i := range list {
		if id == "" || list[i].ID == id {
			q = &list[i]
			break
		}
	}
	if q == nil {
		return errors.New(client.ConfirmGone)
	}
	if yes && q.Kind == "mail" && id == "" {
		return errors.New("review the email and pass --id with its confirmation ID")
	}
	err := c.AnswerConfirmation(botID, chatID, q.ID, yes)
	if client.IsConfirmationGone(err) {
		return errors.New(client.ConfirmGone)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, q.Outcome(map[bool]string{true: "yes", false: "no"}[yes]))
	return nil
}
