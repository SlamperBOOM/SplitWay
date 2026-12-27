package session

import "testing"

func TestTransitions(t *testing.T) {
	legal := []struct {
		from State
		ev   Trigger
		to   State
	}{
		{Disconnected, Connect, Connecting},
		{Connecting, Ready, Connected},
		{Connecting, Fail, Failed},
		{Connecting, Drop, Reconnecting},
		{Connecting, Disconnect, Disconnected}, // FR-022: a new connect first disconnects
		{Failed, ErrorPublished, Disconnected},
		{Connected, Drop, Reconnecting},
		{Connected, Disconnect, Disconnected},
		{Reconnecting, Ready, Connected},
		{Reconnecting, AuthRejected, Failed},
		{Reconnecting, Cancel, Disconnected},
		{Reconnecting, Disconnect, Disconnected},
	}
	isLegal := map[[2]string]bool{}
	for _, tc := range legal {
		got, err := Next(tc.from, tc.ev)
		if err != nil || got != tc.to {
			t.Errorf("%s --%s--> got %s, %v; want %s", tc.from, tc.ev, got, err, tc.to)
		}
		isLegal[[2]string{string(tc.from), string(tc.ev)}] = true
	}

	states := []State{Disconnected, Connecting, Connected, Reconnecting, Failed}
	triggers := []Trigger{Connect, Ready, Fail, ErrorPublished, Drop, AuthRejected, Cancel, Disconnect}
	for _, s := range states {
		for _, tr := range triggers {
			if isLegal[[2]string{string(s), string(tr)}] {
				continue
			}
			if got, err := Next(s, tr); err == nil {
				t.Errorf("illegal %s --%s--> accepted (%s)", s, tr, got)
			} else if got != s {
				t.Errorf("illegal %s --%s--> changed state to %s", s, tr, got)
			}
		}
	}
}

func TestConnectedOnlyFromReady(t *testing.T) {
	// FR-017: nothing but Ready (policy applied + probe ok) may lead to Connected.
	for _, s := range []State{Disconnected, Connecting, Connected, Reconnecting, Failed} {
		for _, tr := range []Trigger{Connect, Fail, ErrorPublished, Drop, AuthRejected, Cancel, Disconnect} {
			if got, err := Next(s, tr); err == nil && got == Connected {
				t.Errorf("%s --%s--> Connected", s, tr)
			}
		}
	}
}
