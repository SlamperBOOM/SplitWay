package windows

import (
	"net"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
)

// netKick is signalled by the route-change callback; the callback cannot carry a Go pointer.
var netKick = make(chan struct{}, 1)

// resumed is signalled by the service handler when the PC wakes up (PBT_APMRESUMEAUTOMATIC).
var resumed = make(chan struct{}, 1)

var routeCallback = syscall.NewCallback(func(_, _ uintptr, _ uint32) uintptr {
	select {
	case netKick <- struct{}{}:
	default:
	}
	return 0
})

// netSettle is how long route changes must be quiet before the default route is compared: an
// adapter switch arrives as a burst of changes.
const netSettle = 2 * time.Second

// NetWatch is the NetWatcher: it reports NetworkChanged when the adapter carrying the IPv4
// default route switches, disappears, or comes back, ignoring this app's own adapters, and
// Resume after sleep (FR-023).
// shortcut: only the IPv4 default route is watched; an IPv6-only network change is not seen.
type NetWatch struct {
	ch      chan NetEvent
	exclude []string
	handle  win.Handle
	stop    chan struct{}
	once    sync.Once
}

var _ NetWatcher = (*NetWatch)(nil)

// WatchNetwork starts watching; exclude names this app's TUN and exit adapters.
func WatchNetwork(exclude ...string) (*NetWatch, error) {
	w := &NetWatch{ch: make(chan NetEvent, 4), exclude: exclude, stop: make(chan struct{})}
	if err := win.NotifyRouteChange2(win.AF_INET, routeCallback, nil, false, &w.handle); err != nil {
		return nil, err
	}
	go w.loop()
	return w, nil
}

func (w *NetWatch) loop() {
	last := defaultInterface(w.exclude)
	changed := false // the default route differed at some point during the burst
	settle := time.NewTimer(time.Hour)
	settle.Stop()
	for {
		select {
		case <-w.stop:
			close(w.ch)
			return
		case <-netKick:
			// An adapter restart removes and re-adds the route within the settle time (lab V12).
			if defaultInterface(w.exclude) != last {
				changed = true
			}
			settle.Reset(netSettle)
		case <-settle.C:
			if cur := defaultInterface(w.exclude); changed || cur != last {
				last, changed = cur, false
				w.send(NetEvent{Kind: NetworkChanged, Interface: cur})
			}
		case <-resumed:
			w.send(NetEvent{Kind: Resume})
		}
	}
}

func (w *NetWatch) send(e NetEvent) {
	select {
	case w.ch <- e:
	default: // the consumer is behind; one pending event is enough to reconnect
	}
}

// Events returns the event channel; it is closed by Close.
func (w *NetWatch) Events() <-chan NetEvent { return w.ch }

// Close stops watching.
func (w *NetWatch) Close() error {
	var err error
	w.once.Do(func() {
		err = win.CancelMibChangeNotify2(w.handle)
		close(w.stop)
	})
	return err
}

// signalResume is called by the service handler on wake.
func signalResume() {
	select {
	case resumed <- struct{}{}:
	default:
	}
}

type defaultRoute struct {
	iface  string
	metric uint32 // route metric plus interface metric, as Windows ranks routes
}

// defaultInterface returns the adapter Windows uses for the IPv4 default route, "" if none.
func defaultInterface(exclude []string) string {
	var t *win.MibIpForwardTable2
	if err := win.GetIpForwardTable2(win.AF_INET, &t); err != nil {
		return ""
	}
	defer win.FreeMibTable(unsafe.Pointer(t)) //nolint:gosec // table allocated by the call
	var rs []defaultRoute
	for _, r := range t.Rows() {
		if r.DestinationPrefix.PrefixLength != 0 {
			continue
		}
		i, err := net.InterfaceByIndex(int(r.InterfaceIndex))
		if err != nil || i.Flags&net.FlagUp == 0 {
			continue
		}
		row := win.MibIpInterfaceRow{Family: win.AF_INET, InterfaceLuid: r.InterfaceLuid}
		if err := win.GetIpInterfaceEntry(&row); err != nil {
			continue
		}
		rs = append(rs, defaultRoute{iface: i.Name, metric: r.Metric + row.Metric})
	}
	return bestDefault(rs, exclude)
}

// bestDefault picks the lowest-metric route not on an excluded adapter.
func bestDefault(rs []defaultRoute, exclude []string) string {
	best := ""
	var metric uint32
	for _, r := range rs {
		if slices.Contains(exclude, r.iface) {
			continue
		}
		if best == "" || r.metric < metric {
			best, metric = r.iface, r.metric
		}
	}
	return best
}

// HasDefaultRoute reports whether an adapter other than the excluded ones has an IPv4 default
// route, that is, whether the network is up.
func HasDefaultRoute(exclude ...string) bool { return defaultInterface(exclude) != "" }

// DefaultInterface returns the alias of the adapter with the best IPv4 default route other than
// the excluded ones (the physical network while a tunnel is up), "" if none.
func DefaultInterface(exclude ...string) string { return defaultInterface(exclude) }
