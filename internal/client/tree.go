package client

import "time"

// TreeChat is one chat in the tree of a chat's branches. The server
// lists every chat before its branches, so the list is drawn as it is.
type TreeChat struct {
	ID     string `json:"id"`
	Parent string `json:"parent"` // "" for the first
	Depth  int    `json:"depth"`
	Name   string `json:"name"`
	// Question is the message with which the chat goes its own way, At
	// which of the user's messages that is, from 1 (0: none yet).
	Question string    `json:"question"`
	At       int       `json:"at"`
	Messages int       `json:"messages"`
	Modified time.Time `json:"modified"`
	Running  bool      `json:"running"`
	Unread   bool      `json:"unread"`
	Gone     bool      `json:"gone"` // deleted, but there are branches of it
}

// Tree returns the chat with everything it was branched from and
// everything branched off it.
func (c *Client) Tree(botID, chatID string) ([]TreeChat, error) {
	var out struct {
		Chats []TreeChat `json:"chats"`
	}
	return out.Chats, c.json("GET", chatPath(botID, chatID)+"/tree", nil, &out)
}

// BranchTreeOff says why there is no tree to show, "" when there is one
// (or the server has not said yet).
func (i *Info) BranchTreeOff() string {
	if i == nil || i.BranchTree {
		return ""
	}
	return "This server is too old for the tree of branches."
}
