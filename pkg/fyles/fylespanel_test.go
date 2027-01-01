package fyles

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"

	"github.com/FyshOS/fyles/pkg/archive"
)

func writeTestZip(t *testing.T, path string, names ...string) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte("content of " + n))
	}
	w.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(items []*fileData) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.name
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPanelListsArchiveAsFolder(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o644)
	os.WriteFile(filepath.Join(dir, "fyles-1.2.zip"), []byte("not really"), 0o644)
	zipPath := filepath.Join(dir, "sample.tar.gz.zip")
	writeTestZip(t, zipPath, "docs/read me.txt", "docs/notes", "top.go")

	p := NewFylesPanel(func(fyne.URI) {}, nil)
	p.SetDir(storage.NewFileURI(dir))

	var found *fileData
	for _, item := range p.items {
		if item.location.Path() == zipPath {
			found = item
		}
	}
	if found == nil {
		t.Fatal("archive not listed")
	}
	if found.name != "sample.tar.gz" || !found.dir || !archive.IsFile(found.location) {
		t.Errorf("archive listed as %+v", found)
	}
	if archive.Within(found.location) {
		t.Error("listed archives keep their file URI, so they can be renamed or deleted")
	}
	if found.inArchive() {
		t.Error("the archive file itself can still be renamed or deleted")
	}

	// binding an item to its widget must not trim the name any further
	item := &fileItem{parent: p}
	item.ExtendBaseWidget(item)
	for _, d := range p.items {
		item.setData(d)
		item.setData(d)
	}
	if got := names(p.items); !equal(got, []string{"(Parent)", "fyles-1.2", "notes", "sample.tar.gz"}) {
		t.Errorf("names after binding = %v", got)
	}

	p.SetDir(found.location)
	if got := names(p.items); !equal(got, []string{"(Parent)", "docs", "top"}) {
		t.Errorf("archive listing = %v", got)
	}
	if !p.items[1].inArchive() {
		t.Error("entries inside an archive are read-only")
	}
	if parent := p.items[0].location; parent.Path() != dir {
		t.Errorf("(Parent) of the archive = %v", parent)
	}
}

func TestPanelScrollRangeFollowsColumns(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	var list []fyne.URI
	for i := 0; i < 40; i++ {
		list = append(list, storage.NewFileURI(filepath.Join(dir, "file"+string(rune('a'+i%26))+".txt")))
	}

	p := NewFylesPanel(func(fyne.URI) {}, nil)
	p.SetListing(list) // measured before layout, when only one column fits
	w := test.NewWindow(p)
	defer w.Close()

	bottom := func(width float32) float32 {
		w.Resize(fyne.NewSize(width, 300))
		p.Resize(fyne.NewSize(width, 300))
		p.content.ScrollToBottom()
		return p.content.GetScrollOffset()
	}

	narrow := bottom(fileIconCellWidth + 10)
	wide := bottom(fileIconCellWidth*5 + 100)
	if p.content.ColumnCount() < 4 {
		t.Fatalf("expected several columns, got %d", p.content.ColumnCount())
	}
	if wide >= narrow/3 {
		t.Errorf("scroll range did not shrink with more columns: narrow %v, wide %v", narrow, wide)
	}
	if again := bottom(fileIconCellWidth + 10); again != narrow {
		t.Errorf("scroll range did not grow back: got %v, want %v", again, narrow)
	}
}

func TestPanel_Actions(t *testing.T) {
	test.NewTempApp(t)
	home := &iconURI{storage.NewFileURI(t.TempDir())}
	plain := &iconURI{storage.NewFileURI(t.TempDir())}

	p := NewFylesPanel(func(fyne.URI) {}, test.NewTempWindow(t, nil))
	p.Actions = func(u fyne.URI) []*fyne.MenuItem {
		if u != home {
			return nil
		}
		return []*fyne.MenuItem{fyne.NewMenuItem("Eject", nil)}
	}
	p.SetListing([]fyne.URI{home, plain})

	item := &fileItem{parent: p, data: p.items[0]}
	var labels []string
	for _, m := range item.buildMenu(home).Items {
		labels = append(labels, m.Label)
	}
	want := []string{"Open", "", "Eject"}
	if strings.Join(labels, "|") != strings.Join(want, "|") {
		t.Errorf("menu was %q, want %q", labels, want)
	}

	if other := (&fileItem{parent: p, data: p.items[1]}); len(other.actions()) != 0 {
		t.Error("an item without actions should keep no menu")
	}
}
