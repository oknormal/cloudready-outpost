package chat

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
)

const hello = `{"content":[{"type":"text","text":"HELLO"}],"_meta":{"cloudready.dev/listen":"message"}}`

func TestListensThroughAllThatBreaks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tries, wrong := 0, []int{http.StatusGatewayTimeout, 0, http.StatusInternalServerError, http.StatusForbidden, http.StatusServiceUnavailable, http.StatusFound}
		c := connected(func(string) (int, string) {
			if tries++; tries <= 3*len(wrong) {
				return wrong[tries%len(wrong)], "{}"
			}
			return http.StatusOK, hello
		})
		if h, err := c.Listen(t.Context(), nil); err != nil || h.text() != "HELLO" {
			t.Errorf("after %d tries: %q, %v", tries, h.text(), err)
		}
	})
}

func TestARefusedAgentEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tries := 0
		c := connected(func(tool string) (int, string) {
			if tries++; tool == "listen" {
				return http.StatusNotFound, "{}"
			}
			return http.StatusOK, `{"instructions":"The plan has no room."}`
		})
		_, err := c.Listen(t.Context(), nil)
		var failure *agents.Failure
		if !errors.As(err, &failure) || tries != 3 {
			t.Errorf("after %d requests: %v", tries, err)
		}
	})
}

func TestListeningAgentsComeBackAtDifferentTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begun := time.Now()
		at := [2]time.Duration{}
		for i := range at {
			tries := 0
			ctx, over := context.WithTimeout(t.Context(), 15*time.Second)
			c := connected(func(string) (int, string) {
				if tries++; tries == 3 {
					at[i] = time.Since(begun)
				}
				return http.StatusServiceUnavailable, "{}"
			})
			c.Listen(ctx, nil)
			over()
			begun = time.Now()
		}
		if at[0] == 0 || at[0] == at[1] {
			t.Error(at)
		}
	})
}
