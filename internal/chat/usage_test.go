package chat

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestUsageIsPatientWhileCloudReadyIsAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tries atomic.Int32
		var away atomic.Bool
		c := connected(func(tool string) (int, string) {
			if tool != "report_usage" {
				return http.StatusOK, recorded
			}
			if tries.Add(1); away.Load() {
				return http.StatusServiceUnavailable, "{}"
			}
			return http.StatusOK, recorded
		})
		turns := &Turns{chat: c, session: "turns", measures: true}
		turn := turns.New(&Delivery{ID: "delivery"})
		turn.Started(t.Context())
		turn.Usage().Update(&Tokens{Input: 1})
		synctest.Wait()
		if n := tries.Load(); n != 1 {
			t.Fatal("it was sent", n, "times")
		}
		away.Store(true)
		turn.Usage().Update(&Tokens{Input: 2})
		time.Sleep(10 * time.Minute)
		if n := tries.Load(); n > 50 {
			t.Error("it was tried", n, "times in ten minutes")
		}
		// The last count has little time, so it doesn't wait for the end of a long pause
		tries.Store(0)
		turn.Usage().Finish(&Tokens{Input: 3})
		turn.Ended(t.Context(), "completed")
		time.Sleep(10 * time.Second)
		if n := tries.Load(); n < 3 {
			t.Error("the last count was tried", n, "times in ten seconds")
		}
		away.Store(false)
		time.Sleep(3 * time.Second)
		last := tries.Load()
		time.Sleep(time.Minute)
		if tries.Load() != last {
			t.Error("it goes on after the last count arrived")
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
