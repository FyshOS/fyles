package fyles

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/FyshOS/fyles/pkg/archive"
)

func rowValue(rows []infoRow, label string) string {
	for _, r := range rows {
		if r.label == label {
			return r.value
		}
	}
	return ""
}

func writeTestPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.White)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestFormatSize(t *testing.T) {
	for n, want := range map[int64]string{
		0:          "0 bytes",
		1:          "1 byte",
		999:        "999 bytes",
		1234:       "1.2 kB (1,234 bytes)",
		999999:     "1.0 MB (999,999 bytes)",
		1234567:    "1.2 MB (1,234,567 bytes)",
		5000000000: "5.0 GB (5,000,000,000 bytes)",
	} {
		if got := formatSize(n); got != want {
			t.Errorf("formatSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestTextExcerpt(t *testing.T) {
	if got, ok := textExcerpt([]byte("one\r\n\ttwo\n"), false); !ok || got != "one\n    two" {
		t.Errorf("whole text = %q, %v", got, ok)
	}
	if got, ok := textExcerpt([]byte("one\ntwo\npart\xe2\x82"), true); !ok || got != "one\ntwo\n…" {
		t.Errorf("cut text = %q, %v", got, ok)
	}
	if _, ok := textExcerpt([]byte("bin\x00ary"), false); ok {
		t.Error("binary content is not text")
	}
	if _, ok := textExcerpt([]byte("bad \xff utf8"), false); ok {
		t.Error("invalid utf8 is not text")
	}

	long := strings.Repeat("line\n", previewTextLines*2)
	got, ok := textExcerpt([]byte(long), false)
	if lines := strings.Split(got, "\n"); !ok || len(lines) != previewTextLines || lines[previewTextLines-1] != "…" {
		t.Errorf("long text gave %d lines, %v", len(lines), ok)
	}
}

func TestInfoForFilesAndFolders(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "a"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "sub", "b"), nil, 0o644)
	notes := filepath.Join(dir, "notes.txt")
	os.WriteFile(notes, []byte("hello\nworld\n"), 0o640)
	os.Symlink(notes, filepath.Join(dir, "link.txt"))
	os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0, 1, 2, 3}, 0o644)

	u := storage.NewFileURI(notes)
	info, err := statItem(u)
	if err != nil {
		t.Fatal(err)
	}
	rows := infoRows(u, info)
	if got := rowValue(rows, "Size"); got != "12 bytes" {
		t.Errorf("Size = %q", got)
	}
	if got := rowValue(rows, "Location"); got != dir {
		t.Errorf("Location = %q", got)
	}
	if got := rowValue(rows, "Permissions"); got != "-rw-r-----" {
		t.Errorf("Permissions = %q", got)
	}
	if rowValue(rows, "Modified") == "" || !strings.HasPrefix(rowValue(rows, "Kind"), "text/plain") {
		t.Errorf("rows = %v", rows)
	}
	if kind := previewKindFor(u, info); kind != previewText {
		t.Fatalf("preview kind = %v", kind)
	}
	obj, _ := loadPreview(u, previewText, info)
	label := obj.(*fyne.Container).Objects[1].(*container.Scroll).Content.(*widget.Label)
	if label.Text != "hello\nworld" {
		t.Errorf("preview text = %q", label.Text)
	}

	u = storage.NewFileURI(filepath.Join(dir, "link.txt"))
	info, _ = statItem(u)
	rows = infoRows(u, info)
	if rowValue(rows, "Link to") != notes || rowValue(rows, "Size") != "12 bytes" {
		t.Errorf("link rows = %v", rows)
	}

	u = storage.NewFileURI(filepath.Join(dir, "sub"))
	info, _ = statItem(u)
	rows = infoRows(u, info)
	if rowValue(rows, "Kind") != "Folder" || rowValue(rows, "Contains") != "2 items" || rowValue(rows, "Size") != "" {
		t.Errorf("folder rows = %v", rows)
	}
	if previewKindFor(u, info) != previewNone {
		t.Error("folders have no preview")
	}

	u = storage.NewFileURI(filepath.Join(dir, "blob.bin"))
	info, _ = statItem(u)
	if kind := previewKindFor(u, info); kind != previewNone {
		t.Errorf("binary preview kind = %v", kind)
	}

	if _, err := statItem(storage.NewFileURI(filepath.Join(dir, "missing"))); err == nil {
		t.Error("expected an error for a missing file")
	}
}

func TestInfoImagePreview(t *testing.T) {
	test.NewTempApp(t)
	path := filepath.Join(t.TempDir(), "wide.png")
	writeTestPNG(t, path, previewImageSize*2, 100)

	u := storage.NewFileURI(path)
	info, err := statItem(u)
	if err != nil {
		t.Fatal(err)
	}
	if kind := previewKindFor(u, info); kind != previewImage {
		t.Fatalf("preview kind = %v", kind)
	}
	obj, rows := loadPreview(u, previewImage, info)
	if got := rowValue(rows, "Dimensions"); got != "2048 × 100 pixels" {
		t.Errorf("Dimensions = %q", got)
	}
	img, ok := obj.(*canvas.Image)
	if !ok {
		t.Fatalf("preview is %T", obj)
	}
	if b := img.Image.Bounds(); b.Dx() != previewImageSize || b.Dy() != 50 {
		t.Errorf("preview scaled to %v", b)
	}

	// content that is not what its name claims
	os.WriteFile(path, []byte("not a png"), 0o644)
	info, _ = statItem(u)
	obj, _ = loadPreview(u, previewImage, info)
	if _, ok := obj.(*canvas.Image); ok {
		t.Error("expected a message in place of a broken image")
	}
}

func TestInfoInsideArchive(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "sample.zip")
	writeTestZip(t, zipPath, "docs/read me.txt", "docs/notes", "top.go")
	file := storage.NewFileURI(zipPath)

	info, err := statItem(file)
	if err != nil {
		t.Fatal(err)
	}
	rows := infoRows(file, info)
	if !strings.HasPrefix(rowValue(rows, "Kind"), "Archive") || rowValue(rows, "Size") == "" {
		t.Errorf("archive rows = %v", rows)
	}
	if rowValue(rows, "Contains") != "" {
		t.Error("an archive that was not opened should not be read to count its content")
	}
	if previewKindFor(file, info) != previewNone {
		t.Error("archives have no preview")
	}

	root := archive.Resolve(file)
	list, err := storage.List(root)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %v, %v", list, err)
	}
	info, _ = statItem(file)
	if got := rowValue(infoRows(file, info), "Contains"); got != "2 items" {
		t.Errorf("opened archive Contains = %q", got)
	}

	docs := list[0]
	info, err = statItem(docs)
	if err != nil {
		t.Fatal(err)
	}
	rows = infoRows(docs, info)
	if rowValue(rows, "Kind") != "Folder" || rowValue(rows, "Contains") != "2 items" || rowValue(rows, "Archive") != zipPath {
		t.Errorf("archive folder rows = %v", rows)
	}

	entries, _ := storage.List(docs)
	readme := entries[1]
	info, err = statItem(readme)
	if err != nil {
		t.Fatal(err)
	}
	rows = infoRows(readme, info)
	if rowValue(rows, "Size") != "27 bytes" || rowValue(rows, "Location") != zipPath+"/docs" {
		t.Errorf("archive entry rows = %v", rows)
	}
	if kind := previewKindFor(readme, info); kind != previewText {
		t.Fatalf("preview kind = %v", kind)
	}
	obj, _ := loadPreview(readme, previewText, info)
	label := obj.(*fyne.Container).Objects[1].(*container.Scroll).Content.(*widget.Label)
	if label.Text != "content of docs/read me.txt" {
		t.Errorf("preview text = %q", label.Text)
	}
}

func TestShowInfoFolder(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	w := test.NewWindow(widget.NewLabel(""))
	defer w.Close()
	w.Resize(fyne.NewSize(600, 500))

	ShowInfo(storage.NewFileURI(dir), w) // no preview, so nothing loads in the background
	if len(w.Canvas().Overlays().List()) != 1 {
		t.Fatal("expected the info dialog to be shown")
	}
}

func TestItemMenuHasGetInfo(t *testing.T) {
	test.NewTempApp(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o644)

	p := NewFylesPanel(func(fyne.URI) {}, nil)
	p.HideParent = true
	p.SetDir(storage.NewFileURI(dir))
	item := &fileItem{parent: p, data: p.items[0]}

	items := item.buildMenu(p.items[0].location).Items
	if last := items[len(items)-1]; last.Label != "Get Info" {
		t.Errorf("last menu item = %q", last.Label)
	}
}

func TestInfoImagePreview_HEIC(t *testing.T) {
	test.NewTempApp(t)
	path, err := filepath.Abs(filepath.Join("testdata", "photo.heic")) // 400x200
	if err != nil {
		t.Fatal(err)
	}

	u := storage.NewFileURI(path)
	info, err := statItem(u)
	if err != nil {
		t.Fatal(err)
	}
	if kind := previewKindFor(u, info); kind != previewImage {
		t.Fatalf("preview kind = %v", kind)
	}
	obj, rows := loadPreview(u, previewImage, info)
	if got := rowValue(rows, "Dimensions"); got != "400 × 200 pixels" {
		t.Errorf("Dimensions = %q", got)
	}
	img, ok := obj.(*canvas.Image)
	if !ok {
		t.Fatalf("preview is %T", obj)
	}
	if b := img.Image.Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Errorf("preview size is %v", b)
	}
}

type iconURI struct {
	fyne.URI
}

func (u *iconURI) Icon() fyne.Resource {
	return nil
}

func TestItemCustom(t *testing.T) {
	file := storage.NewFileURI("/tmp/notes.txt")

	if (&fileData{location: file}).custom() {
		t.Error("a plain file should keep its menu")
	}
	if !(&fileData{location: &iconURI{file}}).custom() {
		t.Error("an item bringing its own icon is not a file")
	}
	if (&fileData{location: &iconURI{file}, parent: true}).custom() {
		t.Error("the parent entry is a real folder whatever its icon")
	}
}
