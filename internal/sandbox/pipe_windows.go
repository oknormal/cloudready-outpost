package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/oknormal/cloudready-outpost/internal/sandbox/psec"
)

// A box and what is outside of it talk over named pipes: a box has a network of its own, and a pipe can be opened for one box alone.

var (
	kernel         = syscall.NewLazyDLL("kernel32.dll")
	createPipe     = kernel.NewProc("CreateNamedPipeW")
	connectPipe    = kernel.NewProc("ConnectNamedPipe")
	overlapped     = kernel.NewProc("GetOverlappedResult")
	createEvent    = kernel.NewProc("CreateEventW")
	pipeClient     = kernel.NewProc("GetNamedPipeClientProcessId")
	finalPath      = kernel.NewProc("GetFinalPathNameByHandleW")
	advapi         = syscall.NewLazyDLL("advapi32.dll")
	fromText       = advapi.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	errPipeBusy    = syscall.Errno(231)
	errPipeWaiting = syscall.Errno(535) // ERROR_PIPE_CONNECTED: the other side was faster
)

// What the other side may do with a pipe: read and write, and not make another end of it, which GENERIC_WRITE would include.
const readWrite = 0x12019b

// pipeName is how the names of all pipes of Outpost begin.
const pipeName = `\\.\pipe\cloudready-outpost-`

type pipeServer struct {
	name string
	who  *syscall.SecurityAttributes
	next syscall.Handle
}

// newPipe makes a pipe that only the person and one box can open, or without a box only the person.
func newPipe(box string) (*pipeServer, error) {
	me, err := user.Current()
	if err != nil {
		return nil, err
	}
	// The last part is needed because everything in a box has a low integrity level
	rights := fmt.Sprintf("D:P(A;;GA;;;%s)(A;;%#x;;;%s)S:(ML;;NW;;;LW)", me.Uid, readWrite, box)
	if box == "" {
		rights = fmt.Sprintf("D:P(A;;GA;;;%s)", me.Uid)
	}
	text, _ := syscall.UTF16PtrFromString(rights)
	var descriptor uintptr // Stays for as long as the program does
	if ok, _, err := fromText.Call(uintptr(unsafe.Pointer(text)), 1, uintptr(unsafe.Pointer(&descriptor)), 0); ok == 0 {
		return nil, err
	}
	random := make([]byte, 16)
	rand.Read(random)
	p := &pipeServer{name: pipeName + hex.EncodeToString(random), who: &syscall.SecurityAttributes{SecurityDescriptor: descriptor}}
	p.who.Length = uint32(unsafe.Sizeof(*p.who))
	const first = 0x80000 // Fails if somebody has the name already
	p.next, err = p.end(first)
	return p, err
}

func (p *pipeServer) end(flags uintptr) (syscall.Handle, error) {
	name, _ := syscall.UTF16PtrFromString(p.name)
	const duplex, noRemote, size = 3 | syscall.FILE_FLAG_OVERLAPPED, 8, 1 << 16
	h, _, err := createPipe.Call(uintptr(unsafe.Pointer(name)), duplex|flags, noRemote, 255, size, size, 0, uintptr(unsafe.Pointer(p.who)))
	if syscall.Handle(h) == syscall.InvalidHandle {
		return 0, err
	}
	return syscall.Handle(h), nil
}

// accept waits for the next one that opens the pipe. Only one at a time may call it.
func (p *pipeServer) accept() (*os.File, syscall.Handle, error) {
	event, _, err := createEvent.Call(0, 1, 0, 0)
	if event == 0 {
		return nil, 0, err
	}
	defer syscall.CloseHandle(syscall.Handle(event))
	h := p.next
	o := &syscall.Overlapped{HEvent: syscall.Handle(event)}
	if ok, _, err := connectPipe.Call(uintptr(h), uintptr(unsafe.Pointer(o))); ok == 0 && err != errPipeWaiting {
		var n uint32
		if err == syscall.ERROR_IO_PENDING {
			if ok, _, err = overlapped.Call(uintptr(h), uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&n)), 1); ok != 0 {
				err = nil
			}
		}
		if err != nil { // Such as one that has gone again
			syscall.CloseHandle(h)
			var again error
			if p.next, again = p.end(0); again != nil {
				return nil, 0, again
			}
			return nil, 0, nil
		}
	}
	if p.next, err = p.end(0); err != nil {
		syscall.CloseHandle(h)
		return nil, 0, err
	}
	return os.NewFile(uintptr(h), p.name), h, nil
}

// serve calls f for each one that opens the pipe.
func (p *pipeServer) serve(f func(*os.File, syscall.Handle)) {
	for {
		c, h, err := p.accept()
		if err != nil {
			time.Sleep(50 * time.Millisecond)
		} else if c != nil {
			go func() {
				defer c.Close()
				f(c, h)
			}()
		}
	}
}

func dialPipe(name string) (*os.File, error) {
	at, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		h, err := syscall.CreateFile(at, readWrite, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return os.NewFile(uintptr(h), name), nil
		}
		if err != errPipeBusy && err != syscall.ERROR_FILE_NOT_FOUND || time.Now().After(end) {
			return nil, err
		}
	}
}

// join passes on between two connections until one of them ends.
func join(a, b io.ReadWriteCloser) {
	var once sync.Once
	done := make(chan struct{})
	end := func() { a.Close(); b.Close(); close(done) }
	go func() {
		io.Copy(a, b)
		once.Do(end)
	}()
	io.Copy(b, a)
	once.Do(end)
	<-done
}

// toPipe answers on a port of localhost in a box with what is behind a pipe.
func toPipe(name string) (port int, err error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			go func() {
				defer c.Close()
				if p, err := dialPipe(name); err == nil {
					join(c, p)
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// clientOf is the process at the other end of a pipe that was made for this box. Windows only knows the number that it had when it opened the pipe, and gives the
// number of a program that ended to another one. So it only counts when it is in the box: what it has open goes to a command.
func clientOf(h syscall.Handle, box string) (process syscall.Handle, pid uint32, err error) {
	if ok, _, err := pipeClient.Call(uintptr(h), uintptr(unsafe.Pointer(&pid))); ok == 0 {
		return 0, 0, err
	}
	const duplicate, look = 0x40, 0x1000
	if process, err = syscall.OpenProcess(duplicate|look|syscall.SYNCHRONIZE, false, pid); err != nil {
		return 0, 0, err
	}
	is, err := identity(process)
	if err == nil && is != box {
		err = errors.New("it is in another one")
	}
	if err != nil {
		syscall.CloseHandle(process)
		return 0, 0, fmt.Errorf("a program that isn't in the sandbox of the agent asked for a command: %w", err)
	}
	return process, pid, nil
}

// stream takes what a program has open at this number. 0 stands for nothing. Windows takes negative numbers for the process or the thread that copies, which
// is this one and not in a box.
func stream(from syscall.Handle, number uintptr) (h syscall.Handle, err error) {
	if int(number) <= 0 {
		return 0, syscall.EINVAL
	}
	me, _ := syscall.GetCurrentProcess()
	err = syscall.DuplicateHandle(from, syscall.Handle(number), me, &h, 0, false, syscall.DUPLICATE_SAME_ACCESS)
	return h, err
}

// names of files have to work in a box: without that, git and Node.js fail in ways that nobody understands.
func finalNames(folder string) error {
	f, err := os.Open(folder)
	if err != nil {
		return err
	}
	defer f.Close()
	name := make([]uint16, 1024)
	if n, _, err := finalPath.Call(f.Fd(), uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)), 0); n == 0 {
		return fmt.Errorf("Windows has to be updated first. Its sandbox can't tell the full name of a folder: %w", err)
	}
	return nil
}

func identity(process syscall.Handle) (string, error) {
	id, err := psec.Identity(process)
	if err == nil && id == "" {
		err = errors.New("the box has no identity")
	}
	return id, err
}

// PipeListener is a net.Listener at a pipe that only the person can open. Its address is the name of the pipe.
type PipeListener struct {
	pipe  *pipeServer
	comes chan net.Conn
	over  chan struct{}
	once  sync.Once
}

// ListenPipe makes one.
func ListenPipe() (*PipeListener, error) {
	pipe, err := newPipe("")
	if err != nil {
		return nil, err
	}
	l := &PipeListener{pipe: pipe, comes: make(chan net.Conn), over: make(chan struct{})}
	go func() {
		for {
			c, _, err := pipe.accept()
			select {
			case <-l.over:
				if c != nil {
					c.Close()
				}
				syscall.CloseHandle(pipe.next)
				return
			default:
			}
			if err != nil {
				time.Sleep(50 * time.Millisecond)
				continue
			} else if c == nil {
				continue
			}
			select {
			case l.comes <- pipeConn{c, pipe}:
			case <-l.over:
				c.Close()
				syscall.CloseHandle(pipe.next)
				return
			}
		}
	}()
	return l, nil
}

func (l *PipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.comes:
		return c, nil
	case <-l.over:
		return nil, net.ErrClosed
	}
}

func (l *PipeListener) Close() error {
	l.once.Do(func() {
		close(l.over)
		if c, err := dialPipe(l.pipe.name); err == nil { // so that nothing waits for one any more
			c.Close()
		}
	})
	return nil
}

func (l *PipeListener) Addr() net.Addr { return l.pipe }

func (p *pipeServer) Network() string { return "pipe" }
func (p *pipeServer) String() string  { return p.name }

// pipeConn is an end of a pipe as a net.Conn.
type pipeConn struct {
	*os.File
	pipe *pipeServer
}

func (c pipeConn) LocalAddr() net.Addr  { return c.pipe }
func (c pipeConn) RemoteAddr() net.Addr { return c.pipe }

// DialPipe opens one by its name.
func DialPipe(name string) (io.ReadWriteCloser, error) { return dialPipe(name) }
