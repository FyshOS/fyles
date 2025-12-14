package main

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
	xWidget "fyne.io/x/fyne/widget"

	"github.com/FyshOS/fyles/pkg/archive"
	"github.com/FyshOS/fyles/pkg/fyles"
)

type fylesUI struct {
	win        fyne.Window
	pwd        fyne.URI
	fileScroll *container.Scroll
	fileTree   *xWidget.FileTree
	items      *fyles.Panel
	filePath   *widget.Label
	newFolder  *widget.Button
	back       *widget.ToolbarAction
	forward    *widget.ToolbarAction

	// tree nodes visited in order, with historyPos marking the current one
	history    []widget.TreeNodeID
	historyPos int

	filter storage.FileFilter

	// the directory tree presents the home directory under a root of its own,
	// so file URIs must be mapped before they can address a node - see treeID
	homeDir  string
	homeRoot string
	showHidden bool
}

type filter struct{}

func (f *filter) Matches(u fyne.URI) bool {
	return u.Name()[0] != '.'
}

func filterHidden() storage.FileFilter {
	return &filter{}
}

type dirFilter struct {
	storage.FileFilter
}

func (f *dirFilter) Matches(u fyne.URI) bool {
	if f.FileFilter != nil && !f.FileFilter.Matches(u) {
		return false
	}

	listable, _ := storage.CanList(u)
	return listable || archive.IsFile(u)
}

func filterDir(files storage.FileFilter) storage.FileFilter {
	return &dirFilter{FileFilter: files}
}
