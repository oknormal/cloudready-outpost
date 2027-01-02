package browser

import (
	"bufio"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// What an agent connects to: the addresses that Chrome has for its DevTools, behind a secret. It answers programs, and never a web page: those send where
// they come from with a WebSocket, and can't leave that out.

// answerTo is for each request. d is nil while no browser is open.
func answerTo(w http.ResponseWriter, r *http.Request, secret string, d *devtools) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || host != "127.0.0.1" && host != "localhost" || port == "" { // another name could be one that a web page made lead here
		http.Error(w, "Only for 127.0.0.1", http.StatusForbidden)
		return
	}
	if from := r.Header.Get("Origin"); from != "" && from != "http://"+r.Host { // some clients send their own address. No page comes from there
		http.Error(w, "Not for web pages", http.StatusForbidden)
		return
	}
	given, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if d == nil || secret == "" || subtle.ConstantTimeCompare([]byte(given), []byte(secret)) != 1 {
		http.Error(w, "There is no browser at this address. The tool "+OpenTool+" opens one, and gives its address.", http.StatusNotFound)
		return
	}
	at := "127.0.0.1:" + port + "/" + secret
	say := func(v any) {
		w.Header().Set("Content-Type", "application/json; charset=UTF-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		json.MarshalWrite(w, v, loose, json.Deterministic(true))
	}
	switch rest = strings.TrimSuffix(rest, "/"); {
	case rest == "json/version":
		var is struct {
			Protocol string `json:"protocolVersion"`
			Product  string `json:"product"`
			Agent    string `json:"userAgent"`
			Script   string `json:"jsVersion"`
		}
		if err := d.call("", "Browser.getVersion", nil, &is); err != nil {
			http.Error(w, "The browser doesn't answer", http.StatusBadGateway)
			return
		}
		say(map[string]string{"Browser": is.Product, "Protocol-Version": is.Protocol, "User-Agent": is.Agent, "V8-Version": is.Script, "webSocketDebuggerUrl": "ws://" + at + "/devtools/browser"})
	case rest == "json" || rest == "json/list":
		var all struct {
			Infos []struct {
				page
				Title string `json:"title"`
			} `json:"targetInfos"`
		}
		if err := d.call("", "Target.getTargets", nil, &all); err != nil {
			http.Error(w, "The browser doesn't answer", http.StatusBadGateway)
			return
		}
		list := []map[string]string{}
		for _, one := range all.Infos {
			if one.kind() == "page" {
				list = append(list, map[string]string{"id": one.ID, "type": one.Type, "title": one.Title, "url": one.URL, "webSocketDebuggerUrl": "ws://" + at + "/devtools/page/" + one.ID})
			}
		}
		say(list)
	case rest == "devtools/browser":
		talk(w, r, d, "")
	case strings.HasPrefix(rest, "devtools/page/"):
		talk(w, r, d, strings.TrimPrefix(rest, "devtools/page/"))
	default:
		http.NotFound(w, r)
	}
}

// crowd is all clients of one browser. What they hold of the memory of Outpost is counted together: what they didn't read yet, and what they sent and isn't
// passed on.
type crowd struct {
	mu    sync.Mutex
	all   map[*visitor]bool
	holds int // bytes
}

// visitor is one connection of an agent, as a WebSocket.
type visitor struct {
	base string // its session
	open int    // calls that have no answer yet. The lock of devtools is for this one
	in   *crowd // its lock is also for what is below
	more *sync.Cond

	conn   net.Conn
	queue  [][]byte
	holds  int
	closed bool
	late   bool // it was dropped, with what it held
}

const (
	mostHeard  = 32 << 20  // bytes of one message of a client
	mostHeld   = 256 << 20 // bytes that all clients of a browser hold together, before the one with the most is dropped
	mostAtOnce = 32        // clients of a browser
	piece      = 64 << 10  // bytes that a client gets room for before it sent them
	socketGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

func (w *crowd) enter() *visitor {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := &visitor{in: w, more: sync.NewCond(&w.mu)}
	if w.all == nil {
		w.all = map[*visitor]bool{}
	}
	w.all[c] = true
	return c
}

// hold counts bytes of a client. When all of them have too many, the one with the most goes, whoever it is: it doesn't read, or never ends what it sends. It
// says whether this client is still there. The caller has the lock.
func (c *visitor) hold(n int) bool {
	if c.late {
		return false
	}
	c.holds += n
	c.in.holds += n
	for c.in.holds > mostHeld {
		most := c
		for one := range c.in.all {
			if one.holds > most.holds {
				most = one
			}
		}
		most.drop()
	}
	return !c.late
}

// free is for bytes that were counted, and are gone. The caller has the lock.
func (c *visitor) free(n int) {
	if !c.late {
		c.holds -= n
		c.in.holds -= n
	}
}

// drop ends the connection at once, also while something is written to it, and forgets all that the client held. The caller has the lock.
func (c *visitor) drop() {
	if c.late {
		return
	}
	c.in.holds -= c.holds
	delete(c.in.all, c)
	c.queue, c.holds, c.closed, c.late = nil, 0, true, true
	if c.conn != nil {
		c.conn.Close()
	}
	c.more.Signal()
}

func talk(w http.ResponseWriter, r *http.Request, d *devtools, target string) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || key == "" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		http.Error(w, "This is the address of a WebSocket", http.StatusUpgradeRequired)
		return
	}
	c := d.crowd.enter()
	defer c.leave()
	if err := d.join(c, target); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer d.leave(c)
	conn, buffer, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Time{})
	if !c.on(conn) {
		return
	}
	sum := sha1.Sum([]byte(key + socketGUID))
	if _, err := io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
		base64.StdEncoding.EncodeToString(sum[:])+"\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.write()
	}()
	ended := make(chan struct{})
	defer close(ended)
	go func() {
		select {
		case <-d.over:
			c.close()
			conn.Close()
		case <-ended:
		}
	}()
	c.read(buffer.Reader, func(data []byte) { d.hear(c, data) })
	c.close()
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	<-done
}

func (c *visitor) send(m said) {
	data, err := json.Marshal(m, loose)
	if err != nil {
		return
	}
	c.put(inText, data)
}

const (
	inText  = 1
	inBytes = 2
	bye     = 8
	ping    = 9
	pong    = 10
)

// put adds a frame. The browser never waits for a client: see hold for one that reads too slowly.
func (c *visitor) put(kind byte, data []byte) {
	head := []byte{0x80 | kind}
	switch n := len(data); {
	case n < 126:
		head = append(head, byte(n))
	case n < 1<<16:
		head = binary.BigEndian.AppendUint16(append(head, 126), uint16(n))
	default:
		head = binary.BigEndian.AppendUint64(append(head, 127), uint64(n))
	}
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	if c.closed || !c.hold(len(head)+len(data)) {
		return
	}
	c.queue = append(c.queue, append(head, data...))
	if kind == bye {
		c.closed = true
	}
	c.more.Signal()
}

// on gives a client its connection, unless it was dropped before it had one.
func (c *visitor) on(conn net.Conn) bool {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	c.conn = conn
	return !c.late
}

// close has the client get what waits for it, and no more.
func (c *visitor) close() {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	c.closed = true
	c.more.Signal()
}

func (c *visitor) leave() {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	c.drop()
}

func (c *visitor) write() {
	defer c.conn.Close()
	for {
		c.in.mu.Lock()
		for len(c.queue) == 0 && !c.closed {
			c.more.Wait()
		}
		if len(c.queue) == 0 {
			c.in.mu.Unlock()
			return
		}
		frame := c.queue[0]
		c.queue = c.queue[1:]
		c.in.mu.Unlock()
		_, err := c.conn.Write(frame)
		c.in.mu.Lock()
		c.free(len(frame))
		c.in.mu.Unlock()
		if err != nil {
			c.close()
			return
		}
	}
}

var (
	errFrame = errors.New("this isn't how a WebSocket talks")
	errLate  = errors.New("this client was dropped")
)

// room is hold for bytes that are about to come.
func (c *visitor) room(n int) bool {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	return c.hold(n)
}

func (c *visitor) heard(n int) {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	c.free(n)
}

// read gives each message to hear, until the client leaves.
func (c *visitor) read(from *bufio.Reader, hear func([]byte)) error {
	var whole []byte
	open := false
	for {
		var head [2]byte
		if _, err := io.ReadFull(from, head[:]); err != nil {
			return err
		}
		last, kind, n := head[0]&0x80 != 0, head[0]&0x0f, uint64(head[1]&0x7f)
		if head[0]&0x70 != 0 || head[1]&0x80 == 0 || kind >= bye && (n > 125 || !last) {
			return errFrame
		}
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(from, b[:]); err != nil {
				return err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(from, b[:]); err != nil {
				return err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if n > mostHeard || n+uint64(len(whole)) > mostHeard {
			return errFrame
		}
		var mask [4]byte
		if _, err := io.ReadFull(from, mask[:]); err != nil {
			return err
		}
		switch kind {
		case inText, inBytes:
			if open {
				return errFrame
			}
			open = true
		case 0:
			if !open {
				return errFrame
			}
		case bye, ping, pong:
			data := make([]byte, n)
			if _, err := io.ReadFull(from, data); err != nil {
				return err
			}
			unmask(data, mask)
			if kind == bye {
				c.put(bye, data[:min(len(data), 2)])
				return nil
			}
			if kind == ping {
				c.put(pong, data)
			}
			continue
		default:
			return errFrame
		}
		start := len(whole)
		for left := int(n); left > 0; { // how long it is, is only what the client says
			next, at := min(left, piece), len(whole)
			if !c.room(next) {
				return errLate
			}
			whole = slices.Grow(whole, next)[:at+next]
			if _, err := io.ReadFull(from, whole[at:]); err != nil {
				return err
			}
			left -= next
		}
		unmask(whole[start:], mask)
		if last {
			hear(whole)
			c.heard(len(whole))
			whole, open = nil, false
		}
	}
}

func unmask(data []byte, mask [4]byte) {
	for i := range data {
		data[i] ^= mask[i%4]
	}
}
