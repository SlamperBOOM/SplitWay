// Command labcheck parses lab client configs with the real importer and prints a summary
// without secret values. Usage: go run ./tools/labcheck <file>...
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"customvpnclient/internal/profile"
)

func main() {
	for _, f := range os.Args[1:] {
		b, err := os.ReadFile(f) //nolint:gosec // developer tool; path comes from the command line
		if err != nil {
			fmt.Println(f, "ERR", err)
			continue
		}
		s := strings.TrimSpace(string(b))
		fmt.Printf("== %s (%d bytes)\n", filepath.Base(f), len(b))
		summarize(s, filepath.Base(f))
	}
}

// names prints directive/key names (never values) and inline block names.
func names(content string) {
	seen := map[string]bool{}
	var out []string
	for _, l := range strings.Split(content, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		var n string
		switch {
		case strings.HasPrefix(l, "[") || strings.HasPrefix(l, "<"):
			n = l
		case strings.Contains(l, "="):
			n = strings.TrimSpace(strings.SplitN(l, "=", 2)[0])
		default:
			n = strings.Fields(l)[0]
		}
		if !seen[n] && !strings.HasPrefix(n, "-----") && len(n) < 40 && !strings.ContainsAny(n, "+/") {
			seen[n] = true
			out = append(out, n)
		}
	}
	fmt.Println("  names:", out)
}

func summarize(content, name string) {
	if !strings.HasPrefix(content, "vpn://") {
		names(content)
	}
	p, err := profile.Parse(content, name)
	if err != nil {
		fmt.Println("  import error:", err)
		return
	}
	keys := make([]string, 0, len(p.Secrets))
	for k := range p.Secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Println("  protocol:", p.Protocol, "secrets:", keys)
	switch st := p.Settings.(type) {
	case profile.AWGSettings:
		obf := make([]string, 0, len(st.Obfuscation))
		for k := range st.Obfuscation {
			obf = append(obf, k)
		}
		sort.Strings(obf)
		fmt.Println("  obfuscated:", st.Obfuscated, "keys:", obf, "dns:", len(st.DNS), "addresses:", len(st.Address))
	case profile.OpenVPNSettings:
		fmt.Println("  remotes:", len(st.Remotes), "cert:", st.Cert, "userPass:", st.UserPass)
	}
}
