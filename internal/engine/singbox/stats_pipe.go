package singbox

import (
	"bufio"
	"context"
	"io"
)

// NewStatsPipe reads only the counters of the VPN outbound. The child
// receives its config over a separate pipe, never over the stats channel.
func NewStatsPipe(in io.Writer, out io.Reader, done <-chan struct{}) func(context.Context) (uint64, uint64, error) {
	meter := newStatsReader(in, done)
	go func() {
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			meter.receive(lines.Text())
		}
	}()
	return meter.read
}
