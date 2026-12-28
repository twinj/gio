// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin

package app

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeLinks are display links of a system whose display comes and goes.
type fakeLinks struct {
	mu      sync.Mutex
	awake   bool
	made    uintptr
	running map[uintptr]bool // the links that are not released.
	display uint64
}

func (f *fakeLinks) driver() linkDriver {
	locked := func(g func()) {
		f.mu.Lock()
		defer f.mu.Unlock()
		g()
	}
	return linkDriver{
		create: func() (dl uintptr) {
			locked(func() {
				if f.awake {
					f.made++
					dl = 1<<40 + f.made
					f.running[dl] = false
				}
			})
			return dl
		},
		start: func(dl uintptr) (ok bool) {
			locked(func() { ok = f.awake; f.running[dl] = ok })
			return ok
		},
		stop:    func(dl uintptr) { locked(func() { f.running[dl] = false }) },
		release: func(dl uintptr) { locked(func() { delete(f.running, dl) }) },
		setDisplay: func(dl uintptr, did uint64) (ok bool) {
			locked(func() {
				if ok = f.awake; ok {
					f.display = did
				}
			})
			return ok
		},
	}
}

// tick is one refresh of the display.
func (f *fakeLinks) tick() {
	f.mu.Lock()
	var on []uintptr
	for dl, running := range f.running {
		if running && f.awake {
			on = append(on, dl)
		}
	}
	f.mu.Unlock()
	for _, dl := range on {
		onDisplayLink(dl)
	}
}

// wake turns the display on or off. Links from before stay silent.
func (f *fakeLinks) wake(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.awake = on
	if !on {
		for dl := range f.running {
			f.running[dl] = false
		}
	}
}

func (f *fakeLinks) links() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.running)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

func TestDisplayLink_WaitsForADisplay(t *testing.T) {
	f := &fakeLinks{running: map[uintptr]bool{}}
	var calls atomic.Int64
	d := newDisplayLinkFrom(f.driver(), 20*time.Millisecond, func() { calls.Add(1) })
	// ticks reports that the display drives the callback, not only the timer.
	ticks := func() bool {
		before := d.ticks.Load()
		f.tick()
		return d.ticks.Load() > before
	}
	d.SetDisplayID(7)
	d.Start()
	eventually(t, "the client stands still without a display", func() bool { return calls.Load() > 2 })
	if n := f.links(); n != 0 {
		t.Fatalf("%d links without a display", n)
	}
	f.wake(true)
	eventually(t, "no link after the display woke", ticks)
	f.mu.Lock()
	if f.display != 7 {
		t.Errorf("linked to display %d", f.display)
	}
	f.mu.Unlock()

	for range 3 { // asleep and awake again while the window is open
		f.wake(false)
		d.SetDisplayID(0) // the window is on no screen
		d.SetDisplayID(8) // or on one that cannot be linked to
		eventually(t, "a silent link is kept", func() bool { return f.links() == 0 })
		f.wake(true)
		eventually(t, "no link after the display came back", ticks)
	}
	if n := f.links(); n != 1 {
		t.Errorf("%d links, want 1", n)
	}

	d.Stop()
	eventually(t, "the link is not stopped", func() bool { return !ticks() })
	n := calls.Load()
	time.Sleep(60 * time.Millisecond)
	if got := calls.Load(); got != n {
		t.Errorf("%d calls after stop", got-n)
	}
	d.Start()
	eventually(t, "it does not start again", ticks)
	d.Close()
	eventually(t, "the link is not released", func() bool { return f.links() == 0 })
}
