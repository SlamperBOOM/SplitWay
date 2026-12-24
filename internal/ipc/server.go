//go:build windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
)

// PipeName is the service pipe.
const PipeName = `\\.\pipe\Splitway`

// PipeSDDL grants full access to SYSTEM and Administrators and read/write to interactive
// users only (contracts/ipc-api.md). Network logons and services get nothing.
const PipeSDDL = "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)"

// Listen opens the named pipe with the service ACL.
func Listen(name string) (net.Listener, error) {
	return winio.ListenPipe(name, &winio.PipeConfig{
		SecurityDescriptor: PipeSDDL,
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
}

// Server serves a Router over a listener and broadcasts events to all clients.
type Server struct {
	Router   *Router
	Identify func(net.Conn) (Identity, error)

	mu    sync.Mutex
	conns map[*serverConn]struct{}
}

const (
	eventLimit   = 64
	writeTimeout = 5 * time.Second
)

type queuedEvent struct {
	traffic bool
	line    []byte
}

type serverConn struct {
	c        net.Conn
	mu       sync.Mutex // serializes writes, never held by Publish
	handleMu sync.Mutex // excludes Close while looking up a pipe handle
	closed   bool
	queue    []queuedEvent // protected by Server.mu
	wake     chan struct{}
	cancel   context.CancelFunc
}

func (sc *serverConn) close() {
	sc.handleMu.Lock()
	defer sc.handleMu.Unlock()
	sc.closed = true
	_ = sc.c.Close()
}

func (s *Server) identity(sc *serverConn) Identity {
	sc.handleMu.Lock()
	defer sc.handleMu.Unlock()
	if sc.closed || s.Identify == nil {
		return Identity{}
	}
	who, err := s.Identify(sc.c)
	if err != nil {
		return Identity{}
	}
	return who
}

func (sc *serverConn) write(msg Response) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return sc.writeLine(append(b, '\n'))
}

func (sc *serverConn) writeLine(line []byte) error {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if err := sc.c.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	_, err := sc.c.Write(line)
	return err
}

// NewServer returns a server for r.
func NewServer(r *Router) *Server {
	return &Server{Router: r, Identify: identifyPipe, conns: map[*serverConn]struct{}{}}
}

// Serve accepts connections until ctx is done or the listener fails.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	go func() { <-ctx.Done(); _ = l.Close() }()
	for {
		c, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.handle(ctx, c)
	}
}

func (s *Server) handle(ctx context.Context, c net.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sc := &serverConn{c: c, wake: make(chan struct{}, 1), cancel: cancel}
	context.AfterFunc(ctx, sc.close)
	ctx = context.WithValue(ctx, callerKey{}, func() Identity { return s.identity(sc) })
	go s.sendEvents(ctx, sc)
	s.mu.Lock()
	s.conns[sc] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, sc)
		s.mu.Unlock()
	}()
	r := bufio.NewReaderSize(c, 64<<10)
	for {
		line, err := readLine(r, MaxMessageSize)
		if errors.Is(err, errTooLong) {
			if sc.write(errResp("", Errorf(CodeBadRequest, "message exceeds %d bytes", MaxMessageSize))) != nil {
				return
			}
			continue
		}
		if err != nil {
			return
		}
		if len(line) == 0 {
			continue
		}
		if sc.write(s.Router.Dispatch(ctx, line)) != nil {
			return
		}
	}
}

// Publish never waits for a pipe write. Marshal once while the publisher
// owns the data and keep the same event order for all healthy clients.
func (s *Server) Publish(event string, data any) {
	b, err := json.Marshal(Response{V: ProtocolVersion, Event: event, Data: data})
	if err != nil {
		return
	}
	e := queuedEvent{traffic: event == "session.traffic", line: append(b, '\n')}
	s.mu.Lock()
	defer s.mu.Unlock()
	for sc := range s.conns {
		n := len(sc.queue)
		switch {
		case e.traffic && n > 0 && sc.queue[n-1].traffic:
			sc.queue[n-1] = e
		case n < eventLimit:
			sc.queue = append(sc.queue, e)
		case !e.traffic:
			// Force a new snapshot on reconnect instead of silently losing state.
			sc.cancel()
		}
		select {
		case sc.wake <- struct{}{}:
		default:
		}
	}
}

func (s *Server) sendEvents(ctx context.Context, sc *serverConn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-sc.wake:
		}
		for ctx.Err() == nil {
			s.mu.Lock()
			if len(sc.queue) == 0 {
				s.mu.Unlock()
				break
			}
			e := sc.queue[0]
			sc.queue[0] = queuedEvent{}
			sc.queue = sc.queue[1:]
			s.mu.Unlock()
			if sc.writeLine(e.line) != nil {
				sc.cancel()
				return
			}
		}
	}
}

var errTooLong = errors.New("line too long")

// readLine reads one '\n'-terminated line of at most max bytes. A longer line is discarded
// up to its newline and errTooLong is returned, so the connection stays usable.
func readLine(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > max+1 {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = r.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			return nil, errTooLong
		}
		buf = append(buf, chunk...)
		switch {
		case err == nil:
			return buf[:len(buf)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(buf) > 0:
			return buf, nil
		default:
			return nil, err
		}
	}
}
