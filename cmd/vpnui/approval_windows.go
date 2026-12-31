package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"regexp"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"splitway/internal/ipc"
)

const approvalPipe = `\\.\pipe\Splitway.Share.`
const handoffLimit = 8 * time.Second

var approvalID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)

// A pipe name locates an approval, it never authorizes one. Hold the ShellExecute
// process handle until it exits. Send metadata only to that particular process.
func sendApproval(listener net.Listener, child windows.Handle, approval shareApproval) bool {
	pid, err := windows.GetProcessId(child)
	if err != nil || pid == 0 {
		return false
	}
	timer := time.AfterFunc(handoffLimit, func() { _ = listener.Close() })
	defer timer.Stop()
	c, err := listener.Accept()
	if err != nil {
		return false
	}
	defer c.Close()
	handle, ok := c.(interface{ Fd() uintptr })
	var actual uint32
	if !ok || windows.GetNamedPipeClientProcessId(windows.Handle(handle.Fd()), &actual) != nil || actual != pid {
		return false
	}
	if c.SetDeadline(time.Now().Add(handoffLimit)) != nil || json.NewEncoder(c).Encode(approval) != nil {
		return false
	}
	// Windows may discard unread bytes on close. Wait for the child to consume them.
	var ack [1]byte
	_, err = io.ReadFull(c, ack[:])
	return err == nil && ack[0] == 1
}

func receiveApproval(flag, locator string) (shareApproval, bool) {
	var a shareApproval
	if !approvalID.MatchString(locator) || (flag != shareFlag && flag != qrFlag && flag != backupFlag) {
		return a, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), handoffLimit)
	defer cancel()
	// Do not allow the caller to impersonate an elevated token.
	c, err := winio.DialPipeAccessImpLevel(ctx, approvalPipe+locator, windows.GENERIC_READ|windows.GENERIC_WRITE, winio.PipeImpLevelAnonymous)
	if err != nil {
		return a, false
	}
	defer c.Close()
	if !ipc.InstalledUIServer(c) || c.SetDeadline(time.Now().Add(handoffLimit)) != nil {
		return a, false
	}
	a, ok := readApproval(c, flag)
	if !ok {
		return shareApproval{}, false
	}
	_, err = c.Write([]byte{1})
	return a, err == nil
}

func readApproval(src io.Reader, flag string) (shareApproval, bool) {
	var a shareApproval
	line, err := bufio.NewReader(io.LimitReader(src, 1024)).ReadBytes('\n')
	if err != nil {
		return a, false
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF {
		return shareApproval{}, false
	}
	if flag == backupFlag {
		return a, a.Backup != nil && a.Action == "backup"
	}
	if a.Backup != nil || a.Validate() != nil || !validShareScope(a.Scope, a.ShareTarget) {
		return shareApproval{}, false
	}
	return a, (flag == shareFlag && a.Action == "copy") || (flag == qrFlag && a.Action == "qr")
}
