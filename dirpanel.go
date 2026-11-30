package main

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/widget"

	"github.com/FyshOS/fyles/pkg/fyles"
)

type dirTapPanel struct {
	widget.BaseWidget

	parent *fylesUI
}

func (d *dirTapPanel) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(canvas.NewRectangle(color.Transparent))
}

func (d *dirTapPanel) TappedSecondary(ev *fyne.PointEvent) {
	m := d.buildMenu(d.parent.pwd)
	widget.ShowPopUpMenuAtPosition(m, d.parent.win.Canvas(), ev.AbsolutePosition)
}

func (d *dirTapPanel) buildMenu(u fyne.URI) *fyne.Menu {
	return fyne.NewMenu(
		u.Name(),
		fyne.NewMenuItem("Copy folder path", func() {
			d.parent.win.Clipboard().SetContent(u.Path())
		}),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Get Info", func() {
			fyles.ShowInfo(u, d.parent.win)
		}),
	)
}

func newDirTapPanel(ui *fylesUI) *dirTapPanel {
	d := &dirTapPanel{parent: ui}
	d.ExtendBaseWidget(d)
	return d
}
