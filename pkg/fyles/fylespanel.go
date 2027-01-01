package fyles

import (
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"github.com/FyshOS/appie"
	"github.com/FyshOS/fancyfs"
	"github.com/FyshOS/fyles/pkg/archive"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
)

type Panel struct {
	widget.BaseWidget

	HideParent bool
	Filter     storage.FileFilter
	// Actions, if set, returns extra context menu items for a listed item.
	// An item listed with its own icon has a context menu only if it has
	// actions, which appear under the standard "Open" item.
	Actions func(fyne.URI) []*fyne.MenuItem

	items []*fileData
	dir   fyne.URI // the directory shown by SetDir, nil for a custom listing

	content  *widget.GridWrap
	bg       *canvas.Image
	cb       func(fyne.URI)
	selected widget.GridWrapItemID
	cols     int // column count the content height was last measured with
	win      fyne.Window
	apps     appie.Provider

	watch    *dirWatch      // reports changes in dir while the panel is on screen
	renderer *panelRenderer // nil when the panel is not being shown
	stale    bool           // dir went unwatched for a while, so list it again when shown
}

func NewFylesPanel(c func(fyne.URI), w fyne.Window) *Panel {
	p := &Panel{cb: c, win: w, apps: appie.SystemProvider()}
	p.ExtendBaseWidget(p)

	p.content = widget.NewGridWrap(
		func() int {
			return len(p.items)
		},
		func() fyne.CanvasObject {
			icon := &fileItem{parent: p}
			icon.ExtendBaseWidget(icon)
			return icon
		},
		func(id widget.GridWrapItemID, obj fyne.CanvasObject) {
			icon := obj.(*fileItem)
			icon.setData(p.items[id])
		},
	)
	p.content.OnSelected = func(id widget.GridWrapItemID) {
		p.selected = id
		p.cb(p.items[id].location)
	}

	p.bg = &canvas.Image{}
	p.bg.Translucency = 0.7
	p.bg.FillMode = canvas.ImageFillCover

	return p
}

func (p *Panel) ClearSelection() {
	p.content.Unselect(p.selected)
}

func (p *Panel) CreateRenderer() fyne.WidgetRenderer {
	r := &panelRenderer{
		WidgetRenderer: widget.NewSimpleRenderer(container.NewStack(p.bg, p.content)),
		panel:          p,
	}
	p.renderer = r
	p.startWatch()
	if p.stale {
		p.stale = false
		p.loadDir()
	}
	return r
}

// panelRenderer ties watching the directory to the panel being shown.
type panelRenderer struct {
	fyne.WidgetRenderer
	panel *Panel
}

func (r *panelRenderer) Destroy() {
	r.WidgetRenderer.Destroy()

	p := r.panel
	if p.renderer != r {
		return
	}
	p.renderer = nil
	p.stopWatch()
	p.stale = p.dir != nil
}

// Resize lays out the panel, and re-measures the content when the number of columns changes.
// GridWrap caches its content height until refreshed, so without this the scroll range
// stays at whatever was calculated for the old width (a single column before first layout).
func (p *Panel) Resize(s fyne.Size) {
	p.BaseWidget.Resize(s)

	if cols := p.content.ColumnCount(); cols != p.cols {
		p.cols = cols
		p.content.Refresh()
	}
}

// SetDir asks the fyles panel to display the specified directory,
// which may also be an archive file or a folder inside one.
//
// While the panel is on screen it follows the directory, updating when items
// are added, removed, renamed or written to. Archives are not followed.
func (p *Panel) SetDir(u fyne.URI) {
	p.dir = archive.Resolve(u)
	p.startWatch() // before reading, so nothing is missed in between
	p.loadDir()
}

// loadDir reads the current directory and shows what it contains.
func (p *Panel) loadDir() {
	u := p.dir
	p.content.Unselect(p.selected)

	var items []*fileData
	if !p.HideParent {
		parent, err := storage.Parent(u)
		trim := parent.String()
		if trim[len(trim)-1] == '/' {
			trim = trim[:len(trim)-1]
		}
		parent, _ = storage.ParseURI(trim)
		if err == nil {
			items = append(items, &fileData{name: "(Parent)", location: parent, dir: true, parent: true})
		}
	}
	list, err := storage.List(u)
	if err != nil {
		fyne.LogError("Could not read dir", err)
	} else {
		p.addListing(list, items)
	}

	var ff *fancyfs.FancyFolder
	if !archive.Within(u) { // archives carry no folder metadata, and probing would read them
		ff, err = fancyfs.DetailsForFolder(u)
	}
	if ff == nil || err != nil {
		if err != nil && err != fancyfs.ErrNoMetadata {
			fyne.LogError("Could not read dir metadata", err)
		}

		// reset, cover mode needs an image to measure
		p.setBackground("", nil, canvas.ImageFillContain)
		return
	}

	file := ""
	if ff.BackgroundURI != nil {
		file = ff.BackgroundURI.Path()
	}
	p.setBackground(file, ff.BackgroundResource, ff.BackgroundFill)
}

// setBackground shows the image behind the items. Nothing is drawn again if
// it is already showing, so following a busy directory does not keep decoding it.
func (p *Panel) setBackground(file string, res fyne.Resource, fill canvas.ImageFill) {
	same := (res == nil) == (p.bg.Resource == nil)
	if same && res != nil {
		same = res.Name() == p.bg.Resource.Name()
	}
	if same && file == p.bg.File && fill == p.bg.FillMode && p.bg.Image == nil {
		return
	}

	p.bg.File = file
	p.bg.Resource = res
	p.bg.Image = nil
	p.bg.FillMode = fill
	p.bg.Refresh()
}

// startWatch follows the current directory, if it is one that can be followed
// and the panel is being shown, in place of whatever was followed before.
func (p *Panel) startWatch() {
	path := ""
	if p.renderer != nil && p.dir != nil && p.dir.Scheme() == "file" {
		path = p.dir.Path()
	}
	if p.watch != nil && p.watch.path == path {
		return
	}
	p.stopWatch()
	if path == "" {
		return
	}

	p.watch = startDirWatch(path, func(w *dirWatch) {
		fyne.Do(func() {
			p.dirChanged(w)
		})
	})
}

func (p *Panel) stopWatch() {
	if p.watch != nil {
		p.watch.stop()
		p.watch = nil
	}
}

// dirChanged updates the panel for a change reported by w, unless the panel
// has moved on to another directory since.
func (p *Panel) dirChanged(w *dirWatch) {
	if p.watch != w {
		return
	}
	p.loadDir()
}

// SetListing asks the fyles panel to display a list of URIs.
// This supports manually creating a collection of items not in a standard directory.
func (p *Panel) SetListing(u []fyne.URI) {
	p.dir = nil
	p.stopWatch()
	p.content.Unselect(p.selected)

	var items []*fileData
	p.addListing(u, items)
}

// reload updates the panel after the item at old was renamed to updated,
// or removed when updated is nil.
func (p *Panel) reload(old, updated fyne.URI) {
	if p.dir != nil {
		p.SetDir(p.dir)
		return
	}

	// a custom listing cannot be re-read, so patch the items we were given
	list := make([]fyne.URI, 0, len(p.items))
	for _, item := range p.items {
		if item.location.String() == old.String() {
			if updated == nil {
				continue
			}
			item.location = updated
		}
		list = append(list, item.location)
	}
	p.SetListing(list)
}

func (p *Panel) addListing(list []fyne.URI, items []*fileData) {
	for _, item := range list {
		if p.Filter != nil && !p.Filter.Matches(item) {
			continue
		}

		dir, _ := storage.CanList(item)
		if archive.IsFile(item) {
			dir = true // browsed like a folder
		}
		items = append(items, &fileData{name: fileName(item), location: item, dir: dir})
	}

	p.items = items
	p.content.Refresh()
}
