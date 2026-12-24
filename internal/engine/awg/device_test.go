//go:build windows

package awg

import "testing"

func TestParseStats(t *testing.T) {
	rx, tx, err := parseStats("private_key=00\npublic_key=11\nlast_handshake_time_sec=1700000000\nrx_bytes=1234\ntx_bytes=5678\nprotocol_version=1\nerrno=0\n")
	if err != nil || rx != 1234 || tx != 5678 {
		t.Fatalf("parseStats = %d, %d, %v", rx, tx, err)
	}
	if _, _, err := parseStats("rx_bytes=x\n"); err == nil {
		t.Fatal("bad counter accepted")
	}
}
