package cli

import (
	"fmt"
	"io"
	"os"
)

// runLogout forgets the stored password: `assistants logout`. The URL
// and the other settings stay, so `assistants login` only has to ask
// for the password again. The server keeps no session for a native
// client (the password travels with every request), so there is
// nothing to tell it.
//
// A password that does not come from the file cannot be forgotten
// here; saying so beats claiming to be signed out while the next
// command still gets in.
func runLogout(stdout io.Writer) error {
	cfg, err := readConfigFile()
	if err != nil {
		return err
	}
	lost, err := forgetDirect(directServer(cfg), cfg.URL, cfg.SecondaryURL)
	if err != nil {
		return err
	}
	if lost > 0 {
		fmt.Fprintf(stdout, "%d answers of Direct mode had not reached the server and are deleted.\n", lost)
	}
	had := cfg.Token != "" || cfg.BasicPass != ""
	cfg.Token, cfg.BasicPass = "", ""
	if had {
		// Written even when it came from the legacy JSON file: the TOML
		// file wins from now on, and it holds no password.
		if err := writeConfigFile(cfg); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Signed out: the password is no longer in", configFile())
	} else {
		fmt.Fprintln(stdout, "There was no stored password.")
	}
	if cfg.TokenCmd != "" {
		fmt.Fprintln(stdout, "password_cmd is still set there, so the next command asks it for the password again; remove that line to stay signed out.")
	}
	for _, env := range []string{"ASSISTANTS_PASSWORD", "ASSISTANTS_TOKEN"} {
		if os.Getenv(env) != "" {
			fmt.Fprintln(stdout, env, "is set in this shell and still signs you in; unset it to stay signed out.")
		}
	}
	return nil
}

// savePassword stores a password typed in the chat screen after the
// server refused the old one, so the next start does not ask again.
// With a password_cmd and no stored password the file is left alone:
// the user keeps the secret in a password manager on purpose, and a
// plain copy in the file would win over the command from then on. It
// reports whether it wrote.
func savePassword(password string) (bool, error) {
	cfg, err := readConfigFile()
	if err != nil {
		return false, err
	}
	if cfg.Token == "" && cfg.TokenCmd != "" {
		return false, nil
	}
	cfg.Token = password
	return true, writeConfigFile(cfg)
}
