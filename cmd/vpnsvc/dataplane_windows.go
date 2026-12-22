package main

import (
	"splitway/internal/engine/singbox"
	"splitway/internal/platform/windows"
	"splitway/internal/session"
)

type dataPlane struct {
	*singbox.Supervisor
	singbox.PolicyFiles
}

func (e engines) dataPlane(workDir string) session.DataPlane {
	return dataPlane{
		Supervisor:  singbox.NewSupervisor(e.singBox, workDir, e.lock),
		PolicyFiles: singbox.PolicyFiles{Dir: workDir, ProxyStats: true, StartupLog: true},
	}
}

func (e engines) latencyTest(workDir string, exclude []string) session.URLTester {
	return singbox.NewTester(e.singBox, workDir, e.lock, func() string {
		return windows.DefaultInterface(exclude...)
	}).Delays
}
