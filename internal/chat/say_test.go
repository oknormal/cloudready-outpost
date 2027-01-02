package chat

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const failed = `{"content":[{"type":"text","text":"Something went wrong."}],"isError":true}`

func tools(c *Chat) *Tools {
	return &Tools{Chat: c, Turn: func() int { return 0 }, Waits: func(int) []Block { return nil }, Called: func(string) {}}
}

// What an agent wrote is in the chat before it hears anything new, whatever goes wrong meanwhile.
func TestAnAnswerIsSaidOnceCloudReadyIsBack(t *testing.T) {
	for what, wrong := range map[string]struct {
		status int
		result string
		lasts  time.Duration
	}{
		"away":                {http.StatusServiceUnavailable, "{}", time.Hour},
		"a broken connection": {0, "", time.Hour},
		"an error":            {http.StatusInternalServerError, "{}", time.Hour},
		"what is before it":   {http.StatusGatewayTimeout, "{}", time.Hour},
		"a tool that fails":   {http.StatusOK, failed, 2 * time.Second},
		"too much":            {http.StatusTooManyRequests, "{}", time.Hour},
		"another address":     {http.StatusFound, "{}", time.Hour},
	} {
		for _, native := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, turns %v", what, native), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					begun, done := time.Now(), []string{}
					c := connected(func(tool string) (int, string) {
						if time.Since(begun) < wrong.lasts && (tool != "report_turn" || wrong.status != http.StatusOK) {
							return wrong.status, wrong.result
						}
						if done = append(done, tool); tool == "listen" {
							return http.StatusOK, hello
						}
						return http.StatusOK, recorded
					})
					end := func() {}
					if native {
						turns := &Turns{chat: c, session: "turns"}
						c.turns.Store(turns)
						turn := turns.New(&Delivery{ID: "delivery"})
						turn.Started(t.Context())
						end = func() { turn.Ended(t.Context(), "completed") }
					}
					tools(c).Reply(t.Context(), "The result of two hours")
					end()
					if time.Since(begun) > time.Second {
						t.Error("the agent waits for it")
					}
					if h, err := c.Listen(t.Context(), nil); err != nil || h.text() != "HELLO" {
						t.Errorf("%q, %v", h.text(), err)
					}
					done = slices.DeleteFunc(done, func(tool string) bool { return tool == "report_turn" })
					if got := strings.Join(done, " "); got != "reply listen" {
						t.Error(got)
					}
				})
			})
		}
	}
}

func TestAnAnswerThatCloudReadyNeverTakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		said, log, begun := 0, []string{}, time.Now()
		c := connected(func(tool string) (int, string) {
			if tool == "listen" {
				return http.StatusOK, hello
			}
			said++
			return http.StatusOK, failed
		})
		c.host = host{log: &log}
		tools(c).Reply(t.Context(), "Too much for it")
		if _, err := c.Listen(t.Context(), nil); err != nil || said != mostRefused || time.Since(begun) > time.Minute {
			t.Errorf("it was tried %d times in %v: %v", said, time.Since(begun), err)
		}
		if !strings.Contains(strings.Join(log, "\n"), "can't be said in the chat: Something went wrong.") {
			t.Error(log)
		}
	})
}

// A listen in a turn that runs only looks for what is new.
func TestAListenMeanwhileSaysNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		said := 0
		c := connected(func(tool string) (int, string) {
			if tool == "listen" {
				return http.StatusOK, hello
			}
			said++
			return http.StatusServiceUnavailable, "{}"
		})
		tools(c).Reply(t.Context(), "It is done")
		ctx, over := context.WithTimeout(t.Context(), time.Minute)
		defer over()
		if _, err := c.Meanwhile(ctx, nil); err != nil || said != 1 {
			t.Errorf("it was tried %d times: %v", said, err)
		}
	})
}

// A turn that CloudReady hasn't heard of yet doesn't make a tool fail, and a tool whose answer got lost isn't used again.
func TestAToolWaitsForTheTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begun, used := time.Now(), 0
		c := connected(func(tool string) (int, string) {
			switch {
			case tool == "report_turn" && time.Since(begun) < 20*time.Second:
				return 0, ""
			case tool == "save":
				used++
				return 0, ""
			}
			return http.StatusOK, recorded
		})
		turns := &Turns{chat: c, session: "turns"}
		c.turns.Store(turns)
		turn := turns.New(&Delivery{ID: "delivery"})
		turn.Started(t.Context())
		defer turn.Ended(t.Context(), "completed")
		_, err := tools(c).call(t.Context(), jsontext.Value(`{"name":"save","arguments":{}}`))
		if err == nil || used != 1 {
			t.Errorf("it was used %d times: %v", used, err)
		}
	})
}

func TestAnAnswerAfterANoFromSomethingBetween(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusProxyAuthRequired, http.StatusRequestTimeout} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				begun, said, log := time.Now(), 0, []string{}
				c := connected(func(tool string) (int, string) {
					if time.Since(begun) < 2*time.Minute {
						return status, "{}"
					}
					if tool == "listen" {
						return http.StatusOK, hello
					}
					said++
					return http.StatusOK, recorded
				})
				c.host = host{log: &log}
				tools(c).Reply(t.Context(), "The result of two hours")
				c.Listen(t.Context(), nil)
				if said != 1 {
					t.Errorf("said %d times after %v: %q", said, time.Since(begun), log)
				}
			})
		})
	}
}
