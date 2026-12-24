package linux

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"

	"splitway/internal/rules"
)

const (
	Socket = "/run/splitway.sock"
	// Bound untrusted input before decoding (20,000 rules including presets plus one profile).
	maxFrame  = 8 << 20
	Handshake = 4 * time.Second
	Heartbeat = 5 * time.Second
)

// A session belongs to one open socket. Closing the writer requests cancellation.
// There is deliberately no command to take over or disconnect another user's VPN.
const MaxProbes = 64

type ProbeLinks []string

func (l *ProbeLinks) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return errors.New("expected array")
	}
	for d.More() {
		if len(*l) >= MaxProbes {
			return errors.New("too many probes")
		}
		var raw string
		if e := d.Decode(&raw); e != nil {
			return e
		}
		*l = append(*l, raw)
	}
	_, err := d.Token()
	return err
}

type Request struct {
	Relays     RelayAddresses `json:"relays,omitempty"`
	Probes     ProbeLinks     `json:"probes,omitempty"`
	Resume     bool           `json:"resume,omitempty"`
	Stats      bool           `json:"stats,omitempty"`
	LAN        bool           `json:"lan,omitempty"`
	KillSwitch bool           `json:"killSwitch,omitempty"`
	Action     string         `json:"action"`
	Link       string         `json:"link,omitempty"`
	Mode       rules.Mode     `json:"mode,omitempty"`
	Rules      RuleBatch      `json:"rules,omitempty"`
}

type Reply struct {
	Measurements []int64 `json:"measurements,omitempty"`
	BytesUp      uint64  `json:"bytesUp,omitempty"`
	BytesDown    uint64  `json:"bytesDown,omitempty"`
	DelayMS      int64   `json:"delayMs,omitempty"`
	Blocked      bool    `json:"blocked,omitempty"`
	State        string  `json:"state"`
	Code         string  `json:"code,omitempty"`
}

// ReadRequest preserves the reader for EOF detection, including pipelined input.
func ReadRequest(reader *bufio.Reader) (Request, error) {
	var req Request
	var line bytes.Buffer
	for {
		part, err := reader.ReadSlice('\n')
		if line.Len()+len(part) > maxFrame {
			return req, errors.New("frame too large")
		}
		line.Write(part)
		if err == nil {
			break
		}
		if err != bufio.ErrBufferFull {
			return req, err
		}
	}
	decoder := json.NewDecoder(&line)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(struct{})) != io.EOF || (len(req.Relays) > 0 && (req.Action != "connect" || !req.Resume || !req.KillSwitch)) {
		return Request{}, errors.New("invalid request")
	}
	return req, nil
}

// RuleBatch limits allocations even for a frame filled with empty objects.
type RuleBatch []rules.Rule

func (list *RuleBatch) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if start, err := d.Token(); err != nil || start != json.Delim('[') {
		return errors.New("expected rule array")
	}
	for d.More() {
		if len(*list) >= rules.MaxListRules {
			return errors.New("too many rules")
		}
		var rule rules.Rule
		if err := d.Decode(&rule); err != nil {
			return err
		}
		*list = append(*list, rule)
	}
	_, err := d.Token()
	return err
}
