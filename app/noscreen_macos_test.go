// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios

package app

import (
	"image"
	"os"
	"testing"

	"gioui.org/io/system"
	"gioui.org/op"
)

// mainFuncs are run on the main thread, for tests that use AppKit.
var mainFuncs = make(chan func())

func TestMain(m *testing.M) {
	// The test binary's init locked this goroutine to the main thread.
	go func() { os.Exit(m.Run()) }()
	for f := range mainFuncs {
		f()
	}
}

func onMain(t *testing.T, f func()) {
	t.Helper()
	done := make(chan any)
	mainFuncs <- func() {
		defer func() { done <- recover() }()
		f()
	}
	if err := <-done; err != nil {
		t.Fatalf("panic: %v", err)
	}
}

// withoutDisplay has the system give no display link, as it does while the
// screen is asleep.
func withoutDisplay(t *testing.T) {
	create := systemLinks.create
	systemLinks.create = func() uintptr { return 0 }
	t.Cleanup(func() { systemLinks.create = create })
}

func testWindow() (*Window, *window) {
	win := new(Window)
	w := &window{redraw: make(chan struct{}, 1), w: &callbacks{win}}
	w.loop = newEventLoop(w.w, func() {})
	win.driver = w
	return win, w
}

func TestNoScreen_AWindowIsMade(t *testing.T) {
	withoutDisplay(t)
	onMain(t, func() {
		_, w := testWindow()
		if err := w.init(false); err != nil {
			t.Fatal(err)
		}
		if w.view == 0 {
			t.Error("the window has no view")
		}
	})
}

// A view has no window when it is about to close, and no scale then.
func TestNoScreen_OptionsWithoutAScale(t *testing.T) {
	onMain(t, func() {
		_, w := testWindow()
		if err := w.init(false); err != nil {
			t.Fatal(err)
		}
		w.Configure([]Option{Title("x")})
		w.Perform(system.ActionCenter)
	})
}

// A view without a size has no drawable to give.
func TestNoScreen_AFrameIsSkippedWithoutASurface(t *testing.T) {
	onMain(t, func() {
		win, w := testWindow()
		if err := w.init(false); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			win.hasNextFrame = false
			if err := win.validateAndProcess(image.Pt(10, 10), true, new(op.Ops), nil); err != nil {
				t.Fatalf("the window would close: %v", err)
			}
			if !win.hasNextFrame {
				t.Fatal("no later frame is asked for")
			}
		}
		win.destroyGPU()
	})
}

// AppKit calls a view also before it has its handle and while it goes away.
func TestNoScreen_CallsToAViewWithoutAWindow(t *testing.T) {
	onMain(t, func() {
		gio_onChangeScreen(0, 0)
		gio_onAttached(0, 0)
		gio_onDraw(0)
		gio_onFocus(0, 0)
		gio_onFlagsChanged(0, 0)
		gio_hasMarkedText(0)
		if gio_onCloseRequest(0) == 0 {
			t.Error("a view without a window keeps it open")
		}
		gio_onDestroy(0)
	})
}

func TestNoScreen_DestroyedWhileDrawing(t *testing.T) {
	onMain(t, func() {
		win, _ := testWindow()
		win.driver = nil
		ack := make(chan struct{}, 1)
		win.processFrame(new(op.Ops), ack)
		if len(ack) != 1 {
			t.Error("the client waits for ever")
		}
	})
}
