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
	"strings"
	"sync"
	"sync/atomic"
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

// visitor is one connection of an agent, as a WebSocket.
type visitor struct {
	conn net.Conn
	base string // its session

	mu     sync.Mutex
	more   *sync.Cond
	queue  [][]byte
	waits  int64         // bytes
	all    *atomic.Int64 // those of all clients of this browser
	closed bool
	late   bool // it is dropped with what it didn't read
}

const (
	mostHeard  = 64 << 20  // bytes of one message of a client
	mostWaits  = 256 << 20 // bytes that all clients of a browser are behind together, before the next one that gets something is dropped
	mostAtOnce = 32        // clients of a browser
	socketGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

func talk(w http.ResponseWriter, r *http.Request, d *devtools, target string) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || key == "" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		http.Error(w, "This is the address of a WebSocket", http.StatusUpgradeRequired)
		return
	}
	c := &visitor{all: &d.waits}
	c.more = sync.NewCond(&c.mu)
	if err := d.join(c, target); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer d.leave(c)
	defer c.drop()
	conn, buffer, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Time{})
	c.conn = conn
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

// put adds a frame. The browser never waits for a client: one that reads too slowly is dropped.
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	frame := append(head, data...)
	c.queue = append(c.queue, frame)
	c.waits += int64(len(frame))
	if c.all.Add(int64(len(frame))) > mostWaits {
		c.closed, c.late = true, true
	}
	if kind == bye {
		c.closed = true
	}
	c.more.Signal()
}

func (c *visitor) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.more.Signal()
}

// drop forgets what the client never read.
func (c *visitor) drop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.all.Add(-c.waits)
	c.queue, c.waits, c.closed = nil, 0, true
}

func (c *visitor) write() {
	defer c.conn.Close()
	for {
		c.mu.Lock()
		for len(c.queue) == 0 && !c.closed {
			c.more.Wait()
		}
		if len(c.queue) == 0 || c.late {
			c.mu.Unlock()
			return
		}
		frame := c.queue[0]
		c.queue = c.queue[1:]
		c.waits -= int64(len(frame))
		c.all.Add(-int64(len(frame)))
		c.mu.Unlock()
		if _, err := c.conn.Write(frame); err != nil {
			c.close()
			return
		}
	}
}

var errFrame = errors.New("this isn't how a WebSocket talks")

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
		data := make([]byte, n)
		if _, err := io.ReadFull(from, data); err != nil {
			return err
		}
		for i := range data {
			data[i] ^= mask[i%4]
		}
		switch kind {
		case bye:
			c.put(bye, data[:min(len(data), 2)])
			return nil
		case ping:
			c.put(pong, data)
			continue
		case pong:
			continue
		case inText, inBytes:
			if open {
				return errFrame
			}
			whole, open = data, true
		case 0:
			if !open {
				return errFrame
			}
			whole = append(whole, data...)
		default:
			return errFrame
		}
		if last {
			hear(whole)
			whole, open = nil, false
		}
	}
}
