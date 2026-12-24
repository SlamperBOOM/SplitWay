package linux

import (
	"bufio"
	"strings"
	"testing"

	"splitway/internal/rules"
)

func TestStrictFrame(t *testing.T) {
	for _, input := range []string{
		`{"action":"ping","extra":0}`,
		`{"action":"ping"}{}`,
		`{"action":"connect","rules":[` + strings.Repeat("{},", rules.MaxListRules) + `{}]}`,
		`{"action":"connect","rules":[{"command":"unexpected"}]}`,
	} {
		if _, err := ReadRequest(bufio.NewReader(strings.NewReader(input + "\n"))); err == nil {
			t.Error("accepted malformed frame")
		}
	}
}
