package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
)

// listening is a listen that runs, and what came of it.
func listening(t *testing.T, c *Chat) (heard chan Heard, failed chan error) {
	t.Helper()
	heard, failed = make(chan Heard, 1), make(chan error, 1)
	go func() {
		h, err := c.Listen(t.Context(), nil)
		if err != nil {
			failed <- err
			return
		}
		heard <- h
	}()
	return heard, failed
}

func hears(t *testing.T, heard chan Heard, failed chan error, want string) {
	t.Helper()
	select {
	case h := <-heard:
		if !strings.Contains(h.text(), want) {
			t.Fatalf("heard %s", h.Content)
		}
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatalf("%q never came", want)
	}
}

// What a person sends is heard once, in its order, whatever breaks while the agent listens.
func TestMessagesThroughWhatBreaks(t *testing.T) {
	there := fake.NewChat(t)
	host := newOutpost(there.Address)
	c := quickly(host, there.Address("SECRET"))
	there.Down(true)
	heard, failed := listening(t, c)
	fake.Eventually(t, "it notices", func() bool { return strings.Contains(host.logged(), "Listening in the chat ended") })
	there.Say("first")
	there.Say("second")
	there.Down(false)
	hears(t, heard, failed, "first")

	heard, failed = listening(t, c)
	hears(t, heard, failed, "second")

	before := there.Listens()
	heard, failed = listening(t, c)
	fake.Eventually(t, "it listens", func() bool { return there.Listens() > before })
	before = there.Listens()
	there.Forget()
	fake.Eventually(t, "it listens again", func() bool { return there.Listens() > before })
	there.Say("third")
	hears(t, heard, failed, "third")
	if host.news() != 1 {
		t.Errorf("%d new keys", host.news())
	}
}

// Between two tries it can wait for minutes. News of a message, or of the connection, end that.
func TestAPauseEndsEarly(t *testing.T) {
	for name, ends := range map[string]func(*outpost){
		"a message":      func(o *outpost) { o.notified <- struct{}{} },
		"the connection": func(o *outpost) { o.reconnect() },
	} {
		t.Run(name, func(t *testing.T) {
			there := fake.NewChat(t)
			host := newOutpost(there.Address)
			c := quickly(host, there.Address("SECRET"))
			c.pauses = []time.Duration{time.Hour}
			there.Down(true)
			heard, failed := listening(t, c)
			fake.Eventually(t, "it notices", func() bool { return strings.Contains(host.logged(), "Listening in the chat ended") })
			there.Say("hello")
			there.Down(false)
			c.http.CloseIdleConnections()
			ends(host)
			hears(t, heard, failed, "hello")
		})
	}
}

// A chat that is closed isn't asked again and again. It can open later.
func TestAClosedChat(t *testing.T) {
	there := fake.NewChat(t)
	host := newOutpost(there.Address)
	there.Give(over, "This product isn't paid.")
	c := quickly(host, there.Address("SECRET"))
	heard, failed := listening(t, c)
	fake.Eventually(t, "it says why", func() bool { return strings.Contains(host.logged(), "This product isn't paid.") })
	time.Sleep(50 * time.Millisecond)
	if n := there.Listens(); n != 1 {
		t.Errorf("%d listens", n)
	}
	there.Say("hello again")
	host.notified <- struct{}{}
	hears(t, heard, failed, "hello again")
}

// An end of listening that isn't the agent's to know about isn't given to it.
func TestListenEndsWithoutAMessage(t *testing.T) {
	there := fake.NewChat(t)
	c := quickly(newOutpost(there.Address), there.Address("SECRET"))
	there.Give("", "Nothing new. Call listen again.")
	there.Give("", "Nothing new. Call listen again.")
	there.Say("now")
	heard, failed := listening(t, c)
	hears(t, heard, failed, "now")
	if n := there.Listens(); n != 3 {
		t.Errorf("%d listens", n)
	}
}

// The end of its agent ends the listening, and CloudReady sees that nobody is there any more.
func TestListeningEndsWithTheAgent(t *testing.T) {
	there := fake.NewChat(t)
	ctx, stop := context.WithCancel(t.Context())
	c := quickly(newOutpost(there.Address), there.Address("SECRET"))
	over := make(chan error, 1)
	go func() { _, err := c.Listen(ctx, nil); over <- err }()
	fake.Eventually(t, "it listens", func() bool { return there.Listens() == 1 })
	stop()
	if err := <-over; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	there.Gone(t)
}
