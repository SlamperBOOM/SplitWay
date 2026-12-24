//go:build windows

package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// Event is a service-to-GUI event as received by the client.
type Event struct {
	Name string
	Data json.RawMessage
}

// wireMsg is the client-side decoding of Response.
type wireMsg struct {
	V      int             `json:"v"`
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *Error          `json:"error"`
	Event  string          `json:"event"`
	Data   json.RawMessage `json:"data"`
}

// ErrClosed is returned by Call after the connection is gone.
var ErrClosed = errors.New("ipc: connection closed")

// Client is a GUI-side connection to the service.
type Client struct {
	conn    net.Conn
	wmu     sync.Mutex
	mu      sync.Mutex
	pending map[string]chan wireMsg
	events  chan Event
	nextID  atomic.Uint64
	done    chan struct{}
}

// Dial connects to a local test endpoint. The GUI uses DialService.
func Dial(ctx context.Context, name string) (*Client, error) {
	return dial(ctx, name, nil)
}

// DialService checks the actual pipe endpoint against the running service
// before starting the protocol, including the hello exchange.
func DialService(ctx context.Context, name string, servicePID func() (uint32, error)) (*Client, error) {
	if servicePID == nil {
		return nil, windows.ERROR_ACCESS_DENIED
	}
	return dial(ctx, name, servicePID)
}

func dial(ctx context.Context, name string, servicePID func() (uint32, error)) (*Client, error) {
	// Identification lets the service inspect this connection's token, without
	// granting the service the ability to act on our behalf.
	conn, err := winio.DialPipeAccessImpLevel(ctx, name, windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelIdentification)
	if err != nil {
		return nil, err
	}
	if servicePID != nil {
		if err := verifyService(conn, servicePID, pipeServerPID); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return newClient(conn), nil
}

func pipeServerPID(conn net.Conn) (uint32, error) {
	h, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return 0, windows.ERROR_INVALID_HANDLE
	}
	var pid uint32
	err := windows.GetNamedPipeServerProcessId(windows.Handle(h.Fd()), &pid)
	return pid, err
}

func verifyService(conn net.Conn, servicePID func() (uint32, error), serverPID func(net.Conn) (uint32, error)) error {
	expected, err := servicePID()
	if err != nil || expected == 0 {
		return windows.ERROR_ACCESS_DENIED
	}
	actual, err := serverPID(conn)
	if err != nil || actual != expected {
		return windows.ERROR_ACCESS_DENIED
	}
	return nil
}

func newClient(conn net.Conn) *Client {
	c := &Client{conn: conn, pending: map[string]chan wireMsg{}, events: make(chan Event, 128), done: make(chan struct{})}
	go c.readLoop()
	return c
}

func (c *Client) readLoop() {
	defer func() {
		_ = c.conn.Close()
		close(c.done)
		close(c.events)
	}()
	r := bufio.NewReaderSize(c.conn, 64<<10)
	for {
		line, err := readLine(r, MaxMessageSize)
		if errors.Is(err, errTooLong) {
			continue
		}
		if err != nil {
			return
		}
		var m wireMsg
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if m.Event != "" {
			select {
			case c.events <- Event{Name: m.Event, Data: m.Data}:
			default:
				// Counters can be sampled again. Losing a state change would
				// leave the GUI stale, so force a reconnect and a fresh snapshot.
				if m.Event != "session.traffic" {
					return
				}
			}
			continue
		}
		c.mu.Lock()
		ch := c.pending[m.ID]
		delete(c.pending, m.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
}

// Call sends a request and decodes the result into result (may be nil).
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	id := "req-" + strconv.FormatUint(c.nextID.Add(1), 10)
	req := Request{V: ProtocolVersion, ID: id, Method: method}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		req.Params = b
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	// The server cannot echo the id of a line it refused to read, so check the size here.
	if len(b) > MaxMessageSize {
		return Errorf(CodeBadRequest, "message exceeds %d bytes", MaxMessageSize)
	}
	ch := make(chan wireMsg, 1)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	c.wmu.Lock()
	_, err = c.conn.Write(append(b, '\n'))
	c.wmu.Unlock()
	if err != nil {
		return err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if result != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	case <-c.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Events yields service events; closed when the connection ends.
func (c *Client) Events() <-chan Event { return c.events }

// Done is closed when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }
