// Package bridge gives an agent tools of Outpost and of CloudReady. The agent starts "outpost bridge", as it starts any MCP server on its computer, and that
// only passes lines between the agent and a socket of the Outpost that runs. Nothing is decided in the bridge, and it knows no key.
package bridge

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/loose"
)

const word = "bridge"

// Hook is the bridge itself. main calls it first of all, because it also runs in the sandbox, where nothing of Outpost can be read.
func Hook() {
	if len(os.Args) > 1 && os.Args[1] == DeployCommand {
		code, err := deploy(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, "outpost deploy-ref:", err)
		}
		os.Exit(code)
	}
	if len(os.Args) != 3 || os.Args[1] != word {
		return
	}
	if err := pass(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "outpost bridge:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// Arguments are those with which this program is the bridge to that socket.
func Arguments(socket string) []string { return []string{word, socket} }

func pass(socket string) error {
	there, err := dial(socket)
	if err != nil {
		return err
	}
	defer there.Close()
	over := make(chan error, 2)
	go func() { _, err := io.Copy(there, os.Stdin); over <- err }()
	go func() { _, err := io.Copy(os.Stdout, there); over <- err }()
	return <-over
}

// longest is the longest line of an agent, such as one with a picture in it.
const longest = 64 << 20

// Serve answers at a socket until the function that it gives is called, which waits until nothing runs any more. `answer` gets each request, several at a time,
// and its ctx ends when the agent takes the request back or goes away.
func Serve(ctx context.Context, socket string, answer func(ctx context.Context, message jsontext.Value) any) (end func(), err error) {
	l, err := listen(socket)
	if err != nil {
		return nil, err
	}
	ctx, over := context.WithCancel(ctx)
	var working sync.WaitGroup
	working.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			working.Go(func() { serve(ctx, c, answer) })
		}
	})
	return func() {
		over()
		l.Close()
		working.Wait()
	}, nil
}

func serve(ctx context.Context, c net.Conn, answer func(context.Context, jsontext.Value) any) {
	ctx, over := context.WithCancel(ctx)
	defer context.AfterFunc(ctx, func() { c.Close() })()
	var working sync.WaitGroup
	defer working.Wait()
	defer over()
	var mu sync.Mutex
	open := map[string]context.CancelFunc{}
	r := bufio.NewReaderSize(c, 1<<16)
	for {
		line, err := Line(r)
		if err != nil {
			return
		}
		var m struct {
			ID     jsontext.Value `json:"id"`
			Method string         `json:"method"`
			Params struct {
				Request jsontext.Value `json:"requestId"`
				Meta    struct {
					Progress jsontext.Value `json:"progressToken"`
				} `json:"_meta"`
			} `json:"params"`
		}
		if line, err = loose.Unmarshal(line, &m); err != nil || m.Method == "" {
			continue
		}
		if len(m.ID) == 0 {
			if m.Method == "notifications/cancelled" {
				mu.Lock()
				if stop := open[string(m.Params.Request)]; stop != nil {
					stop()
				}
				mu.Unlock()
			}
			continue
		}
		one, stop := context.WithCancel(ctx)
		id := string(m.ID)
		mu.Lock()
		open[id] = stop
		mu.Unlock()
		working.Go(func() {
			if token := m.Params.Meta.Progress; len(token) > 0 && token.Kind() != 'n' {
				working.Go(func() {
					progress(one, token, func(line []byte) {
						mu.Lock()
						defer mu.Unlock()
						if one.Err() == nil {
							c.Write(line)
						}
					})
				})
			}
			data, err := loose.Marshal(answer(one, line))
			mu.Lock()
			defer mu.Unlock()
			// Stop progress before a waiting writer can send another notification.
			defer stop()
			delete(open, id)
			if err == nil && one.Err() == nil {
				c.Write(append(data, '\n'))
			}
		})
	}
}

// breath is how often an agent hears that a tool still works, such as while the person is asked. Many give up on one that says nothing for a minute.
var breath = 10 * time.Second

// progress says so until ctx ends, to an agent that wants to hear it.
func progress(ctx context.Context, token jsontext.Value, write func([]byte)) {
	for n := 1; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(breath):
		}
		data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{"progressToken": token, "progress": n}})
		if err != nil {
			return
		}
		write(append(data, '\n'))
	}
}

// Line reads one line, and fails when that is too long.
func Line(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		line = append(line, part...)
		if err == nil {
			return line, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
		if len(line) > longest {
			return nil, errors.New("a line is too long")
		}
	}
}
