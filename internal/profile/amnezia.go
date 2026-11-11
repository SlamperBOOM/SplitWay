package profile

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"strings"
)

// amneziaAWGContainers are the Amnezia container types that carry an AmneziaWG client config.
var amneziaAWGContainers = map[string]bool{"amnezia-awg": true, "amnezia-awg2": true}

type amneziaExport struct {
	Containers       []map[string]json.RawMessage `json:"containers"`
	DefaultContainer string                       `json:"defaultContainer"`
	Description      string                       `json:"description"`
	DNS1             string                       `json:"dns1"`
	DNS2             string                       `json:"dns2"`
}

// parseAmnezia imports an Amnezia app "vpn://" export: base64url of Qt qCompress (4-byte
// big-endian length + zlib) over JSON. Only the embedded native AmneziaWG config text is used;
// its $PRIMARY_DNS/$SECONDARY_DNS placeholders are filled from dns1/dns2.
func parseAmnezia(link string) (AWGSettings, map[string]string, string, error) {
	enc := strings.TrimRight(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(link), "vpn://")), "=")
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		if raw, err = base64.RawStdEncoding.DecodeString(enc); err != nil {
			return AWGSettings{}, nil, "", invalid("amnezia: invalid vpn:// export (not base64)")
		}
	}
	if len(raw) < 5 {
		return AWGSettings{}, nil, "", invalid("amnezia: invalid vpn:// export (too short)")
	}
	if n := binary.BigEndian.Uint32(raw[:4]); n > MaxImportSize {
		return AWGSettings{}, nil, "", invalid("amnezia: invalid vpn:// export (declared size %d exceeds 1 MiB)", n)
	}
	zr, err := zlib.NewReader(bytes.NewReader(raw[4:]))
	if err != nil {
		return AWGSettings{}, nil, "", invalid("amnezia: invalid vpn:// export (not compressed data)")
	}
	data, err := io.ReadAll(io.LimitReader(zr, MaxImportSize+1))
	if err != nil || len(data) > MaxImportSize {
		return AWGSettings{}, nil, "", invalid("amnezia: invalid vpn:// export (bad or oversized data)")
	}
	var exp amneziaExport
	if err := json.Unmarshal(data, &exp); err != nil {
		return AWGSettings{}, nil, "", invalid("amnezia: invalid vpn:// export (bad JSON)")
	}

	c := pickContainer(exp)
	if c == nil {
		return AWGSettings{}, nil, "", invalid("amnezia: export contains no containers")
	}
	var kind string
	_ = json.Unmarshal(c["container"], &kind)
	if !amneziaAWGContainers[kind] {
		return AWGSettings{}, nil, "", invalid("amnezia: container %q is not supported in this version", kind)
	}
	var awg struct {
		LastConfig string `json:"last_config"`
	}
	var last struct {
		Config string `json:"config"`
	}
	_ = json.Unmarshal(c["awg"], &awg)
	if json.Unmarshal([]byte(awg.LastConfig), &last) != nil || strings.TrimSpace(last.Config) == "" {
		return AWGSettings{}, nil, "", invalid("amnezia: export has no AmneziaWG client config")
	}
	conf := last.Config
	if exp.DNS2 == "" {
		conf = strings.ReplaceAll(conf, ", $SECONDARY_DNS", "")
	}
	conf = strings.NewReplacer("$PRIMARY_DNS", exp.DNS1, "$SECONDARY_DNS", exp.DNS2).Replace(conf)
	s, secrets, err := parseAWG(strings.ReplaceAll(conf, "\r\n", "\n"))
	if err != nil {
		return AWGSettings{}, nil, "", invalid("amnezia: embedded config: %v", err)
	}
	return s, secrets, strings.TrimSpace(exp.Description), nil
}

func pickContainer(exp amneziaExport) map[string]json.RawMessage {
	for _, c := range exp.Containers {
		var kind string
		if json.Unmarshal(c["container"], &kind) == nil && kind == exp.DefaultContainer {
			return c
		}
	}
	if len(exp.Containers) > 0 {
		return exp.Containers[0]
	}
	return nil
}
