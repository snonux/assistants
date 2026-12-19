package client

import (
	"errors"
	"net/url"
)

// What level 5 of the API added (docs/API.md, "Pictures", "Before the
// bot exists"): a profile picture from a prompt for a bot that is
// still a form, so that creating a bot offers what editing one does.
// The preview belongs to no bot and there is no "use" for it: the
// client loads the PNG, keeps it, and sends it with PutAvatar once
// the bot is created.

// ErrTooOld5 is ErrTooOld for what came with level 5.
var ErrTooOld5 = errors.New("the server is too old for this (it needs assistants 0.5.0 or newer)")

// DraftAvatarPrompt is the server's suggestion for the picture of a
// bot to be, made from the name, role and persona it has so far.
func (c *Client) DraftAvatarPrompt(name, role, persona string) (string, error) {
	var out struct {
		Prompt string `json:"prompt"`
	}
	return out.Prompt, c.json("POST", "/api/avatar/prompt", map[string]string{"name": name, "role": role, "persona": persona}, &out)
}

// GenerateDraftAvatar makes a picture from the prompt and returns the
// id of its preview. Each call is one picture of the day's cap.
func (c *Client) GenerateDraftAvatar(prompt string) (preview string, err error) {
	var out struct {
		Preview string `json:"preview"`
	}
	return out.Preview, c.json("POST", "/api/avatar/generate", map[string]string{"prompt": prompt}, &out)
}

// DraftAvatarPreview loads such a preview: a 256×256 PNG, as PutAvatar
// takes it.
func (c *Client) DraftAvatarPreview(preview string) ([]byte, error) {
	var data []byte
	return data, c.do("GET", "/api/avatar/preview/"+url.PathEscape(preview), nil, "", &data)
}
