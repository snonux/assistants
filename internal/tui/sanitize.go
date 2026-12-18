package tui

import "github.com/snonux/assistants/internal/client"

// cleanData makes the text of a data message printable before the model
// stores it. Chat names and previews come from the model (it names the
// chat) and from what a web page made it say, so they get the same
// treatment as the transcript: no escape sequence reaches the terminal.
// The slices are copied; the backend may share them.
func cleanData(msg any) any {
	switch v := msg.(type) {
	case botsMsg:
		bs := append([]client.BotSummary(nil), v.bots...)
		for i := range bs {
			bs[i].Name = client.Printable(bs[i].Name)
			bs[i].LastPreview = client.Printable(bs[i].LastPreview)
		}
		v.bots = bs
		return v
	case chatsMsg:
		cs := append([]client.ChatInfo(nil), v.chats...)
		for i := range cs {
			cs[i].Name = client.Printable(cs[i].Name)
			cs[i].Preview = client.Printable(cs[i].Preview)
			cs[i].LastPreview = client.Printable(cs[i].LastPreview)
		}
		v.chats = cs
		return v
	case commandsMsg:
		cs := append([]client.Command(nil), v.cmds...)
		for i := range cs {
			cs[i].Name = client.Printable(cs[i].Name)
			cs[i].Description = client.Printable(cs[i].Description)
			cs[i].Hint = client.Printable(cs[i].Hint)
		}
		v.cmds = cs
		return v
	case modelsMsg:
		ms := append([]client.Model(nil), v.models...)
		for i := range ms {
			ms[i].Name = client.Printable(ms[i].Name)
			ms[i].Reason = client.Printable(ms[i].Reason)
		}
		v.models = ms
		return v
	case searchMsg:
		hs := append(v.hits[:0:0], v.hits...)
		for i := range hs {
			hs[i].ChatName = client.Printable(hs[i].ChatName)
			hs[i].Snippet = client.Printable(hs[i].Snippet)
		}
		v.hits = hs
		return v
	}
	return msg
}
