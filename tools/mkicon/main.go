// Command mkicon renders the icon SVGs in tools/mkicon with headless Microsoft Edge and writes:
//
//   - installer/CustomVPNClient.ico: the app icon (Start menu shortcut, Add or Remove Programs, setup.exe)
//   - installer/logo.png: the 64 px app icon in the setup window
//   - cmd/vpnui/rsrc_windows_amd64.syso: the same icon as resource 3, where Wails looks for the window
//     icon, and the manifest (Common Controls v6, per-monitor DPI)
//   - cmd/vpnui/icons/tray-*.ico: the tray icon for each look (go, wait, blocked, off, and down when the service is not reachable)
//
// Small sizes (24 px and down) come from their own 16 px grid drawing, not from shrinking the big one.
// Run it from the repository root after changing an SVG: go run ./tools/mkicon
package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/tc-hib/winres"
)

const src = "tools/mkicon"

var edge = filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "mkicon:", err)
		os.Exit(1)
	}
}

func run() error {
	tmp, err := os.MkdirTemp("", "mkicon")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	app, err := icon(tmp, func(size int) string {
		if size <= 24 {
			return "app-small.svg"
		}
		return "app.svg"
	}, 16, 20, 24, 32, 40, 48, 64, 256)
	if err != nil {
		return err
	}
	if err := saveICO(app, "installer/CustomVPNClient.ico"); err != nil {
		return err
	}
	logo, err := render(tmp, "app.svg", 64)
	if err != nil {
		return err
	}
	if err := savePNG(logo, "installer/logo.png"); err != nil {
		return err
	}
	rs := winres.ResourceSet{}
	if err := rs.SetIcon(winres.ID(3), app); err != nil {
		return err
	}
	// Common Controls v6: dialogs with their own button labels need TaskDialog; without
	// it Wails falls back to a MessageBox with Yes/No/Cancel.
	rs.SetManifest(winres.AppManifest{Compatibility: winres.Win10AndAbove, DPIAwareness: winres.DPIPerMonitorV2, UseCommonControlsV6: true})
	syso, err := os.Create("cmd/vpnui/rsrc_windows_amd64.syso")
	if err != nil {
		return err
	}
	if err := rs.WriteObject(syso, winres.ArchAMD64); err != nil {
		_ = syso.Close()
		return err
	}
	if err := syso.Close(); err != nil {
		return err
	}

	for _, look := range []string{"go", "wait", "blocked", "off", "down"} {
		svg := "tray-" + look + ".svg"
		tray, err := icon(tmp, func(int) string { return svg }, 16, 20, 24, 32)
		if err != nil {
			return err
		}
		if err := saveICO(tray, "cmd/vpnui/icons/tray-"+look+".ico"); err != nil {
			return err
		}
	}
	return nil
}

// icon renders one image per size, each from the SVG pick names for that size.
func icon(tmp string, pick func(size int) string, sizes ...int) (*winres.Icon, error) {
	var imgs []image.Image
	for _, size := range sizes {
		img, err := render(tmp, pick(size), size)
		if err != nil {
			return nil, err
		}
		imgs = append(imgs, img)
	}
	return winres.NewIconFromImages(imgs)
}

func render(tmp, svg string, size int) (image.Image, error) {
	abs, err := filepath.Abs(filepath.Join(src, svg))
	if err != nil {
		return nil, err
	}
	out := filepath.Join(tmp, fmt.Sprintf("%s-%d.png", svg, size))
	cmd := exec.Command(edge, "--headless=new", "--disable-gpu", "--hide-scrollbars", // #nosec G204 -- fixed Edge path, arguments built here
		"--force-device-scale-factor=1", "--default-background-color=00000000",
		"--user-data-dir="+filepath.Join(tmp, "edge"),
		fmt.Sprintf("--window-size=%d,%d", size, size), "--screenshot="+out,
		"file:///"+filepath.ToSlash(abs))
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("edge %s at %d px: %v\n%s", svg, size, err, b)
	}
	// msedge.exe can return before its browser process writes the file: wait for a whole PNG.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		img, err := decode(out)
		if err == nil {
			if img.Bounds().Dx() != size {
				return nil, fmt.Errorf("%s rendered at %d px, want %d", svg, img.Bounds().Dx(), size)
			}
			return img, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("edge wrote no screenshot for %s at %d px: %w", svg, size, err)
		}
	}
}

func decode(path string) (image.Image, error) {
	f, err := os.Open(path) // #nosec G304 -- a file this tool wrote
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func savePNG(img image.Image, path string) error {
	f, err := os.Create(path) // #nosec G304 -- fixed output paths in the repository
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func saveICO(icon *winres.Icon, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.Create(path) // #nosec G304 -- fixed output paths in the repository
	if err != nil {
		return err
	}
	if err := icon.SaveICO(f); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
