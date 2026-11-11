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

// Dial connects to the service pipe.
func Dial(ctx context.Context, name string) (*Client, error) {
	conn, err := winio.DialPipeContext(ctx, name)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, pending: map[string]chan wireMsg{}, events: make(chan Event, 128), done: make(chan struct{})}
	go c.readLoop()
	return c, nil
}

func (c *Client) readLoop() {
	defer func() {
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
			default: // GUI is behind; drop rather than stall replies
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
