package browser

import (
	"sync"
	"time"
)

// Lately is LacksForAgents for who asks often and can't wait: to look for the screen can take seconds. Only the first answer is waited for. After that it is the
// one of the last look, and one that is older than a few seconds starts another look.
func Lately(screen func() []string) func(window bool) string {
	return lately(func(window bool) string { return LacksForAgents(window, screen) }, 10*time.Second)
}

func lately(look func(window bool) string, fresh time.Duration) func(window bool) string {
	type last struct {
		mu    sync.Mutex
		once  sync.Once
		said  string
		at    time.Time
		looks bool
	}
	both := map[bool]*last{false: {}, true: {}}
	return func(window bool) string {
		l := both[window]
		l.once.Do(func() { l.said, l.at = look(window), time.Now() })
		l.mu.Lock()
		defer l.mu.Unlock()
		if !l.looks && time.Since(l.at) > fresh {
			l.looks = true
			go func() {
				said := look(window)
				l.mu.Lock()
				defer l.mu.Unlock()
				l.said, l.at, l.looks = said, time.Now(), false
			}()
		}
		return l.said
	}
}
