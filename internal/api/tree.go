package api

import (
	"net/http"
	"sort"
	"time"
)

// treeNode is one chat in the tree of a chat's branches.
type treeNode struct {
	ID string `json:"id"`
	// Parent is the chat this one was branched from, "" for the first.
	Parent string `json:"parent"`
	Depth  int    `json:"depth"`
	Name   string `json:"name"`
	// Question is the message with which the chat goes its own way, and
	// At which of the user's messages that is, from 1. The branches of
	// one chat are told apart by it: their names are alike, and so is
	// everything that was said before.
	Question string    `json:"question"`
	At       int       `json:"at"`
	Messages int       `json:"messages"`
	Modified time.Time `json:"modified"`
	Running  bool      `json:"running"`
	Unread   bool      `json:"unread"`
	// Gone: the chat was deleted. It stays in the tree while there are
	// branches of it, which would otherwise fall apart.
	Gone bool `json:"gone,omitempty"`
}

// chatTree is GET …/tree: the chat with everything it was branched from
// and everything branched off, in the order to draw it (every chat
// before its branches, with its depth). A chat without branches is a
// tree of one.
func (s *Server) chatTree(w http.ResponseWriter, r *http.Request) {
	botID, chatID := r.PathValue("bot"), r.PathValue("chat")
	if s.refuseTemporary(w, botID, chatID, "A temporary chat has no branches: a branch would be a chat that is kept.") {
		return
	}
	sess, err := s.history(botID, chatID)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	list, err := s.Sessions.List(botID)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	chats := s.chatList(botID, list)
	// A branch nothing was said in yet is in no list. It is on
	// somebody's screen, or nobody would ask for its tree.
	if !hasChat(chats, chatID) {
		chats = append(chats, chatInfo{Info: s.marked(sess.Info)})
	}
	writeJSON(w, map[string]any{"chats": s.treeOf(chatID, chats)})
}

func hasChat(chats []chatInfo, id string) bool {
	for _, c := range chats {
		if c.ID == id {
			return true
		}
	}
	return false
}

// treeOf arranges the family of one chat. The origins come from files
// that the agent container wrote, so they may lead in a circle: no chat
// is visited twice, going up or down.
func (s *Server) treeOf(chatID string, chats []chatInfo) []treeNode {
	nodes, branches := s.treeNodes(chats)
	root := chatID
	for seen := map[string]bool{}; nodes[root].Parent != "" && !seen[root]; root = nodes[root].Parent {
		seen[root] = true
	}
	out, placed := []treeNode{}, map[string]bool{}
	var place func(id string, depth int)
	place = func(id string, depth int) {
		if placed[id] {
			return
		}
		placed[id] = true
		n := nodes[id]
		n.Depth = depth
		if depth == 0 {
			n.Parent = ""
		}
		out = append(out, n)
		for _, b := range branches[id] {
			place(b, depth+1)
		}
	}
	place(root, 0)
	return out
}

// treeNodes makes the node of every chat, and of every deleted one that
// others were branched from, and the branches of each: those that leave
// it earlier first, then the older ones.
func (s *Server) treeNodes(chats []chatInfo) (map[string]treeNode, map[string][]string) {
	nodes, branches := map[string]treeNode{}, map[string][]string{}
	created := map[string]time.Time{}
	for _, c := range chats {
		nodes[c.ID] = treeNode{ID: c.ID, Parent: c.ForkedFrom, Name: c.Name, Question: c.Own, At: c.OwnAt,
			Messages: c.Messages, Modified: c.Modified, Running: c.Running, Unread: c.Unread}
		created[c.ID] = c.Created
	}
	for _, c := range chats {
		for id := c.ForkedFrom; id != ""; id = nodes[id].Parent {
			if _, known := nodes[id]; known {
				break
			}
			nodes[id] = treeNode{ID: id, Parent: s.origin(id), Gone: true}
		}
	}
	for id, n := range nodes {
		if n.Parent != "" {
			branches[n.Parent] = append(branches[n.Parent], id)
		}
	}
	for _, ids := range branches {
		sort.Slice(ids, func(i, j int) bool {
			a, b := nodes[ids[i]], nodes[ids[j]]
			if a.At != b.At {
				return a.At < b.At
			}
			if !created[a.ID].Equal(created[b.ID]) {
				return created[a.ID].Before(created[b.ID])
			}
			return a.ID < b.ID
		})
	}
	return nodes, branches
}
