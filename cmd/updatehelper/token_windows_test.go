package main

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestTokenElevation(t *testing.T) {
	token := windows.GetCurrentProcessToken()
	got, err := tokenElevated(token)
	if err != nil {
		t.Fatal(err)
	}
	if got != token.IsElevated() {
		t.Fatal("unexpected elevation state")
	}
	if _, err := tokenElevated(0); err == nil {
		t.Fatal("invalid token accepted")
	}
}
