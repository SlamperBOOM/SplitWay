//go:build linux && !android

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"github.com/ebitengine/purego"
)

// A native, one-shot viewer receives the picture through a pipe. Never put
// the link, image or display name in a WebView, process argument or file.
type qrSheet struct {
	Image   []byte
	Caption string
	Russian bool
}

func showNativeQR(picture []byte, caption, lang string) error {
	data, err := json.Marshal(qrSheet{picture, shareName(caption), lang == "ru"})
	if err != nil {
		return err
	}
	defer clear(data)
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd := exec.CommandContext(ctx, "/usr/bin/splitway", "--display-qr")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Run()
}

func displayQR() (err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	invalid := errors.New("cannot display QR")
	defer func() {
		if recover() != nil {
			err = invalid
		}
	}()
	var s qrSheet
	raw, e := io.ReadAll(io.LimitReader(os.Stdin, 512<<10))
	if e != nil {
		return invalid
	}
	defer clear(raw)
	if json.Unmarshal(raw, &s) != nil || len(s.Image) == 0 || len(s.Caption) > 512 || shareName(s.Caption) != s.Caption {
		return invalid
	}
	defer clear(s.Image)
	cfg, e := png.DecodeConfig(bytes.NewReader(s.Image))
	if e != nil || cfg.Width < 60 || cfg.Height != cfg.Width || cfg.Width > 520 {
		return invalid
	}
	lib, e := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if e != nil {
		return invalid
	}
	bind := func(fn any, symbol string) { purego.RegisterLibFunc(fn, lib, symbol) }
	var initGTK func() int32
	var windowNew, keyNew func() uintptr
	var setTitle, labelText func(uintptr, string)
	var hideOnClose, resizable, shrink func(uintptr, int32)
	var boxNew func(int32, int32) uintptr
	var newBytes func(*byte, uintptr) uintptr
	var newTexture func(uintptr, uintptr) uintptr
	var picture func(uintptr) uintptr
	var label, button func(string) uintptr
	var appendWidget, child, controller func(uintptr, uintptr)
	var present, destroy, unref, unrefBytes func(uintptr)
	var visible func(uintptr) int32
	var iterate func(uintptr, int32) int32
	var signal func(uintptr, string, uintptr, uintptr, uintptr, int32) uintptr
	bind(&initGTK, "gtk_init_check")
	bind(&windowNew, "gtk_window_new")
	bind(&setTitle, "gtk_window_set_title")
	bind(&hideOnClose, "gtk_window_set_hide_on_close")
	bind(&resizable, "gtk_window_set_resizable")
	bind(&boxNew, "gtk_box_new")
	bind(&newBytes, "g_bytes_new")
	bind(&newTexture, "gdk_texture_new_from_bytes")
	bind(&picture, "gtk_picture_new_for_paintable")
	bind(&shrink, "gtk_picture_set_can_shrink")
	bind(&label, "gtk_label_new")
	bind(&labelText, "gtk_label_set_text")
	bind(&button, "gtk_button_new_with_label")
	bind(&appendWidget, "gtk_box_append")
	bind(&child, "gtk_window_set_child")
	bind(&present, "gtk_window_present")
	bind(&destroy, "gtk_window_destroy")
	bind(&visible, "gtk_widget_get_visible")
	bind(&unref, "g_object_unref")
	bind(&unrefBytes, "g_bytes_unref")
	bind(&iterate, "g_main_context_iteration")
	bind(&signal, "g_signal_connect_data")
	bind(&controller, "gtk_widget_add_controller")
	bind(&keyNew, "gtk_event_controller_key_new")
	if initGTK() == 0 {
		return invalid
	}
	data := newBytes(&s.Image[0], uintptr(len(s.Image)))
	texture := newTexture(data, 0)
	unrefBytes(data)
	if texture == 0 {
		return invalid
	}
	view := picture(texture)
	unref(texture)
	shrink(view, 0)
	w := windowNew()
	defer destroy(w)
	setTitle(w, "SplitWay · QR")
	resizable(w, 0)
	hideOnClose(w, 1)
	box := boxNew(1, 6)
	child(w, box)
	warning, closeText, countdown := "Anyone who scans this code can use the VPN.", "Close", "Closes in %d s"
	if s.Russian {
		warning, closeText, countdown = "Код даёт доступ к VPN. Не показывайте его посторонним.", "Закрыть", "Окно закроется через %d с"
	}
	caption := []rune(s.Caption)
	if len(caption) > 45 {
		caption = append(caption[:44], '…')
	}
	appendWidget(box, label(string(caption)))
	appendWidget(box, label("  "+warning+"  "))
	appendWidget(box, view)
	timer := label("")
	appendWidget(box, timer)
	ok := button(closeText)
	appendWidget(box, ok)
	closing := false
	signal(ok, "clicked", purego.NewCallback(func(_, _ uintptr) { closing = true }), 0, 0, 0)
	keys := keyNew()
	signal(keys, "key-pressed", purego.NewCallback(func(_, key, _, _, _ uintptr) uintptr {
		if key == 0xff1b {
			closing = true
			return 1
		}
		return 0
	}), 0, 0, 0)
	controller(w, keys)
	present(w)
	end := time.Now().Add(time.Minute)
	last := 0
	for visible(w) != 0 && !closing {
		left := time.Until(end)
		if left <= 0 {
			break
		}
		if seconds := int((left + time.Second - 1) / time.Second); seconds != last {
			last = seconds
			labelText(timer, fmt.Sprintf(countdown, seconds))
		}
		if iterate(0, 0) == 0 {
			time.Sleep(15 * time.Millisecond)
		}
	}
	return nil
}
