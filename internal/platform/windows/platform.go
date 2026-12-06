package windows

import "net/netip"

// Action is a filter verdict.
type Action int

// Filter actions.
const (
	Permit Action = iota + 1
	Block
)

// Filter is one engine-neutral WFP filter, produced by the pure planner and installed by a
// FilterManager at both ALE auth layers (connect and receive/accept) of its family.
// Zero-valued conditions mean "any".
type Filter struct {
	Name                  string
	Action                Action
	IPv6                  bool         // layer family: false = IPv4, true = IPv6
	AppPath               string       // match traffic of this executable (application ID)
	Interface             string       // match traffic on this local interface (adapter alias)
	Remote                netip.Prefix // match remote address range
	Loopback              bool         // match loopback traffic
	Protocol              uint8        // IP protocol number (17 = UDP)
	LocalPort, RemotePort uint16
	ICMPType              uint8 // ICMP type (with Protocol 1 or 58); 0 = any. Echo request types are 8 and 128
	Weight                uint8 // higher wins inside this app's sublayer
}

// FilterManager installs this app's WFP filters under its own provider and sublayer, so
// cleanup never touches other software's filters.
type FilterManager interface {
	// Apply atomically replaces this app's filters with fs.
	Apply(fs []Filter) error
	// RemoveAll removes every filter of this app's provider (disconnect and recovery).
	RemoveAll() error
	// Installed reports whether any filter of this app's provider exists.
	Installed() (bool, error)
}

// RouteManager adds the high-metric default route an Interface exit needs: Windows refuses
// sockets bound to an adapter without a route (spikes S-1, S-3). Normal traffic keeps using
// the physical adapter's lower-metric route.
type RouteManager interface {
	AddExitRoute(alias string, ipv6 bool) error
	RemoveExitRoute(alias string) error
}

// AdapterManager finds and removes virtual adapters this app's engines created.
type AdapterManager interface {
	// RemoveStale deletes leftover TUN and OpenVPN adapters created by this app.
	RemoveStale() (removed []string, err error)
}

// InterfaceDNS is the DNS configuration of one interface.
type InterfaceDNS struct {
	Name     string       `json:"name"`
	Servers  []netip.Addr `json:"servers,omitempty"`
	FromDHCP bool         `json:"fromDhcp"`
}

// DNSSnapshot is the pre-connect DNS state, persisted so it can be restored after a crash.
type DNSSnapshot struct {
	Interfaces []InterfaceDNS `json:"interfaces"`
}

// DNSManager reads and restores interface DNS configuration.
type DNSManager interface {
	Snapshot() (DNSSnapshot, error)
	Restore(DNSSnapshot) error
}

// NetEventKind classifies a NetWatcher event.
type NetEventKind int

// Network and power events.
const (
	NetworkChanged NetEventKind = iota + 1 // default route interface changed
	Suspend
	Resume
)

// NetEvent is a network change or power event.
type NetEvent struct {
	Kind      NetEventKind
	Interface string
}

// NetWatcher reports network changes and sleep/wake (FR-023).
type NetWatcher interface {
	Events() <-chan NetEvent
	Close() error
}
