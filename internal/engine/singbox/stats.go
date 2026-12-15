package singbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

const statsPrefix = "SWSTATS/1 "

var errStatsUnavailable = errors.New("singbox: traffic statistics unavailable")

// A reader belongs to exactly one child. Its only transport is the child's
// inherited pipes. The nonce keeps late responses out of subsequent samples.
type statsReader struct {
	done     <-chan struct{}
	requests chan string
	replies  chan string
	stopped  chan struct{}
	mu       sync.Mutex
}

func newStatsReader(stdin io.Writer, done <-chan struct{}) *statsReader {
	s := &statsReader{
		done:     done,
		requests: make(chan string),
		replies:  make(chan string, 4),
		stopped:  make(chan struct{}),
	}
	// A synchronous Windows pipe write can stall until the child exits.
	// Use a single writer per process, never one goroutine per request.
	go func() {
		defer close(s.stopped)
		for {
			select {
			case <-done:
				return
			case line := <-s.requests:
				if _, err := io.WriteString(stdin, line+"\n"); err != nil {
					return
				}
			}
		}
	}()
	return s
}

// Never block the child's output drain. An overfull pipe costs one sample.
func (s *statsReader) receive(line string) {
	select {
	case s.replies <- line:
	default:
	}
}

func (s *statsReader) read(ctx context.Context) (uint64, uint64, error) {
	if !s.mu.TryLock() {
		return 0, 0, errStatsUnavailable
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return 0, 0, errStatsUnavailable
	}
	request := statsPrefix + hex.EncodeToString(id[:])
	select {
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	case <-s.stopped:
		return 0, 0, errStatsUnavailable
	case s.requests <- request:
	}
	for {
		select {
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		case <-s.done:
			return 0, 0, errStatsUnavailable
		case <-s.stopped:
			return 0, 0, errStatsUnavailable
		case line := <-s.replies:
			payload, match := strings.CutPrefix(line, request+" ")
			if !match {
				continue
			}
			// The production core returns exactly the two non-negative
			// int64 vpn counters. Reject lab frames with extra bypass data.
			a, b, _ := strings.Cut(payload, " ")
			up, errUp := strconv.ParseUint(a, 10, 63)
			down, errDown := strconv.ParseUint(b, 10, 63)
			if errUp != nil || errDown != nil {
				return 0, 0, errStatsUnavailable
			}
			return up, down, nil
		}
	}
}
