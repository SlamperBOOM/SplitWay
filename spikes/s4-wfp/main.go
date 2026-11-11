// Command s4 is the harness for spike S-4 (T011): it installs the kill-switch filters from the
// real planner (wfp.Plan) through the real apply code in a DYNAMIC WFP session, holds them, and
// exits. Windows removes dynamic filters when this process ends for any reason, including a
// crash or Stop-Process, and the -hold timer is a second safety net.
//
//	s4 -apps "C:\a\sing-box.exe;C:\Program Files\AmneziaWG\amneziawg.exe" -tun cvpn-tun \
//	   [-local] [-ipv6] [-hold 90s]
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"customvpnclient/internal/platform/windows/wfp"
)

func main() {
	apps := flag.String("apps", "", "sidecar executables, separated by ;")
	tun := flag.String("tun", "cvpn-tun", "TUN interface alias")
	local := flag.Bool("local", false, "allow the local network")
	ipv6 := flag.Bool("ipv6", false, "exit has IPv6")
	hold := flag.Duration("hold", 90*time.Second, "remove filters after this time")
	flag.Parse()

	in := wfp.Input{TunInterface: *tun, AllowLocalNetwork: *local, ExitHasIPv6: *ipv6}
	for _, a := range strings.Split(*apps, ";") {
		if a = strings.TrimSpace(a); a != "" {
			in.SidecarApps = append(in.SidecarApps, a)
		}
	}
	fs, err := wfp.Plan(in)
	if err != nil {
		fail(err)
	}
	m, err := wfp.Open(true)
	if err != nil {
		fail(err)
	}
	defer m.Close() //nolint:errcheck
	if err := m.Apply(fs); err != nil {
		fail(err)
	}
	fmt.Printf("applied %d filters (dynamic session), holding %v\n", len(fs), *hold)
	time.Sleep(*hold)
	fmt.Println("hold expired, removing filters")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "s4:", err)
	os.Exit(1)
}
