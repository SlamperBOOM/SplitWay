package main

import (
	"testing"

	"splitway/internal/selfupdate"
)

func TestExplicitUpdateInstall(t *testing.T) {
	var d downloadState
	if d.startInstall(testVersion) {
		t.Fatal("installed unverified package")
	}
	d.progress = UpdateProgress{Version: testVersion, Phase: updateReady}
	if d.startInstall("0.0.1") || !d.startInstall(testVersion) || d.startInstall(testVersion) {
		t.Fatal("expected exactly one matching confirmation")
	}
	if _, ok := d.begin(t.Context(), testVersion); ok {
		t.Fatal("download started during installation")
	}
	d.installResult(testVersion, selfupdate.Cancelled)
	if d.snapshot().Phase != "installCancelled" {
		t.Fatal("UAC decline lost")
	}
	d.installResult(testVersion, selfupdate.Reboot)
	if d.snapshot().Phase != "reboot" {
		t.Fatal("missing reboot notice")
	}
}

func TestUpdateStartup(t *testing.T) {
	for _, tc := range []struct {
		ui, svc, phase string
	}{
		{testVersion, testVersion, "installed"},
		{testVersion, "1.0.0", "installFailed"},
		{"1.0.0", testVersion, "installFailed"},
		{testVersion, "", "installFailed"},
	} {
		var d downloadState
		d.receiveResult([]string{selfupdate.ResultFlag, testVersion, "0"})
		if d.snapshot().Phase == "installed" {
			t.Fatal("reported success before service handshake")
		}
		if !d.verifyStartup(tc.ui, tc.svc) || d.snapshot().Phase != tc.phase {
			t.Errorf("%+v => %v", tc, d.snapshot())
		}
		if d.verifyStartup(testVersion, testVersion) {
			t.Fatal("verified a second time")
		}
	}
}
