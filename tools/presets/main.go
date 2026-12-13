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
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"splitway/internal/rules"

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
	check := flag.Bool("check", false, "validate preset publication versions and index without downloading")
	base := flag.String("base", "HEAD", "Git revision with the last published catalog")
	flag.Parse()
	baseCommit, err := publicationBase(*base)
	if err != nil {
		log.Fatal(err)
	}
	if *check {
		if err := checkPublications(baseCommit); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(*ripe, baseCommit); err != nil {
		log.Fatal(err)
	}
}

func run(ripePath, base string) error {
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
		previous, restored, err := previousPublication(".", name, base)
		if err != nil {
			return err
		}
		version, err := publicationVersion(previous, string(content), restored)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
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
	out := make([]indexEntry, 0, len(files))
	for _, b := range files {
		sum := sha256.Sum256(b)
		out = append(out, indexEntry{ID: headerValue(string(b), "id"), Version: headerValue(string(b), "version"), SHA256: hex.EncodeToString(sum[:])})
	}
	slices.SortFunc(out, func(a, b indexEntry) int { return strings.Compare(a.ID, b.ID) })
	b, err := json.MarshalIndent(out, "", "  ")
	return append(b, '\n'), err
}

// previousPublication finds the last committed version even if HEAD removed the file.
func previousPublication(dir, name, base string) (content string, restored bool, err error) {
	path := outDir + "/" + name
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...) // #nosec G204 -- arguments are repository paths and Git object IDs
		cmd.Dir = dir
		b, err := cmd.Output()
		return string(b), err
	}
	head, err := git("ls-tree", "--name-only", base, "--", path)
	if err != nil {
		return "", false, err
	}
	restored = strings.TrimSpace(head) == ""
	last, err := git("log", "-1", "--format=%H", "--diff-filter=AM", base, "--", path)
	if err != nil {
		return "", false, fmt.Errorf("read publication history for %s: %w", path, err)
	}
	if strings.TrimSpace(last) == "" {
		return "", false, nil
	}
	content, err = git("show", strings.TrimSpace(last)+":"+path)
	return strings.ReplaceAll(content, "\r\n", "\n"), restored, err
}

func publicationVersion(previous, content string, restored bool) (string, error) {
	last := headerValue(previous, "version")
	n, numeric := rules.PresetVersionNumber(last)
	if !numeric {
		return "1", nil
	}
	if !restored && body(previous) == body(content) {
		return last, nil
	}
	if n == math.MaxUint64 {
		return "", fmt.Errorf("publication version exhausted")
	}
	return strconv.FormatUint(n+1, 10), nil
}

func publicationBase(base string) (string, error) {
	// Resolve the ref first so it cannot be interpreted as a Git option.
	rev, err := exec.Command("git", "rev-parse", "--verify", "--end-of-options", base+"^{commit}").Output() // #nosec G204 -- a Git revision
	if err != nil {
		return "", fmt.Errorf("resolve publication base %q: %w", base, err)
	}
	return strings.TrimSpace(string(rev)), nil
}

func checkPublications(base string) error {
	paths, err := filepath.Glob(filepath.Join(outDir, "*.txt"))
	if err != nil {
		return err
	}
	files := make(map[string][]byte, len(paths))
	for _, path := range paths {
		b, err := os.ReadFile(path) // #nosec G304 -- an output preset path
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		preset, err := rules.ParsePreset(string(b))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if preset.ID+".txt" != name {
			return fmt.Errorf("%s: preset id does not match the filename", path)
		}
		previous, restored, err := previousPublication(".", name, base)
		if err != nil {
			return err
		}
		want, err := publicationVersion(previous, string(b), restored)
		if err != nil {
			return err
		}
		if preset.Version != want {
			return fmt.Errorf("%s: version %s, expected %s against %s", path, preset.Version, want, base)
		}
		files[name] = b
	}
	want, err := index(files)
	if err != nil {
		return err
	}
	got, err := os.ReadFile(filepath.Join(outDir, "index.json"))
	if err != nil {
		return err
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
		return fmt.Errorf("preset index does not match the published files")
	}
	return nil
}
