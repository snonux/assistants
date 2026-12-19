package daemon

import (
	"log"
	"sync"
	"time"

	"github.com/snonux/assistants/internal/runner"
)

// botUsers returns what /api/info says about the wall between the
// bots: whether the runner starts each under a Linux user of its own.
// It is the runner's word, asked again every minute (the agent
// container can restart on its own), and it is said loudly once when
// the answer is no: such a pod was configured so on purpose
// (ASSISTANTS_BOT_USERS=off), and whoever runs it should see it.
func botUsers(rc *runner.Client) func() (on, known bool) {
	var (
		mu      sync.Mutex
		asked   time.Time
		on, ok  bool
		shouted bool
	)
	return func() (bool, bool) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(asked) < time.Minute {
			return on, ok
		}
		asked = time.Now()
		answer, err := rc.BotUsers()
		if err != nil {
			return on, ok // what was known before, if anything
		}
		on, ok = answer, true
		if !on && !shouted {
			shouted = true
			log.Print("assistantsd: WARNING: the runner starts ALL BOTS AS ONE LINUX USER (ASSISTANTS_BOT_USERS=off): " +
				"every bot can read every other bot's files, chats and tool tickets")
		}
		return on, ok
	}
}
