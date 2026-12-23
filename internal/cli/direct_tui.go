package cli

import (
	"reflect"
	"sync"

	"git.buetow.org/assistants/internal/bots"
	"git.buetow.org/assistants/internal/client"
	"git.buetow.org/assistants/internal/tui"
)

// directOptions is Direct mode for the chat screen. A line about it in
// config.toml is what lets a chat go over to OpenRouter by itself.
func directOptions(cfg Config, server string) (*tui.DirectOptions, error) {
	model, err := directModel(cfg.DirectModel)
	if err != nil {
		return nil, err
	}
	return &tui.DirectOptions{
		Auto:     cfg.DirectModel != "" || cfg.DirectKeyCmd != "",
		Model:    model,
		Key:      onceKey(cfg),
		Store:    directStore(server),
		SaveBots: botSaver(server),
	}, nil
}

// onceKey asks for the key once, and again only after a failure: the
// command may open a password manager.
func onceKey(cfg Config) func() (string, error) {
	var mu sync.Mutex
	var key string
	return func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if key != "" {
			return key, nil
		}
		var err error
		key, err = directKey(cfg)
		return key, err
	}
}

// botSaver writes the profiles when they changed. The list comes every
// few seconds, mostly the same. A failure costs a start without the
// server, and is not worth a message in the middle of a chat.
func botSaver(server string) func([]client.BotSummary) {
	var saved []bots.Bot
	return func(list []client.BotSummary) {
		now := make([]bots.Bot, len(list))
		for i, b := range list {
			now[i] = b.Bot
		}
		if reflect.DeepEqual(now, saved) || saveProfiles(server, now) != nil {
			return
		}
		saved = now
	}
}

// openOffline makes the chat screen start in Direct mode. It needs to
// know the bots; without them, or without Direct mode having been set up,
// it reports false and the user is asked first.
func openOffline(d *tui.DirectOptions, server string) bool {
	list, err := directBots(server)
	if !d.Auto || err != nil || len(list) == 0 {
		return false
	}
	d.Offline = true
	for _, b := range list {
		d.Bots = append(d.Bots, client.BotSummary{Bot: b})
	}
	return true
}
