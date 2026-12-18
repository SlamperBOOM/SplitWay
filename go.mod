module splitway

go 1.27.1

require (
	github.com/Microsoft/go-winio v0.6.4
	github.com/amnezia-vpn/amneziawg-go/v3 v3.1.20261116
	github.com/go-ole/go-ole v1.3.0
	github.com/piglig/go-qr v1.1.0
	github.com/tailscale/wf v0.0.0-20240214030419-6fbb0a674ee6
	github.com/tc-hib/winres v0.3.1
	github.com/wailsapp/wails/v3 v3.1.0
	go4.org/netipx v0.0.0-20220725152314-7e7bdc8411bf
	golang.org/x/crypto v0.60.0
	golang.org/x/net v0.64.0
	golang.org/x/sys v0.50.0
	golang.zx2c4.com/wireguard/windows v1.1.1
)

require (
	git.sr.ht/~jackmordaunt/go-toast/v2 v2.0.3 // indirect
	github.com/coder/websocket v1.8.14 // indirect
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/nfnt/resize v0.0.0-20180221191011-83c6a9932646 // indirect
	golang.org/x/image v0.45.0 // indirect
	golang.org/x/term v0.48.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.zx2c4.com/wintun v0.0.0-20230126152724-0fa3db229ce2 // indirect
)

// Patched copy: 8-byte aligned arena allocations (unaligned structs crashed the service under GC,
// 002 lab run 7). Checked 2026-12-07 (T074): upstream main unchanged since 2024-02-14, no fix.
// Drop when upstream aligns Alloc.
replace github.com/tailscale/wf => ./third_party/wf
