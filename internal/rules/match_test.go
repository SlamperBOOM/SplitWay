package rules

import (
	"encoding/json"
	"net/netip"
	"os"
	"testing"
)

type corpusCase struct {
	Name   string `json:"name"`
	Mode   Mode   `json:"mode"`
	Target struct {
		App    string `json:"app"`
		IP     string `json:"ip"`
		Domain string `json:"domain"`
	} `json:"target"`
	Action Action `json:"action"`
	Rule   *Rule  `json:"rule"`
}

type corpus struct {
	Rules       []Rule              `json:"rules"`
	Resolutions map[string][]string `json:"resolutions"`
	Cases       []corpusCase        `json:"cases"`
}

func loadCorpus(t *testing.T) (corpus, Resolutions) {
	t.Helper()
	b, err := os.ReadFile("../../tests/testdata/rules/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var c corpus
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	res := Resolutions{}
	for k, ips := range c.Resolutions {
		for _, s := range ips {
			res[k] = append(res[k], netip.MustParseAddr(s))
		}
	}
	return c, res
}

func TestCorpus(t *testing.T) {
	c, res := loadCorpus(t)
	for i := range c.Rules {
		n, err := Normalize(c.Rules[i])
		if err != nil {
			t.Fatalf("corpus rule %v: %v", c.Rules[i], err)
		}
		c.Rules[i] = n
	}
	for _, tc := range c.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			tg := Target{App: tc.Target.App, Domain: tc.Target.Domain}
			if tc.Target.IP != "" {
				tg.IP = netip.MustParseAddr(tc.Target.IP)
			}
			got := Match(c.Rules, tc.Mode, tg, res)
			if got.Action != tc.Action {
				t.Errorf("action = %s, want %s", got.Action, tc.Action)
			}
			switch {
			case tc.Rule == nil && got.Rule != nil:
				t.Errorf("rule = %+v, want none", *got.Rule)
			case tc.Rule != nil && got.Rule == nil:
				t.Errorf("no rule reported, want %+v", *tc.Rule)
			case tc.Rule != nil && (got.Rule.Kind != tc.Rule.Kind || got.Rule.Value != tc.Rule.Value):
				t.Errorf("rule = %s %s, want %s %s", got.Rule.Kind, got.Rule.Value, tc.Rule.Kind, tc.Rule.Value)
			}
		})
	}
}

func TestAppScope(t *testing.T) {
	cases := []struct {
		rule, folder string
		whole        bool
	}{
		{`C:\Games\Game\game.exe`, `C:\Games\Game`, true},
		{`D:\Apps\Foo\bin\foo.exe`, `D:\Apps\Foo\bin`, true},
		{`C:\Users\me\AppData\Local\Programs\X\x.exe`, `C:\Users\me\AppData\Local\Programs\X`, true},
		{`C:\Games\game.exe`, `C:\Games`, false},                // top-level folder
		{`C:\Program Files\app.exe`, `C:\Program Files`, false}, // top-level folder
		{`C:\game.exe`, `C:\`, false},                           // drive root
		{`C:\Windows\System32\curl.exe`, `C:\Windows\System32`, false},
		{`c:\WINDOWS\SysWOW64\x\y.exe`, `c:\WINDOWS\SysWOW64\x`, false},
		{`\\server\share\tools\app\a.exe`, `\\server\share\tools\app`, true},
		{`\\server\share\a.exe`, `\\server\share`, false},
	}
	for _, tc := range cases {
		folder, whole := AppScope(tc.rule)
		if folder != tc.folder || whole != tc.whole {
			t.Errorf("AppScope(%q) = %q, %v; want %q, %v", tc.rule, folder, whole, tc.folder, tc.whole)
		}
	}
}

func TestMatchModes(t *testing.T) {
	list := []Rule{{Kind: IP, Value: "192.0.2.1"}}
	listed := Target{IP: netip.MustParseAddr("192.0.2.1")}
	other := Target{IP: netip.MustParseAddr("192.0.2.2")}
	for _, tc := range []struct {
		mode          Mode
		listed, other Action
	}{
		{Blacklist, Bypass, Tunnel},
		{Whitelist, Tunnel, Bypass},
		{Off, Tunnel, Tunnel},
	} {
		if got := Match(list, tc.mode, listed, nil).Action; got != tc.listed {
			t.Errorf("%s listed = %s, want %s", tc.mode, got, tc.listed)
		}
		if got := Match(list, tc.mode, other, nil).Action; got != tc.other {
			t.Errorf("%s other = %s, want %s", tc.mode, got, tc.other)
		}
	}
}

func TestMatchDeterministicOrderIndependent(t *testing.T) {
	c, res := loadCorpus(t)
	rev := make([]Rule, len(c.Rules))
	for i, r := range c.Rules {
		rev[len(c.Rules)-1-i], _ = Normalize(r)
	}
	tg := Target{Domain: "v1.api.mybank.example"}
	a := Match(rev, Blacklist, tg, res)
	if a.Rule == nil || a.Rule.Value != "*.api.mybank.example" {
		t.Fatalf("reversed list picked %+v", a.Rule)
	}
}
