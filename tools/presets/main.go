// Command presets writes the rule presets in rules/presets (feature 003 US5): the curated lists
// in tools/presets/src get a version line, and ru-ip is built from the RIPE NCC delegated
// statistics (IPv4 ranges registered to Russia, joined into the fewest prefixes). Then it writes
// rules/presets/index.json with each file's id, version and SHA-256.
//
// A developer runs it from the repository root; the client never downloads anything for presets
// unless the user turns preset updates on. A file's version changes only when its rules change.
//
//	go run ./tools/presets             # downloads the RIPE file
//	go run ./tools/presets -ripe FILE  # uses a downloaded copy
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"go4.org/netipx"
)

const (
	ripeURL = "https://ftp.ripe.net/pub/stats/ripencc/delegated-ripencc-extended-latest"
	srcDir  = "tools/presets/src"
	outDir  = "rules/presets"
)

const ruIPHead = `# id: ru-ip
# name: Russian IP ranges directly
# name-ru: Российские IP-адреса напрямую
# description: IPv4 ranges registered to Russia go around the VPN, for services the domain list misses. Large; a range can also hold foreign services.
# description-ru: IPv4-диапазоны, зарегистрированные в России, идут мимо VPN: для сервисов, которых нет в списке доменов. Большой список; в диапазоне могут быть и зарубежные сервисы.
# mode: blacklist
# source: RIPE NCC delegated statistics (delegated-ripencc-extended-latest), country RU, allocated and assigned IPv4
`

func main() {
	ripe := flag.String("ripe", "", "use this copy of the RIPE delegated file instead of downloading it")
	flag.Parse()
	if err := run(*ripe); err != nil {
		log.Fatal(err)
	}
}

func run(ripePath string) error {
	today := time.Now().Format(time.DateOnly)
	files := map[string][]byte{}

	srcs, err := filepath.Glob(filepath.Join(srcDir, "*.txt"))
	if err != nil {
		return err
	}
	for _, s := range srcs {
		b, err := os.ReadFile(s) // #nosec G304 -- the repository's own sources
		if err != nil {
			return err
		}
		files[filepath.Base(s)] = []byte(strings.ReplaceAll(string(b), "\r\n", "\n"))
	}

	var r io.Reader
	if ripePath != "" {
		f, err := os.Open(ripePath) // #nosec G304 -- a path the developer passed
		if err != nil {
			return err
		}
		defer f.Close()
		r = f
	} else {
		resp, err := http.Get(ripeURL) // #nosec G107 -- a fixed public URL
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", ripeURL, resp.Status)
		}
		r = resp.Body
	}
	ps, err := countryPrefixes(r, "RU")
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString(ruIPHead)
	for _, p := range ps {
		b.WriteString(p.String())
		b.WriteByte('\n')
	}
	files["ru-ip.txt"] = []byte(b.String())

	for name, content := range files {
		version := today
		if old, err := os.ReadFile(filepath.Join(outDir, name)); err == nil && body(string(old)) == body(string(content)) { // #nosec G304
			version = headerValue(string(old), "version")
		}
		files[name] = []byte(stampVersion(string(content), version))
		if err := os.WriteFile(filepath.Join(outDir, name), files[name], 0o644); err != nil { // #nosec G306 -- repository file
			return err
		}
		log.Printf("%s: %d lines, version %s", name, strings.Count(string(files[name]), "\n"), version)
	}
	idx, err := index(files)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "index.json"), idx, 0o644) // #nosec G306 -- repository file
}

// countryPrefixes reads RIPE NCC delegated statistics and returns the IPv4 space allocated or
// assigned to country cc as the fewest prefixes, sorted.
func countryPrefixes(r io.Reader, cc string) ([]netip.Prefix, error) {
	var set netipx.IPSetBuilder
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		f := strings.Split(sc.Text(), "|")
		if len(f) < 7 || f[1] != cc || f[2] != "ipv4" || (f[6] != "allocated" && f[6] != "assigned") {
			continue
		}
		start, err := netip.ParseAddr(f[3])
		count, err2 := strconv.ParseUint(f[4], 10, 32)
		if err != nil || err2 != nil || !start.Is4() || count == 0 {
			return nil, fmt.Errorf("line %d: bad range %q %q", n, f[3], f[4])
		}
		s4 := start.As4()
		end := netip.AddrFrom4([4]byte(binary.BigEndian.AppendUint32(nil, binary.BigEndian.Uint32(s4[:])+uint32(count)-1)))
		set.AddRange(netipx.IPRangeFrom(start, end))
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	s, err := set.IPSet()
	if err != nil {
		return nil, err
	}
	return s.Prefixes(), nil
}

// stampVersion sets the "# version:" header line, adding it after the id line if missing.
func stampVersion(content, version string) string {
	line := "# version: " + version
	lines := strings.Split(content, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "# version:") {
			lines[i] = line
			return strings.Join(lines, "\n")
		}
	}
	for i, l := range lines {
		if strings.HasPrefix(l, "# id:") {
			return strings.Join(slices.Insert(lines, i+1, line), "\n")
		}
	}
	return line + "\n" + content
}

// body is the content without its version line, to tell whether a list changed.
func body(content string) string { return stampVersion(content, "") }

func headerValue(content, key string) string {
	for _, l := range strings.Split(content, "\n") {
		if v, ok := strings.CutPrefix(l, "# "+key+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type indexEntry struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// index lists every preset file for the optional update check (T055), sorted by id.
func index(files map[string][]byte) ([]byte, error) {
	var out []indexEntry
	for _, b := range files {
		sum := sha256.Sum256(b)
		out = append(out, indexEntry{ID: headerValue(string(b), "id"), Version: headerValue(string(b), "version"), SHA256: hex.EncodeToString(sum[:])})
	}
	slices.SortFunc(out, func(a, b indexEntry) int { return strings.Compare(a.ID, b.ID) })
	b, err := json.MarshalIndent(out, "", "  ")
	return append(b, '\n'), err
}
