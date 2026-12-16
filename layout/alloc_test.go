// SPDX-License-Identifier: Unlicense OR MIT

//go:build !race

package layout

import (
	"image"
	"testing"

	"gioui.org/op"
)

func TestStackAllocs(t *testing.T) {
	var ops op.Ops
	allocs := testing.AllocsPerRun(1, func() {
		ops.Reset()
		gtx := Context{
			Ops: &ops,
		}
		Stack{}.Layout(gtx,
			Stacked(func(gtx Context) Dimensions {
				return Dimensions{Size: image.Point{X: 50, Y: 50}}
			}),
		)
	})
	if allocs != 0 {
		t.Errorf("expected no allocs, got %f", allocs)
	}
}

func TestFlexAllocs(t *testing.T) {
	var ops op.Ops
	allocs := testing.AllocsPerRun(1, func() {
		ops.Reset()
		gtx := Context{
			Ops: &ops,
		}
		Flex{}.Layout(gtx,
			Rigid(func(gtx Context) Dimensions {
				return Dimensions{Size: image.Point{X: 50, Y: 50}}
			}),
		)
	})
	if allocs != 0 {
		t.Errorf("expected no allocs, got %f", allocs)
	}
}

func TestFlexManyChildrenAllocs(t *testing.T) {
	var ops op.Ops
	w := func(gtx Context) Dimensions {
		return Dimensions{Size: image.Point{X: 5, Y: 5}}
	}
	children := make([]FlexChild, 100)
	for i := range children {
		children[i] = Rigid(w)
		if i%3 == 0 {
			children[i] = Flexed(1, w)
		}
	}
	layout := func() {
		ops.Reset()
		gtx := Context{
			Ops:         &ops,
			Constraints: Exact(image.Pt(1000, 100)),
		}
		Flex{}.Layout(gtx, children...)
	}
	layout()
	allocs := testing.AllocsPerRun(10, layout)
	if allocs != 0 {
		t.Errorf("expected no allocs, got %f", allocs)
	}
}
