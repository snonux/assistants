package changes

import (
	"reflect"
	"testing"
)

func TestHubCollectsEachChangeOnce(t *testing.T) {
	var h Hub
	h.Bots() // nobody listens
	s := h.Subscribe()
	h.Chats("a")
	h.Group()
	h.Chats("a")
	h.Chats("b")
	<-s.Ready
	want := []Change{{What: "chats", Bot: "a"}, {What: "group"}, {What: "chats", Bot: "b"}}
	if got := s.Take(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if got := s.Take(); len(got) != 0 {
		t.Errorf("twice: %v", got)
	}
	h.Chats("a") // after Take it is news again
	<-s.Ready
	if got := s.Take(); len(got) != 1 {
		t.Errorf("got %v", got)
	}
	s.Close()
	h.Bots()
	if got := s.Take(); len(got) != 0 {
		t.Errorf("after Close: %v", got)
	}
	(*Hub)(nil).Bots()
}
