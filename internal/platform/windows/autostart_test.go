package windows

import (
	"fmt"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestAutostartSetAndRemove(t *testing.T) {
	path := fmt.Sprintf(`Software\SplitwayTest\%d`, time.Now().UnixNano())
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, path)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\SplitwayTest`)
	})
	a := Autostart{Root: registry.CURRENT_USER, Path: path, Name: "Splitway", Command: `"C:\Program Files\Splitway\splitway-ui.exe"`}
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	k, _ := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	v, _, err := k.GetStringValue("Splitway")
	_ = k.Close()
	if err != nil || v != a.Command {
		t.Fatalf("value = %q, %v", v, err)
	}
	for range 2 { // removing twice is fine
		if err := a.Set(false); err != nil {
			t.Fatal(err)
		}
	}
	k, _ = registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	_, _, err = k.GetStringValue("Splitway")
	_ = k.Close()
	if err != registry.ErrNotExist {
		t.Fatalf("after Set(false): %v, want ErrNotExist", err)
	}
}
