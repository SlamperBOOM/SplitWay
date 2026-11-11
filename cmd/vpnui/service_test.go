package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	win "golang.org/x/sys/windows"

	"customvpnclient/internal/ipc"
)

func TestReason(t *testing.T) {
	cases := map[error]string{
		fmt.Errorf("open pipe: %w", win.ERROR_FILE_NOT_FOUND): "SERVICE_NOT_RUNNING",
		context.DeadlineExceeded:                              "SERVICE_NOT_RUNNING",
		fmt.Errorf("open pipe: %w", win.ERROR_ACCESS_DENIED):  ipc.CodeInsufficientRights,
		errors.New("BAD_REQUEST: incompatible protocol"):      "BAD_REQUEST: incompatible protocol",
	}
	for err, want := range cases {
		if got := reason(err); got != want {
			t.Errorf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestCallWithoutService(t *testing.T) {
	v := &VPN{}
	if _, err := v.ListProfiles(); err == nil || !strings.HasPrefix(err.Error(), "SERVICE_NOT_RUNNING") {
		t.Fatalf("err = %v", err)
	}
}
