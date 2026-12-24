package pirpc

import (
	"context"
	"encoding/json"
)

// Image is one image attached to a prompt, base64 encoded.
type Image struct {
	Type     string `json:"type"` // always "image"
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

// Prompt dispositions. Handled means an extension command or input
// handler consumed the prompt: no run started, so no agent_settled will
// follow and nobody must wait for one.
const (
	Started = "started"
	Queued  = "queued"
	Handled = "handled"
)

// State is the part of get_state this program uses.
type State struct {
	Model *struct {
		ID       string   `json:"id"`
		Provider string   `json:"provider"`
		Input    []string `json:"input"`
	} `json:"model"`
	ThinkingLevel string `json:"thinkingLevel"`
	IsStreaming   bool   `json:"isStreaming"`
	SessionFile   string `json:"sessionFile"`
	SessionID     string `json:"sessionId"`
	SessionName   string `json:"sessionName"`
}

// Prompt sends a user message and returns its disposition. behavior is
// "" when pi is idle; while a run is streaming pi rejects a prompt
// without one, so the caller passes "steer" or "followUp" then.
func (c *Client) Prompt(ctx context.Context, message string, images []Image, behavior string) (string, error) {
	return c.PromptNoting(ctx, message, images, behavior, func(string, error) {})
}

// PromptNoting is Prompt that also hands the outcome to note, in order
// with pi's events (see callNoting). note is not called when no response
// comes.
func (c *Client) PromptNoting(ctx context.Context, message string, images []Image, behavior string, note func(string, error)) (string, error) {
	cmd := map[string]any{"type": "prompt", "message": message}
	if len(images) > 0 {
		cmd["images"] = images
	}
	if behavior != "" {
		cmd["streamingBehavior"] = behavior
	}
	resp, err := c.callNoting(ctx, cmd, func(resp *Response) { note(disposition(resp), resp.Err()) })
	if err != nil {
		return "", err
	}
	return disposition(resp), nil
}

func disposition(resp *Response) string {
	var data struct {
		Disposition string `json:"disposition"`
	}
	_ = json.Unmarshal(resp.Data, &data)
	return data.Disposition
}

// Abort stops the current run; pi answers once the session is idle.
func (c *Client) Abort(ctx context.Context) error {
	_, err := c.Call(ctx, map[string]any{"type": "abort"})
	return err
}

// GetState reads the session state.
func (c *Client) GetState(ctx context.Context) (*State, error) {
	resp, err := c.Call(ctx, map[string]any{"type": "get_state"})
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(resp.Data, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// SetModel switches the session's model.
func (c *Client) SetModel(ctx context.Context, provider, modelID string) error {
	_, err := c.Call(ctx, map[string]any{"type": "set_model", "provider": provider, "modelId": modelID})
	return err
}

// SetThinkingLevel sets how much the model reasons before it answers,
// for the rest of this session.
func (c *Client) SetThinkingLevel(ctx context.Context, level string) error {
	_, err := c.Call(ctx, map[string]any{"type": "set_thinking_level", "level": level})
	return err
}

// SetSessionName sets the chat's display name; pi stores it in the
// session file, which is why there is no separate chat registry.
func (c *Client) SetSessionName(ctx context.Context, name string) error {
	_, err := c.Call(ctx, map[string]any{"type": "set_session_name", "name": name})
	return err
}

// Data runs a command without arguments and returns its data: used for
// get_commands, get_available_models, compact and new_session.
func (c *Client) Data(ctx context.Context, command string) (json.RawMessage, error) {
	resp, err := c.Call(ctx, map[string]any{"type": command})
	if err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// Fork makes a new session that holds the history before the given
// user message, and switches this pi to it: from then on the process
// is the new session's, not the old one's. cancelled means an
// extension refused.
func (c *Client) Fork(ctx context.Context, entryID string) (cancelled bool, err error) {
	resp, err := c.Call(ctx, map[string]any{"type": "fork", "entryId": entryID})
	if err != nil {
		return false, err
	}
	var data struct {
		Cancelled bool `json:"cancelled"`
	}
	_ = json.Unmarshal(resp.Data, &data)
	return data.Cancelled, nil
}
