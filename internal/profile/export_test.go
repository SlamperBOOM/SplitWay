package profile

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

func TestPortableRoundTrip(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(testdata, "profiles/valid/*"))
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			content, _ := readSample(t, f)
			got, err := Parse(content, filepath.Base(f))
			if err != nil {
				t.Fatal(err)
			}
			if got.Protocol != OpenVPN && got.Protocol != AmneziaWG {
				return
			}
			settings, _ := json.Marshal(got.Settings)
			p := Profile{Name: "Test", Protocol: got.Protocol, Settings: settings}
			out, err := Portable(p, got.Secrets)
			if err != nil {
				t.Fatal(err)
			}
			again, err := Parse(out, "profile"+Extension(p.Protocol))
			if err != nil || !reflect.DeepEqual(got.Settings, again.Settings) || !reflect.DeepEqual(got.Secrets, again.Secrets) {
				t.Fatalf("round trip: %v", err)
			}
			if _, err := Portable(p, nil); err == nil {
				t.Error("accepted missing keys")
			}
		})
	}
}
