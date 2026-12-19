package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/snonux/assistants/internal/bots"
	"github.com/snonux/assistants/internal/client"
)

// `assistants bots avatar <bot> --generate`: a profile picture from a
// prompt (docs/API.md, "Pictures"). Every generated picture is one of
// the day's cap and costs a few cents, so nothing here makes one
// without being asked: "again" is typed, never a default.

// openPreview hands a file to the desktop's viewer and does not wait.
// Tests replace it.
var openPreview = func(file string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	cmd := exec.Command(opener, file)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// generateAvatar makes a picture from the prompt (the server's
// suggestion when none is given) and, unless yes, shows the preview
// and asks before it becomes the bot's picture.
func generateAvatar(c *client.Client, bot *bots.Bot, prompt string, yes bool, stdin io.Reader, stdout io.Writer) error {
	if err := canGenerate(c); err != nil {
		return err
	}
	var err error
	if prompt = strings.TrimSpace(prompt); prompt == "" {
		if prompt, err = c.AvatarPrompt(bot.ID); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Prompt:", oneLine(prompt))
	}
	if yes {
		fmt.Fprintln(stdout, textMaking)
		preview, err := c.GenerateAvatar(bot.ID, prompt)
		if err != nil {
			return err
		}
		return useAvatar(c, bot, preview, stdout)
	}
	return previewAvatars(c, bot, prompt, newPrompter(stdin, stdout), stdout)
}

// canGenerate says why this server makes no picture from a prompt,
// nil when it does. `bots create --avatar-prompt` asks before it
// creates the bot.
func canGenerate(c *client.Client) error {
	info, err := c.Info()
	switch {
	case err != nil:
		return err
	case !info.Supports(3):
		return client.ErrTooOld3
	case !info.Images.Enabled:
		return errors.New("this server makes no pictures (it has no image model set up)")
	}
	return nil
}

const textMaking = "Making a picture… (3 to 20 seconds)"

// previewAvatars makes a picture, shows its preview and asks; "again"
// makes another from the same prompt. The preview files are removed
// at the end: they were for looking at, and the bot has the one used.
func previewAvatars(c *client.Client, bot *bots.Bot, prompt string, pr *prompter, stdout io.Writer) error {
	var files []string
	defer func() {
		for _, f := range files {
			_ = os.Remove(f)
		}
	}()
	for {
		fmt.Fprintln(stdout, textMaking)
		preview, err := c.GenerateAvatar(bot.ID, prompt)
		if err != nil {
			return err
		}
		file, err := savePreview(c, bot.ID, preview)
		if err != nil {
			return err
		}
		files = append(files, file)
		fmt.Fprintln(stdout, "Preview:", file)
		if pr.fd >= 0 {
			_ = openPreview(file) // only for a person at a terminal; the path is printed either way
		}
		answer, err := pr.line("Use this picture? [y/N/again]", "")
		if err != nil && err != io.EOF {
			return err
		}
		switch strings.ToLower(answer) {
		case "y", "yes":
			return useAvatar(c, bot, preview, stdout)
		case "a", "again":
			continue
		}
		fmt.Fprintln(stdout, "not changed")
		return nil
	}
}

// savePreview downloads a preview (a 256×256 PNG) into a temporary file.
func savePreview(c *client.Client, botID, preview string) (string, error) {
	data, err := c.AvatarPreview(botID, preview)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "assistants-avatar-*.png")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	return f.Name(), nil
}

// useAvatar makes the preview the bot's picture. The server keeps a
// preview for 15 minutes only.
func useAvatar(c *client.Client, bot *bots.Bot, preview string, stdout io.Writer) error {
	if _, err := c.UseAvatar(bot.ID, preview); err != nil {
		if client.IsNotFound(err) {
			return errors.New("the preview is gone (the server keeps one for 15 minutes): generate again")
		}
		return err
	}
	fmt.Fprintf(stdout, "%s has a new picture.\n", client.Printable(bot.Name))
	return nil
}
