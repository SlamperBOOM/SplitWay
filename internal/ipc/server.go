package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"

	"github.com/Microsoft/go-winio"
)

// PipeName is the service pipe.
const PipeName = `\\.\pipe\CustomVPNClient`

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
	Router *Router

	mu    sync.Mutex
	conns map[*serverConn]struct{}
}

type serverConn struct {
	c  net.Conn
	mu sync.Mutex // serializes writes
}

func (sc *serverConn) write(msg Response) error {
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	_, err = sc.c.Write(append(b, '\n'))
	return err
}

// NewServer returns a server for r.
func NewServer(r *Router) *Server {
	return &Server{Router: r, conns: map[*serverConn]struct{}{}}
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
	sc := &serverConn{c: c}
	s.mu.Lock()
	s.conns[sc] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, sc)
		s.mu.Unlock()
		_ = c.Close()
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

// Publish sends an event to every connected client.
func (s *Server) Publish(event string, data any) {
	s.mu.Lock()
	conns := make([]*serverConn, 0, len(s.conns))
	for sc := range s.conns {
		conns = append(conns, sc)
	}
	s.mu.Unlock()
	for _, sc := range conns {
		_ = sc.write(Response{V: ProtocolVersion, Event: event, Data: data})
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
