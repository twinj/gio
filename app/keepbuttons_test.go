// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"testing"

	"gioui.org/unit"
)

// TestKeepButtonsOptionSetsConfigAndSurvivesOtherOptions proves the option
// sets Config.KeepButtons (and false clears it), and that applying other
// options leaves it alone. The native effect (the close, miniaturize and
// zoom buttons staying visible on an undecorated macOS window) needs a
// live NSWindow, which a Go test cannot create.
func TestKeepButtonsOptionSetsConfigAndSurvivesOtherOptions(t *testing.T) {
	m := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	var c Config
	c.apply(m, []Option{Decorated(false), KeepButtons(true)})
	if !c.KeepButtons || c.Decorated {
		t.Fatalf("got %+v, want KeepButtons set", c)
	}
	c.apply(m, []Option{Title("x")})
	if !c.KeepButtons {
		t.Errorf("an unrelated option cleared KeepButtons")
	}
	c.apply(m, []Option{KeepButtons(false)})
	if c.KeepButtons {
		t.Errorf("KeepButtons(false) left it set")
	}
}
