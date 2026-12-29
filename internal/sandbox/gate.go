package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"time"
)

// Not every agent asks before it runs a command. Those that start a shell or git reach this program first, see stand, and with a gate it waits there for what
// Outpost says, before anything runs. The socket for that is only in the box of the agent: what a command starts is a part of that command. A program that the
// agent starts without a shell doesn't come by here. The box still holds it.

// Command is what an agent wants to start.
type Command struct {
	Folder string
	// Argv has the name of the program first: of the shell or git that it really is, whatever the agent calls it.
	Argv []string
	// Set are the variables, as NAME=value, that the agent changed and that aren't harmless.
	Set []string
}

// Answer is what Config.Gate says about a Command. The zero value is a no.
type Answer struct {
	Allow bool
	Run   string   // text for bash that runs in place of it, when it isn't empty
	Why   string   // for the agent, when it is a no
	Set   []string // those of Command.Set that it has then
}

type gate struct {
	ask func(context.Context, Command) Answer
}

// Serve is a Way. Every question that is open ends with it.
func (g gate) Serve(l net.Listener) error {
	ctx, over := context.WithCancel(context.Background())
	defer over()
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond) // Such as too many files
			continue
		}
		go g.answer(ctx, c)
	}
}

// largest is more than the arguments of a program can be.
const largest = 16 << 20

func (g gate) answer(ctx context.Context, c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	var asked Command
	if json.NewDecoder(io.LimitReader(c, largest)).Decode(&asked) != nil || len(asked.Argv) == 0 {
		return
	}
	c.SetDeadline(time.Time{})
	ctx, gone := context.WithCancel(ctx)
	defer gone()
	go func() { // Nothing more comes but the end of the line, so this returns when the agent stopped the command
		io.Copy(io.Discard, c)
		gone()
	}()
	said := g.ask(ctx, asked)
	if ctx.Err() != nil {
		return
	}
	c.SetDeadline(time.Now().Add(10 * time.Second))
	json.NewEncoder(c).Encode(said)
}

// denial is what a command says that may not run.
type denial struct{ why string }

func (r denial) Error() string { return r.why }

// question asks at a connection to the gate.
func question(c io.ReadWriter, is Command) (said Answer, err error) {
	if json.NewEncoder(c).Encode(is) != nil || json.NewDecoder(c).Decode(&said) != nil {
		return said, errors.New("Outpost ended before it said anything about this command, so it doesn't run")
	}
	if !said.Allow {
		return said, denial{said.Why}
	}
	return said, nil
}

// asked waits for the answer about a command, and gives what runs then, with which variables of the agent.
func (in *inside) asked(p payload, args []string) (payload, []string, []string, error) {
	if in.Gate == "" || p.Program == "" && slices.Equal(args, []string{self, "sandbox-check", "-"}) { // the check comes before the agent
		return p, args, nil, nil
	}
	c, err := net.Dial("unix", in.Gate)
	if err != nil {
		return p, nil, nil, errors.New("nobody can be asked about this command, so it doesn't run")
	}
	defer c.Close()
	is := Command{p.Cwd, slices.Clone(p.Argv), in.changed(os.Environ())}
	if p.Program != "" {
		is.Argv[0] = p.Program
	}
	said, err := question(c, is)
	if err != nil {
		return p, nil, nil, err
	}
	if said.Run != "" {
		p.Program, p.Argv, args = "", []string{"/bin/bash", "-c", said.Run}, []string{said.Run}
	}
	return p, args, said.Set, nil
}
