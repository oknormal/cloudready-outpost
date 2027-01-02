// Package local is how a command such as "outpost status" talks with Outpost while it runs. It is a socket in the folder of the settings,
// which only the person can open, and not a port. Whoever gets at it could also change the settings, so it has to be closed for agents too.
package local

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/moves"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// What a command can ask for.
const (
	Look   = "look"
	Reload = "reload"
	// Restart starts the agents again that have earlier settings.
	Restart = "restart"
	Decide  = "decide"
	Answer  = "answer"
	// Seen takes an agent that didn't come back off the list.
	Seen = "seen"
	// AnswerProposal is for what an agent of the person wants to change in the settings.
	AnswerProposal = "propose-answer"
	// Connect and Leave are the answers to one of State.Open. Leave also disconnects a product that is connected, in either way.
	Connect = "connect"
	Leave   = "leave"
	// PlanMove, Move, UndoMove and FinishMove move projects. Only a person in a terminal is ever asked about that.
	PlanMove   = "plan-move"
	Move       = "move"
	UndoMove   = "undo-move"
	FinishMove = "finish-move"
	// Update updates Outpost now, after the person said yes to that in a terminal or on the desktop.
	Update = "update"
	// Check looks for a newer version now, and installs nothing.
	Check = "check"
	// Test begins to test an agent of this computer, after the person said yes to its command. What came of it is in the State. AnswerTest is about a website that it
	// needs, and EndTest stops it, or takes away what it said.
	Test       = "test"
	AnswerTest = "answer-test"
	EndTest    = "end-test"
	// Pair looks at a pairing code, or at the replacement code of a product. What comes of it is State.Pairing, which the others are about, by its ID.
	Pair        = "pair"
	PairFolder  = "pair-folder"
	PairConnect = "pair-connect"
	PairCancel  = "pair-cancel"
	// Upgrades asks CloudReady which products can have a key of their own in place of the account, which State.Upgrades has then. Upgrade begins with one, as Pair.
	Upgrades = "upgrades"
	Upgrade  = "upgrade"
	// Allow is whether people of a product can run agents here.
	Allow = "allow"
	// StopAgent stops one agent and StopAgents all of them, and Outpost goes on.
	StopAgent  = "stop-agent"
	StopAgents = "stop-agents"
	// Migrate moves the chat of an agent in a terminal to Outpost: see State.Terminals.
	Migrate = "migrate"
	Quit    = "quit"
	// Front opens the window, or brings it to the front. That is all it does: it is for whoever starts Outpost from the apps while it runs, and it never
	// answers anything.
	Front = "front"
)

type asks struct {
	Do    string `json:"do"`
	About string `json:"about"` // the start for Decide and StopAgent, the request for Answer, the id for AnswerProposal, the product for Leave and PlanMove, the version for Update, the id for Move and UndoMove, the agent for Test, the code for Pair, the product for Upgrade and Allow, the hash for Migrate, and the test or the pairing for the others
	Yes   bool   `json:"yes"`   // for Test, that it is turned on when it works
	// Kind is for a Test of one that isn't known yet.
	Kind *settings.Kind `json:"kind"`
	// Website is for AnswerTest.
	Website string `json:"website"`
	// Agreed is for Connect.
	Agreed control.Agreed `json:"agreed"`
	// Folder is for PlanMove and PairFolder, and Projects are for Move.
	Folder   string   `json:"folder"`
	Projects []string `json:"projects"`
	// Token is for Front: what the desktop gave to the one that the person pressed, so that the window can come to the front.
	Token string `json:"token"`
	// Product is for Pair: the one whose key is replaced. An Outpost from before it refuses all that has it, so nothing else does.
	Product string `json:"product,omitzero"`
}

// Running is the Outpost that answers.
type Running struct {
	Control *control.Control
	// NoIcon says why there is no icon in the taskbar, or nothing.
	NoIcon func() string
	// Front opens the window, and says why when that doesn't work.
	Front func(token string) error
	Quit  func()
}

// Said is the answer.
type Said struct {
	State control.State `json:"state"`
	// Done says that it still waited for the decision, or that the agent for Migrate is still there.
	Done bool `json:"done"`
	// Failed is why it didn't work, for Restart, AnswerProposal, Connect, Leave, Allow, all that moves projects, all about a test, and the begin of a pairing.
	Failed string `json:"failed"`
	// Reasons are what was in the way, when nothing was moved because of something that the person can change.
	Reasons []string `json:"reasons"`
	// Moving is the answer to PlanMove.
	Moving control.Moving `json:"moving"`
	// NoIcon says why there is no icon in the taskbar. It is empty when there is one.
	NoIcon string `json:"noIcon"`
}

// ErrNotRunning says that Outpost isn't running, so there is nothing to talk with.
var ErrNotRunning = errors.New("Outpost isn't running")

// ErrOlder says that the Outpost that runs is from before this program, and doesn't know what it was asked.
var ErrOlder = errors.New("the Outpost that runs is older than this command. Start it again with: outpost stop, outpost start")

// later are those that it had no answer to in an earlier version. Then it closes the connection.
var later = []string{Pair, PairFolder, PairConnect, PairCancel, Upgrades, Upgrade, Allow, StopAgent, StopAgents, Migrate, Seen, AnswerProposal}

const patience = 5 * time.Second

// moving is how long everything about moving projects can take: all of their files are looked at.
const moving = 15 * time.Minute

// opening is how long the window can take, also when Outpost has just started.
const opening = 50 * time.Second

// checking is how long a look for a newer version can take.
const checking = update.CheckTakes + patience

// Serve answers until ctx ends. Only one program can do that, so Outpost needs the lock before.
func Serve(ctx context.Context, path string, r Running) error {
	os.Remove(path) // left behind by one that crashed
	socket, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" { // there the folder is what is closed
		if err := os.Chmod(path, 0o600); err != nil {
			socket.Close()
			return err
		}
	}
	context.AfterFunc(ctx, func() { socket.Close() })
	go func() {
		for {
			line, err := socket.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(time.Second / 10)
				continue
			}
			go serve(line, r)
		}
	}()
	return nil
}

func serve(line net.Conn, r Running) {
	c := r.Control
	defer line.Close()
	line.SetDeadline(time.Now().Add(patience))
	var asked asks
	if json.UnmarshalRead(io.LimitReader(line, 64<<10), &asked, json.RejectUnknownMembers(true)) != nil {
		return
	}
	var said Said
	switch asked.Do {
	case Look:
	case Reload:
		c.Reload()
	case Restart:
		_, err := c.Restart("in a terminal")
		said.Failed = failed(err)
	case Decide, Answer, Seen, AnswerProposal:
		if c.OfAgent(peer(line)) { // only a person can answer
			return
		}
		switch asked.Do {
		case Answer:
			said.Done = c.Answer(asked.About, asked.Yes)
		case Seen:
			said.Done = c.Seen(asked.About)
		case AnswerProposal:
			var err error
			said.Done, err = c.AnswerProposal(asked.About, asked.Yes, "in a terminal")
			said.Failed = failed(err)
		default:
			said.Done = c.Decide(asked.About, asked.Yes)
		}
	case Connect:
		said.Failed = failed(c.Connect(asked.Agreed))
	case Leave:
		said.Failed = failed(c.DisconnectProduct(asked.About))
	case PlanMove, Move, UndoMove, FinishMove:
		line.SetDeadline(time.Now().Add(moving))
		var err error
		switch ctx := context.Background(); asked.Do {
		case PlanMove:
			said.Moving, err = c.PlanMove(ctx, asked.About, asked.Folder)
		case Move:
			err = c.Move(ctx, asked.About, asked.Projects)
		case UndoMove:
			err = c.UndoMove(ctx, asked.About)
		default:
			err = c.FinishMove(ctx)
		}
		said.Failed, said.Reasons = failed(err), moves.Reasons(err)
	case Update:
		c.UpdateNow(asked.About)
	case Check:
		line.SetDeadline(time.Now().Add(checking))
		c.CheckUpdate()
	case Test:
		if asked.Kind != nil {
			said.Failed = failed(c.Try(*asked.Kind, asked.Yes, "in a terminal"))
		} else {
			said.Failed = failed(c.TryAgain(asked.About, asked.Yes, "in a terminal"))
		}
	case AnswerTest:
		said.Failed = failed(c.AnswerTrial(asked.About, asked.Website, asked.Yes))
	case EndTest:
		said.Failed = failed(c.EndTrial(asked.About))
	case Pair:
		c.CancelPairing() // one that nobody finished, such as in a terminal that was closed
		if asked.Product != "" {
			said.Failed = failed(c.BeginProductRotation(asked.Product, asked.About))
		} else {
			said.Failed = failed(c.BeginPairing(asked.About))
		}
	case PairFolder:
		c.SetPairingFolder(asked.About, asked.Folder)
	case PairConnect:
		c.ConnectPairing(asked.About)
	case PairCancel:
		if c.Look().Pairing.ID == asked.About {
			c.CancelPairing()
		}
	case Upgrades:
		c.RefreshMigrations()
	case Upgrade:
		said.Failed = failed(c.BeginProductUpgrade(asked.About))
	case Allow:
		said.Failed = failed(c.SetProductAccess(asked.About, asked.Yes))
	case StopAgent:
		c.StopAgent(asked.About)
	case StopAgents:
		c.Log("Stopping all agents, in a terminal")
		c.StopAll()
	case Migrate:
		said.Done = c.Migrate(asked.About)
	case Quit:
		defer r.Quit()
	case Front:
		line.SetDeadline(time.Now().Add(opening))
		json.MarshalWrite(line, Said{Failed: failed(r.Front(asked.Token))})
		return
	default:
		return
	}
	if asked.Do == Look {
		said.NoIcon = r.NoIcon()
	}
	said.State = c.Look()
	json.MarshalWrite(line, said)
}

func failed(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Ask asks the one that runs. about and yes are for what needs no more than that.
func Ask(path, do, about string, yes bool) (Said, error) {
	return send(path, asks{Do: do, About: about, Yes: yes})
}

// AskToMove is for PlanMove, Move, UndoMove, FinishMove and PairFolder.
func AskToMove(path, do, about, folder string, projects []string) (Said, error) {
	return send(path, asks{Do: do, About: about, Folder: folder, Projects: projects})
}

// LookAtCode is Pair. Without a product, the code is for a new one.
func LookAtCode(path, code, product string) (Said, error) {
	return send(path, asks{Do: Pair, About: code, Product: product})
}

// TestNew is Test for an agent that isn't known yet, which is turned on when it works.
func TestNew(path string, kind settings.Kind) (Said, error) {
	return send(path, asks{Do: Test, Kind: &kind, Yes: true})
}

// AnswerSite is AnswerTest.
func AnswerSite(path, test, website string, yes bool) (Said, error) {
	return send(path, asks{Do: AnswerTest, About: test, Website: website, Yes: yes})
}

// Agree is Connect.
func Agree(path string, agreed control.Agreed) (Said, error) {
	return send(path, asks{Do: Connect, Agreed: agreed})
}

// ToFront is Front.
func ToFront(path, token string) error {
	letForward()
	said, err := send(path, asks{Do: Front, Token: token})
	if err == nil && said.Failed != "" {
		err = errors.New(said.Failed)
	}
	return err
}

func send(path string, what asks) (Said, error) {
	var said Said
	line, err := net.DialTimeout("unix", path, patience)
	if err != nil {
		return said, ErrNotRunning
	}
	defer line.Close()
	line.SetDeadline(time.Now().Add(patience))
	if slices.Contains([]string{PlanMove, Move, UndoMove, FinishMove}, what.Do) {
		line.SetDeadline(time.Now().Add(moving))
	} else if what.Do == Front {
		line.SetDeadline(time.Now().Add(opening))
	} else if what.Do == Check {
		line.SetDeadline(time.Now().Add(checking))
	}
	if err := json.MarshalWrite(line, what); err != nil {
		return said, err
	}
	if half, ok := line.(*net.UnixConn); ok {
		half.CloseWrite() // says that this was all
	}
	err = json.UnmarshalRead(line, &said)
	if err != nil && slices.Contains(later, what.Do) && !errors.Is(err, os.ErrDeadlineExceeded) {
		return said, ErrOlder
	}
	return said, err
}
