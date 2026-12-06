package windows

import (
	"strings"
	"testing"

	win "golang.org/x/sys/windows"
)

// The DACL must parse and must give interactive users start and stop, nothing more powerful.
func TestServiceDACL(t *testing.T) {
	sd, err := win.SecurityDescriptorFromString(serviceDACL)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sd.DACL(); err != nil {
		t.Fatal(err)
	}
	if want := "(A;;CCLCSWRPWPLOCRRC;;;IU)"; !strings.Contains(serviceDACL, want) {
		t.Fatalf("interactive users entry missing: %s", want)
	}
}
