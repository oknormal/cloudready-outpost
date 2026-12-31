package browser

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"runtime"
	"testing"
	"time"
)

// talks is a client without a browser: what it sends goes to hear.
func talks(t *testing.T, w *crowd, hear func([]byte)) (its net.Conn, c *visitor, over chan struct{}) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0") // a pipe in memory would hold nothing back
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if its, err = net.Dial("tcp4", l.Addr().String()); err != nil {
		t.Fatal(err)
	}
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	c, over = w.enter(), make(chan struct{})
	c.on(conn)
	wrote := make(chan struct{})
	go func() { defer close(wrote); c.write() }()
	go func() {
		defer close(over)
		c.read(bufio.NewReader(conn), hear)
		c.close()
		<-wrote
		c.leave()
	}()
	t.Cleanup(func() { its.Close(); conn.Close() })
	return its, c, over
}

func (w *crowd) held() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.holds
}

func ends(t *testing.T, what string, over <-chan struct{}) {
	t.Helper()
	select {
	case <-over:
	case <-time.After(20 * time.Second):
		t.Fatal(what)
	}
}

// begins is the head of a message, which only says how long that will be.
func begins(kind byte, n uint64) []byte {
	return append(binary.BigEndian.AppendUint64([]byte{kind, 0x80 | 127}, n), 0, 0, 0, 0)
}

// One client that reads nothing is dropped at once, also while something is written to it. The others don't notice, and all that it held is free again.
func TestAClientThatNeverReads(t *testing.T) {
	var w crowd
	_, stuck, over := talks(t, &w, nil)
	reads, other, _ := talks(t, &w, nil)
	go io.Copy(io.Discard, reads)
	part := make([]byte, 16<<20)
	for n := 0; n < 40; n++ {
		stuck.put(inText, part)
		other.put(inText, part[:1<<20])
	}
	ends(t, "it is still there", over)
	stop := time.Now().Add(20 * time.Second)
	for w.held() > 0 {
		if time.Now().After(stop) {
			t.Fatal(w.held(), "bytes are still counted")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if other.put(inText, []byte("x")); !other.room(0) {
		t.Error("the other client was dropped too")
	}
}

// Whoever holds the most goes, and not whoever comes next.
func TestWhoIsDropped(t *testing.T) {
	var w crowd
	most, little := w.enter(), w.enter()
	most.put(inText, make([]byte, mostHeld-1000))
	if most.late {
		t.Fatal("dropped too early")
	}
	little.put(inText, make([]byte, 2000))
	if !most.late || little.late || len(little.queue) != 1 || w.held() != little.holds {
		t.Error(most.late, little.late, w.held())
	}
	most.put(inText, make([]byte, 2000))
	most.leave()
	little.leave()
	if w.held() != 0 || len(w.all) != 0 {
		t.Error(w.held(), len(w.all))
	}
}

// What a client says about the length of its message takes no memory, and what many of them send half is bounded.
func TestMessagesThatNeverEnd(t *testing.T) {
	var w crowd
	memory := func() uint64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	before := memory()
	var all []net.Conn
	for range mostAtOnce {
		c, _, _ := talks(t, &w, func([]byte) { t.Error("that was no message") })
		c.Write(begins(0x81, mostHeard))
		all = append(all, c)
	}
	time.Sleep(200 * time.Millisecond)
	if now := memory(); now > before+20<<20 || w.held() != mostAtOnce*piece {
		t.Error("only for what they say:", (now-before)>>20, "MB", w.held())
	}
	part := make([]byte, mostHeard-1)
	for _, c := range all {
		c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		c.Write(part) // some are dropped meanwhile
	}
	// What was sent is still read for a while, and what grows is there twice until it is copied
	for stop := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		now, held := memory(), w.held()
		if held > mostHeld {
			t.Fatal(held>>20, "MB are held")
		}
		if now <= before+2*mostHeld {
			t.Log((now-before)>>20, "MB for", held>>20, "MB")
			break
		}
		if time.Now().After(stop) {
			t.Fatal((now-before)>>20, "MB for", held>>20, "MB")
		}
	}
	// One that ends its message is heard all the same
	heard := make(chan int, 1)
	c, _, _ := talks(t, &w, func(data []byte) { heard <- len(data) })
	go c.Write(append(begins(0x81, mostHeard), make([]byte, mostHeard)...))
	select {
	case n := <-heard:
		if n != mostHeard {
			t.Error(n)
		}
	case <-time.After(20 * time.Second):
		t.Error("an honest client isn't heard")
	}
}

func TestTheLengthOfAMessage(t *testing.T) {
	for name, frames := range map[string][][]byte{
		"at once":  {begins(0x81, mostHeard+1)},
		"in parts": {append(begins(0x01, 10), make([]byte, 10)...), begins(0x80, mostHeard)},
		"huge":     {begins(0x81, 1<<63)},
	} {
		var w crowd
		c, _, over := talks(t, &w, func([]byte) { t.Error(name) })
		for _, f := range frames {
			c.Write(f)
		}
		_, err := c.Read(make([]byte, 1))
		if err == nil {
			t.Error(name)
		}
		ends(t, name, over)
		if w.held() != 0 {
			t.Error(name, w.held())
		}
	}
	// In parts, and with a ping in between
	var w crowd
	heard := make(chan string, 1)
	c, _, _ := talks(t, &w, func(data []byte) { heard <- string(data) })
	c.Write(append(begins(0x01, 2), "he"...))
	c.Write(append(begins(0x00, 2), "ll"...))
	c.Write([]byte{0x89, 0x81, 0, 0, 0, 0, 'p'})
	c.Write([]byte{0x80, 0x81, 1, 1, 1, 1, 'o' ^ 1})
	if got := <-heard; got != "hello" {
		t.Error(got)
	}
	pong := make([]byte, 3)
	if _, err := io.ReadFull(c, pong); err != nil || string(pong) != "\x8a\x01p" {
		t.Errorf("%q %v", pong, err)
	}
}
