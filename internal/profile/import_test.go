package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"splitway/internal/store"
)

var update = flag.Bool("update", false, "rewrite golden files")

const testdata = "../../tests/testdata"

// readSample returns the sample content without its leading "# expect: ..." line.
func readSample(t *testing.T, path string) (content, expect string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if rest, ok := strings.CutPrefix(s, "# expect: "); ok {
		line, body, _ := strings.Cut(rest, "\n")
		return body, strings.TrimSpace(line)
	}
	return s, ""
}

type golden struct {
	Protocol   Protocol        `json:"protocol"`
	Name       string          `json:"name"`
	Settings   json.RawMessage `json:"settings"`
	SecretKeys []string        `json:"secretKeys"`
}

func TestParseValidGolden(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(testdata, "profiles/valid/*"))
	if len(files) < 5 {
		t.Fatalf("expected valid samples, found %d", len(files))
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			content, _ := readSample(t, f)
			p, err := Parse(content, filepath.Base(f))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			settings, err := json.MarshalIndent(p.Settings, "  ", "  ")
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range p.Secrets {
				if v == "" {
					t.Errorf("secret %s is empty", k)
				}
				if bytes.Contains(settings, []byte(v)) || bytes.Contains(settings, []byte(firstLine(v))) {
					t.Errorf("secret %s leaked into settings", k)
				}
			}
			keys := make([]string, 0, len(p.Secrets))
			for k := range p.Secrets {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			got, _ := json.MarshalIndent(golden{p.Protocol, p.Name, settings, keys}, "", "  ")
			gpath := filepath.Join(testdata, "golden/profiles", filepath.Base(f)+".json")
			if *update {
				_ = os.MkdirAll(filepath.Dir(gpath), 0o750)
				if err := os.WriteFile(gpath, append(got, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(gpath)
			if err != nil {
				t.Fatalf("golden missing (run go test -update): %v", err)
			}
			if string(bytes.TrimSpace(want)) != string(got) {
				t.Errorf("golden mismatch\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "-----") {
			return l
		}
	}
	return s
}

func TestParseInvalid(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(testdata, "profiles/invalid/*"))
	perProto := map[string]int{}
	for _, f := range files {
		perProto[strings.SplitN(filepath.Base(f), "-", 2)[0]]++
		t.Run(filepath.Base(f), func(t *testing.T) {
			content, expect := readSample(t, f)
			if expect == "" {
				t.Fatal("sample has no '# expect:' line")
			}
			_, err := Parse(content, filepath.Base(f))
			var inv *InvalidError
			if !errors.As(err, &inv) {
				t.Fatalf("err = %v, want *InvalidError", err)
			}
			if !strings.Contains(err.Error(), expect) {
				t.Fatalf("err = %q, want it to contain %q", err, expect)
			}
		})
	}
	for _, proto := range []string{"awg", "ovpn"} {
		if perProto[proto] < 5 {
			t.Errorf("%s: %d invalid samples, need at least 5", proto, perProto[proto])
		}
	}
}

func TestParseLineNumbers(t *testing.T) {
	_, err := Parse("client\ndev tun\nremote a.example 1194\nup evil.bat\n", "x.ovpn")
	if err == nil || !strings.HasPrefix(err.Error(), "line 4: ") {
		t.Fatalf("err = %v, want line 4 prefix", err)
	}
}

func TestOpenVPNIgnoredDirectivesDropped(t *testing.T) {
	content, _ := readSample(t, filepath.Join(testdata, "profiles/valid/ovpn-userpass.ovpn"))
	p, err := Parse(content, "x.ovpn")
	if err != nil {
		t.Fatal(err)
	}
	cfg := p.Settings.(OpenVPNSettings).Config
	for _, d := range []string{"redirect-gateway", "route ", "dhcp-option", "block-outside-dns", "<tls-auth>", "<auth-user-pass>", "s3cr3t"} {
		if strings.Contains(cfg, d) {
			t.Errorf("output config contains %q:\n%s", d, cfg)
		}
	}
	if !strings.Contains(cfg, "auth-user-pass") || !strings.Contains(cfg, "<ca>") {
		t.Errorf("allowed content missing:\n%s", cfg)
	}
}

func TestParseSizeLimit(t *testing.T) {
	big := "client\n" + strings.Repeat("# pad\n", MaxImportSize/6+1)
	if _, err := Parse(big, "x.ovpn"); err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("err = %v", err)
	}
}

// --- persistence (T039)

type xorP struct{}

func (xorP) Protect(b []byte) ([]byte, error)   { return xorB(b), nil }
func (xorP) Unprotect(b []byte) ([]byte, error) { return xorB(b), nil }
func xorB(b []byte) []byte {
	o := make([]byte, len(b))
	for i := range b {
		o[i] = b[i] ^ 0x33
	}
	return o
}

func newRepo(t *testing.T) (*Repo, string) {
	dir := t.TempDir()
	return &Repo{
		Store:        store.New(dir),
		Secrets:      &store.Secrets{Dir: filepath.Join(dir, "secrets"), P: xorP{}},
		PolicyExists: func(id string) bool { return id == "pol-1" },
	}, dir
}

func TestRepoImport(t *testing.T) {
	r, dir := newRepo(t)
	content, _ := readSample(t, filepath.Join(testdata, "profiles/valid/awg-basic.conf"))
	p1, err := r.Import(content, "Home.conf")
	if err != nil {
		t.Fatal(err)
	}
	if p1.Name != "Home" || p1.SecretRef == "" || !p1.KillSwitch || p1.PolicyID != "" || p1.ID == "" {
		t.Fatalf("profile %+v", p1)
	}
	p2, err := r.Import(content, "home.conf")
	if err != nil {
		t.Fatal(err)
	}
	if p2.Name != "home (2)" {
		t.Fatalf("duplicate name not suffixed: %q", p2.Name)
	}
	list, _ := r.List()
	if len(list) != 2 {
		t.Fatalf("list %d", len(list))
	}
	sec, err := r.Secrets.Get(p1.SecretRef)
	if err != nil || sec["privateKey"] == "" {
		t.Fatalf("secret not stored: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "profiles.json"))
	if bytes.Contains(raw, []byte(sec["privateKey"])) {
		t.Fatal("private key in profile store")
	}
}

func TestRepoImportErrorStoresNothing(t *testing.T) {
	r, dir := newRepo(t)
	content, _ := readSample(t, filepath.Join(testdata, "profiles/invalid/ovpn-script-up.ovpn"))
	if _, err := r.Import(content, "bad.ovpn"); err == nil {
		t.Fatal("invalid profile imported")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("files written on error: %v", entries)
	}
}

func TestRepoUpdateDelete(t *testing.T) {
	r, _ := newRepo(t)
	content, _ := readSample(t, filepath.Join(testdata, "profiles/valid/ovpn-cert.ovpn"))
	a, _ := r.Import(content, "A.ovpn")
	b, _ := r.Import(content, "B.ovpn")

	name := "a"
	if _, err := r.Update(b.ID, Update{Name: &name}); !errors.Is(err, ErrDuplicateName) {
		t.Fatalf("rename to taken name: %v", err)
	}
	name, off := "Work", false
	got, err := r.Update(a.ID, Update{Name: &name, KillSwitch: &off})
	if err != nil || got.Name != "Work" || got.KillSwitch {
		t.Fatalf("update = %+v, %v", got, err)
	}
	empty := ""
	if _, err := r.Update(a.ID, Update{Name: &empty}); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := r.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Secrets.Get(a.SecretRef); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("secret blob kept after delete: %v", err)
	}
	if _, err := r.Get(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
	if err := r.Delete(a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

// 004 FR-003: a profile's policy can be set and cleared; an unknown policy is refused.
func TestUpdatePolicy(t *testing.T) {
	r, _ := newRepo(t)
	content, _ := readSample(t, filepath.Join(testdata, "profiles/valid/awg-basic.conf"))
	p, err := r.Import(content, "Home.conf")
	if err != nil {
		t.Fatal(err)
	}
	set, empty, unknown := "pol-1", "", "pol-2"
	if p, err = r.Update(p.ID, Update{PolicyID: &set}); err != nil || p.PolicyID != "pol-1" {
		t.Fatalf("set: %+v, %v", p, err)
	}
	if p, err = r.Update(p.ID, Update{PolicyID: &empty}); err != nil || p.PolicyID != "" {
		t.Fatalf("clear: %+v, %v", p, err)
	}
	if _, err = r.Update(p.ID, Update{PolicyID: &unknown}); err == nil || err.Error() != "policy pol-2 does not exist" {
		t.Fatalf("unknown: %v", err)
	}
}

func TestValidateStoredOpenVPN(t *testing.T) {
	content, _ := readSample(t, filepath.Join(testdata, "profiles/valid/ovpn-userpass.ovpn"))
	p, err := Parse(content, "test.ovpn")
	if err != nil {
		t.Fatal(err)
	}
	s := p.Settings.(OpenVPNSettings)
	stored := Profile{Protocol: OpenVPN, Name: "Test"}
	stored.Settings, _ = json.Marshal(s)
	if err := Validate(stored, p.Secrets); err != nil {
		t.Fatal(err)
	}
	if err := Validate(stored, nil); err == nil {
		t.Error("accepted a missing password")
	}
	s.Config += "script-security 2\n"
	stored.Settings, _ = json.Marshal(s)
	if err := Validate(stored, p.Secrets); err == nil {
		t.Error("accepted a forbidden directive")
	}
}
