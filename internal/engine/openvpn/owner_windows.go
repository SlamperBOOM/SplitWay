package openvpn

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// managementOwnerPID matches the server side of this established IPv4
// loopback connection by all four address and port fields. A listening
// socket alone does not prove which process accepted the connection.
func managementOwnerPID(c net.Conn) (int, error) {
	const (
		tcpTableOwnerPIDConnections = 4  // TCP_TABLE_OWNER_PID_CONNECTIONS
		established                 = 5  // MIB_TCP_STATE_ESTAB
		rowSize                     = 24 // MIB_TCPROW_OWNER_PID on Windows
	)
	client, ok1 := c.LocalAddr().(*net.TCPAddr)
	server, ok2 := c.RemoteAddr().(*net.TCPAddr)
	if !ok1 || !ok2 || !server.IP.IsLoopback() || !client.IP.IsLoopback() {
		return 0, errors.New("expected management loopback socket")
	}
	var n uint32 = 4096
	for range 4 {
		if n < 4 || n > 32<<20 {
			break
		}
		table := make([]byte, n)
		rc, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&n)), //nolint:gosec // IP Helper reads the bounded buffer length and writes the required size
			0, windows.AF_INET, tcpTableOwnerPIDConnections, 0)
		if syscall.Errno(rc) == windows.ERROR_INSUFFICIENT_BUFFER {
			continue
		}
		if rc != 0 {
			return 0, syscall.Errno(rc)
		}
		count := int(binary.LittleEndian.Uint32(table))
		rows := table[4:]
		if count > len(rows)/rowSize {
			break
		}
		for range count {
			row := rows[:rowSize]
			rows = rows[rowSize:]
			if binary.LittleEndian.Uint32(row) == established &&
				bytes.Equal(row[4:8], server.IP.To4()) && int(binary.BigEndian.Uint16(row[8:10])) == server.Port &&
				bytes.Equal(row[12:16], client.IP.To4()) && int(binary.BigEndian.Uint16(row[16:18])) == client.Port {
				return int(binary.LittleEndian.Uint32(row[20:])), nil
			}
		}
		break
	}
	return 0, errors.New("management connection owner unavailable")
}
