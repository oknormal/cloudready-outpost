package browser

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestLately(t *testing.T) {
	var looked atomic.Int32
	slow := make(chan bool, 1)
	lacks := lately(func(window bool) string {
		if !window {
			return ""
		}
		if looked.Add(1) > 1 {
			<-slow
			return "now"
		}
		return "first"
	}, 20*time.Millisecond)
	if lacks(false) != "" || lacks(true) != "first" {
		t.Error("the first answer")
	}
	time.Sleep(30 * time.Millisecond)
	if lacks(true) != "first" || lacks(true) != "first" { // and it doesn't wait
		t.Error("the answer of the last look")
	}
	slow <- true
	for end := time.Now().Add(5 * time.Second); lacks(true) != "now"; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it never looked again")
		}
	}
	if n := looked.Load(); n != 2 {
		t.Error("looked", n, "times")
	}
}
