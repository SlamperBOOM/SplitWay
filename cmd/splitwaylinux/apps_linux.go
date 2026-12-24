//go:build linux && !android

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func (v *VPN) PickExecutable() (string, error) {
	path, err := application.Get().Dialog.OpenFile().SetDirectory("/usr/bin").CanChooseFiles(true).PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	return executable(path)
}
