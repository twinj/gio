// SPDX-License-Identifier: Unlicense OR MIT

package app

/*
#include <Foundation/Foundation.h>

__attribute__ ((visibility ("hidden"))) void gio_runOnMain(uintptr_t h);
__attribute__ ((visibility ("hidden"))) CFTypeRef gio_createDisplayLink(void);
__attribute__ ((visibility ("hidden"))) void gio_releaseDisplayLink(CFTypeRef dl);
__attribute__ ((visibility ("hidden"))) int gio_startDisplayLink(CFTypeRef dl);
__attribute__ ((visibility ("hidden"))) int gio_stopDisplayLink(CFTypeRef dl);
__attribute__ ((visibility ("hidden"))) int gio_setDisplayLinkDisplay(CFTypeRef dl, uint64_t did);
__attribute__ ((visibility ("hidden"))) void gio_hideCursor();
__attribute__ ((visibility ("hidden"))) void gio_showCursor();
__attribute__ ((visibility ("hidden"))) void gio_setCursor(NSUInteger curID);

static bool isMainThread() {
	return [NSThread isMainThread];
}

static NSUInteger nsstringLength(CFTypeRef cstr) {
	NSString *str = (__bridge NSString *)cstr;
	return [str length];
}

static void nsstringGetCharacters(CFTypeRef cstr, unichar *chars, NSUInteger loc, NSUInteger length) {
	NSString *str = (__bridge NSString *)cstr;
	[str getCharacters:chars range:NSMakeRange(loc, length)];
}

static CFTypeRef newNSString(unichar *chars, NSUInteger length) {
	@autoreleasepool {
		NSString *s = [NSString string];
		if (length > 0) {
			s = [NSString stringWithCharacters:chars length:length];
		}
		return CFBridgingRetain(s);
	}
}
*/
import "C"

import (
	"runtime/cgo"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"gioui.org/io/pointer"
)

// displayLink is the state for a display link (CVDisplayLinkRef on macOS,
// CADisplayLink on iOS). It runs a state-machine goroutine that keeps the
// display link running for a while after being stopped to avoid the thread
// start/stop overhead and because the CVDisplayLink sometimes fails to
// start, stop and start again within a short duration.
//
// The system has no display link to give while there is no active display,
// such as when the screen is asleep or unplugged, and one it gave earlier may
// fall silent. Neither is an error: the goroutine makes a new link once there
// is a display again.
type displayLink struct {
	callback func()
	// states is for starting or stopping the display link.
	states chan bool
	// done is closed when the display link is destroyed.
	done chan struct{}
	// dids receives the display id when the callback owner is moved
	// to a different screen.
	dids chan uint64
	// running tracks the desired state of the link.
	running atomic.Bool
	// ticks counts the callbacks from the system.
	ticks atomic.Uint64
}

// linkDriver is the system's display links. Links are CFTypeRefs.
type linkDriver struct {
	// create returns 0 when there is no display to link to.
	create func() uintptr
	// start and setDisplay report whether they succeeded.
	start      func(dl uintptr) bool
	stop       func(dl uintptr)
	release    func(dl uintptr)
	setDisplay func(dl uintptr, did uint64) bool
}

var systemLinks = linkDriver{
	create:  func() uintptr { return uintptr(C.gio_createDisplayLink()) },
	start:   func(dl uintptr) bool { return C.gio_startDisplayLink(C.CFTypeRef(dl)) == 0 },
	stop:    func(dl uintptr) { C.gio_stopDisplayLink(C.CFTypeRef(dl)) },
	release: func(dl uintptr) { C.gio_releaseDisplayLink(C.CFTypeRef(dl)) },
	setDisplay: func(dl uintptr, did uint64) bool {
		return C.gio_setDisplayLinkDisplay(C.CFTypeRef(dl), C.uint64_t(did)) == 0
	},
}

// displayLinks maps links to *displayLinks.
var displayLinks sync.Map

func isMainThread() bool {
	return bool(C.isMainThread())
}

// runOnMain runs the function on the main thread.
func runOnMain(f func()) {
	if isMainThread() {
		f()
		return
	}
	postOnMain(f)
}

// postOnMain schedules f to run on the main thread later.
func postOnMain(f func()) {
	C.gio_runOnMain(C.uintptr_t(cgo.NewHandle(f)))
}

//export gio_runFunc
func gio_runFunc(h C.uintptr_t) {
	handle := cgo.Handle(h)
	defer handle.Delete()
	f := handle.Value().(func())
	f()
}

// nsstringToString converts a NSString to a Go string.
func nsstringToString(str C.CFTypeRef) string {
	if str == 0 {
		return ""
	}
	n := C.nsstringLength(str)
	chars := make([]uint16, n)
	C.nsstringGetCharacters(str, (*C.unichar)(unsafe.Pointer(unsafe.SliceData(chars))), 0, n)
	utf8 := utf16.Decode(chars)
	return string(utf8)
}

// stringToNSString converts a Go string to a retained NSString.
func stringToNSString(str string) C.CFTypeRef {
	u16 := utf16.Encode([]rune(str))
	chars := (*C.unichar)(unsafe.Pointer(unsafe.SliceData(u16)))
	return C.newNSString(chars, C.NSUInteger(len(u16)))
}

func newDisplayLink(callback func()) *displayLink {
	return newDisplayLinkFrom(systemLinks, linkTimeout, callback)
}

// newDisplayLinkFrom replaces a link that has been silent for timeout after it
// was started, and waits as long between attempts to get one. A zero timeout
// is for a system where links are always there.
func newDisplayLinkFrom(links linkDriver, timeout time.Duration, callback func()) *displayLink {
	d := &displayLink{
		callback: callback,
		done:     make(chan struct{}),
		states:   make(chan bool),
		dids:     make(chan uint64),
	}
	go d.run(links, links.create(), timeout)
	return d
}

// run owns dl, which is 0 while there is none.
func (d *displayLink) run(links linkDriver, dl uintptr, timeout time.Duration) {
	var (
		started bool
		did     uint64 // the display to link to, 0 for any.
		seen    uint64 // ticks at the latest check.
	)
	drop := func() {
		if dl == 0 {
			return
		}
		displayLinks.Delete(dl)
		if started {
			links.stop(dl)
			started = false
		}
		links.release(dl)
		dl = 0
	}
	defer drop()
	if dl != 0 {
		displayLinks.Store(dl, d)
	}
	// begin starts the link, if there is a display for it.
	begin := func() {
		if started {
			return
		}
		if dl == 0 {
			if dl = links.create(); dl == 0 {
				return
			}
			displayLinks.Store(dl, d)
			if did != 0 {
				// If it fails, the link stays on the display it was made for.
				links.setDisplay(dl, did)
			}
		}
		if started = links.start(dl); !started {
			drop()
		}
	}
	var stopTimer *time.Timer
	var tchan <-chan time.Time
	// check runs while the link is wanted.
	check := time.NewTicker(max(timeout, 1))
	check.Stop()
	defer check.Stop()
	for {
		select {
		case <-tchan:
			tchan = nil
			if started {
				started = false
				links.stop(dl)
			}
		case start := <-d.states:
			switch {
			case !start && tchan == nil:
				// stopTimeout is the delay before stopping the display link to
				// avoid the overhead of frequently starting and stopping the
				// link thread.
				const stopTimeout = 500 * time.Millisecond
				if stopTimer == nil {
					stopTimer = time.NewTimer(stopTimeout)
				} else {
					// stopTimer is always drained when tchan == nil.
					stopTimer.Reset(stopTimeout)
				}
				tchan = stopTimer.C
				d.running.Store(false)
				check.Stop()
			case start:
				if tchan != nil && !stopTimer.Stop() {
					<-tchan
				}
				tchan = nil
				if !d.running.Swap(true) && timeout > 0 {
					seen = d.ticks.Load()
					check.Reset(timeout)
				}
				begin()
			}
		case <-check.C:
			if !d.running.Load() {
				break
			}
			if now := d.ticks.Load(); now != seen {
				seen = now
				break
			}
			// The display is asleep or gone. Try a new link, and keep the
			// client going meanwhile, if slowly.
			drop()
			begin()
			d.callback()
		case did = <-d.dids:
			if dl != 0 && did != 0 && !links.setDisplay(dl, did) {
				drop()
				if d.running.Load() {
					begin()
				}
			}
		case <-d.done:
			return
		}
	}
}

func (d *displayLink) Start() {
	d.states <- true
}

func (d *displayLink) Stop() {
	d.states <- false
}

func (d *displayLink) Close() {
	close(d.done)
}

func (d *displayLink) SetDisplayID(did uint64) {
	d.dids <- did
}

//export gio_onFrameCallback
func gio_onFrameCallback(ref C.CFTypeRef) {
	onDisplayLink(uintptr(ref))
}

func onDisplayLink(dl uintptr) {
	v, exists := displayLinks.Load(dl)
	if !exists {
		return
	}
	d := v.(*displayLink)
	d.ticks.Add(1)
	if d.running.Load() {
		d.callback()
	}
}

var macosCursorID = [...]byte{
	pointer.CursorDefault:                  0,
	pointer.CursorNone:                     1,
	pointer.CursorText:                     2,
	pointer.CursorVerticalText:             3,
	pointer.CursorPointer:                  4,
	pointer.CursorCrosshair:                5,
	pointer.CursorAllScroll:                6,
	pointer.CursorColResize:                7,
	pointer.CursorRowResize:                8,
	pointer.CursorGrab:                     9,
	pointer.CursorGrabbing:                 10,
	pointer.CursorNotAllowed:               11,
	pointer.CursorWait:                     12,
	pointer.CursorProgress:                 13,
	pointer.CursorNorthWestResize:          14,
	pointer.CursorNorthEastResize:          15,
	pointer.CursorSouthWestResize:          16,
	pointer.CursorSouthEastResize:          17,
	pointer.CursorNorthSouthResize:         18,
	pointer.CursorEastWestResize:           19,
	pointer.CursorWestResize:               20,
	pointer.CursorEastResize:               21,
	pointer.CursorNorthResize:              22,
	pointer.CursorSouthResize:              23,
	pointer.CursorNorthEastSouthWestResize: 24,
	pointer.CursorNorthWestSouthEastResize: 25,
}

// windowSetCursor updates the cursor from the current one to a new one
// and returns the new one.
func windowSetCursor(from, to pointer.Cursor) pointer.Cursor {
	if from == to {
		return to
	}
	if to == pointer.CursorNone {
		C.gio_hideCursor()
		return to
	}
	if from == pointer.CursorNone {
		C.gio_showCursor()
	}
	C.gio_setCursor(C.NSUInteger(macosCursorID[to]))
	return to
}

func (w *window) wakeup() {
	postOnMain(func() {
		w.loop.Wakeup()
		w.loop.FlushEvents()
	})
}
