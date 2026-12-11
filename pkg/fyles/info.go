package fyles

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"golang.org/x/image/draw"

	"github.com/FyshOS/fancyfs"
	"github.com/FyshOS/fyles/pkg/archive"
)

const (
	infoWidth         = 420
	previewHeight     = 180
	previewImageSize  = 1024      // longest side an image preview is scaled down to
	previewMaxImage   = 64 << 20  // bytes, larger images are not read
	previewMaxPixels  = 100000000 // larger images are not worth the memory to decode
	previewTextBytes  = 4096
	previewTextLines  = 10 // limit text preview lines
	infoTimeFormat    = "2 Jan 2006, 15:04"
	noPreviewMessage  = "No preview available"
	dimensionsLabel   = "Dimensions"
	unknownItemsCount = -1
)

type previewKind int

const (
	previewNone previewKind = iota
	previewImage
	previewText
)

// itemInfo is what could be found out about a file or folder.
type itemInfo struct {
	dir      bool // a folder, on disk or inside an archive
	archive  bool // an archive file, which opens like a folder
	regular  bool // a file with content that can be read
	size     int64
	mode     fs.FileMode
	modified time.Time
	items    int    // number of items inside, unknownItemsCount if not known
	link     string // where a symbolic link points
	mime     string
}

type infoRow struct {
	label, value string
}

// ShowInfo shows a dialog over win describing the file or folder at u,
// with a preview of its content when that can be shown.
func ShowInfo(u fyne.URI, win fyne.Window) {
	if archive.Within(u) && !archive.IsEntry(u) {
		u = storage.NewFileURI(u.Path()) // the archive file itself
	}

	info, err := statItem(u)
	if err != nil {
		fyne.LogError("Failed to read info for "+u.Path(), err)
		dialog.ShowError(errors.New("could not read info for "+u.Name()), win)
		return
	}

	rows := container.New(layout.NewFormLayout())
	for _, r := range infoRows(u, info) {
		addInfoRow(rows, r)
	}
	content := container.NewVBox(container.NewBorder(nil, nil, infoIcon(u), nil, rows))

	// everything that loading the preview will fill in is laid out now, so
	// that the dialog does not change size under the pointer
	kind := previewKindFor(u, info)
	pending := map[string]*widget.Label{}
	var area *fyne.Container
	if kind != previewNone {
		if kind == previewImage && !isSVG(u) {
			pending[dimensionsLabel] = addInfoRow(rows, infoRow{dimensionsLabel, "…"})
		}

		activity := widget.NewActivity()
		activity.Start()
		space := canvas.NewRectangle(color.Transparent)
		space.SetMinSize(fyne.NewSize(0, previewHeightFor(kind)))
		area = container.NewStack(space, container.NewCenter(activity))
		content.Add(area)
	}

	// the details can be taller than a small window, so they scroll
	scroll := container.NewVScroll(content)
	d := dialog.NewCustom("File Info: "+u.Name(), "Close", scroll, win)
	d.Resize(infoDialogSize(d, scroll, win))
	d.Show()

	if area == nil {
		return
	}
	go func() { // content inside a compressed archive can take a while to reach
		preview, extra := loadPreview(u, kind, info)
		fyne.Do(func() {
			for name, value := range pending {
				text := "Unknown"
				for _, r := range extra {
					if r.label == name {
						text = r.value
					}
				}
				value.SetText(text)
			}
			area.Objects = area.Objects[:1]
			area.Add(preview)
		})
	}()
}

// infoDialogSize is the size at which d shows all of the content of scroll,
// or as much of it as fits in win.
func infoDialogSize(d dialog.Dialog, scroll *container.Scroll, win fyne.Window) fyne.Size {
	scroll.Content.Resize(fyne.NewSize(infoWidth, scroll.Content.MinSize().Height)) // wraps the text to measure it
	chrome := d.MinSize().Subtract(scroll.MinSize())
	want := fyne.NewSize(infoWidth, scroll.Content.MinSize().Height).Add(chrome)

	if c := win.Canvas(); c != nil {
		if max := c.Size(); max.Width > 0 && max.Height > 0 {
			want = want.Min(max)
		}
	}
	return want
}

func isSVG(u fyne.URI) bool {
	return strings.EqualFold(u.Extension(), ".svg")
}

// infoIcon is the icon of u, held at the top beside the details.
func infoIcon(u fyne.URI) fyne.CanvasObject {
	if archive.IsFile(u) {
		u = archive.Resolve(u)
	}
	icon := fancyfs.NewFileIcon(u)
	return container.NewVBox(container.NewGridWrap(fyne.NewSize(fileIconSize, fileIconSize), icon))
}

// previewHeightFor is the space to set aside for a preview. Text is given
// room for all the lines it may show, as it does not scroll vertically.
func previewHeightFor(kind previewKind) float32 {
	if kind != previewText {
		return previewHeight
	}
	lines := strings.Repeat("\n", previewTextLines-1)
	label := widget.NewLabelWithStyle(lines, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	return label.MinSize().Height + theme.ScrollBarSize()
}

func addInfoRow(rows *fyne.Container, r infoRow) *widget.Label {
	label := widget.NewLabelWithStyle(r.label, fyne.TextAlignTrailing, fyne.TextStyle{Bold: true})
	value := widget.NewLabel(r.value)
	value.Wrapping = fyne.TextWrapBreak // paths can be long
	value.Selectable = true
	rows.Add(label)
	rows.Add(value)
	return value
}

// statItem gathers the details of u without reading its content.
func statItem(u fyne.URI) (itemInfo, error) {
	info := itemInfo{items: unknownItemsCount}

	switch {
	case archive.IsEntry(u):
		st, err := archive.Stat(u)
		if err != nil {
			return info, err
		}
		info.dir = st.Dir
		info.regular = !st.Dir
		info.size = st.Size
		info.mode = st.Mode
		info.modified = st.Modified
		if st.Dir {
			info.items = st.Items
		}
	case u.Scheme() == "file":
		st, err := os.Lstat(u.Path())
		if err != nil {
			return info, err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			info.link, _ = os.Readlink(u.Path())
			if target, err := os.Stat(u.Path()); err == nil {
				st = target // describe what a broken link points at only if we can
			}
		}
		info.dir = st.IsDir()
		info.regular = st.Mode().IsRegular()
		info.size = st.Size()
		info.mode = st.Mode()
		info.modified = st.ModTime()

		if info.dir {
			if list, err := os.ReadDir(u.Path()); err == nil {
				info.items = len(list)
			}
		} else if archive.IsFile(u) {
			info.archive = true
			// counting the content means reading the archive, so only if that was done
			if inside := archive.Resolve(u); archive.Prepared(inside) {
				if st, err := archive.Stat(inside); err == nil {
					info.items = st.Items
				}
			}
		}
	default:
		info.dir, _ = storage.CanList(u)
		info.regular = !info.dir
	}

	if !info.dir {
		mime, err := mimeForURI(u)
		if err != nil || mime == "" {
			mime = u.MimeType() // from the name alone
		}
		info.mime = mime
	}
	return info, nil
}

// infoRows lists the details to show for u, in display order.
func infoRows(u fyne.URI, info itemInfo) []infoRow {
	kind := info.mime
	switch {
	case info.dir:
		kind = "Folder"
	case info.archive && kind != "":
		kind = "Archive (" + kind + ")"
	case info.archive:
		kind = "Archive"
	case kind == "":
		kind = "Unknown"
	}
	rows := []infoRow{{"Kind", kind}}

	if info.link != "" {
		rows = append(rows, infoRow{"Link to", info.link})
	}
	rows = append(rows, infoRow{"Location", filepath.Dir(u.Path())})
	if archive.IsEntry(u) {
		if path, ok := archivePathFor(u); ok {
			rows = append(rows, infoRow{"Archive", path})
		}
	}

	if !info.dir && (info.regular || info.size > 0) {
		rows = append(rows, infoRow{"Size", formatSize(info.size)})
	}
	if info.items != unknownItemsCount {
		rows = append(rows, infoRow{"Contains", formatItems(info.items)})
	}
	if !info.modified.IsZero() {
		rows = append(rows, infoRow{"Modified", info.modified.Local().Format(infoTimeFormat)})
	}
	if info.mode != 0 {
		rows = append(rows, infoRow{"Permissions", info.mode.String()})
	}
	return rows
}

// archivePathFor returns the path of the archive file that holds the entry u.
func archivePathFor(u fyne.URI) (string, bool) {
	for p := u; p != nil && archive.Within(p); {
		if !archive.IsEntry(p) {
			return p.Path(), true
		}
		parent, err := storage.Parent(p)
		if err != nil {
			break
		}
		p = parent
	}
	return "", false
}

func formatItems(n int) string {
	if n == 1 {
		return "1 item"
	}
	return groupDigits(int64(n)) + " items"
}

// formatSize describes a byte count like "1.2 MB (1,234,567 bytes)".
func formatSize(n int64) string {
	if n == 1 {
		return "1 byte"
	}
	bytes := groupDigits(n) + " bytes"
	if n < 1000 {
		return bytes
	}

	units := []string{"kB", "MB", "GB", "TB", "PB", "EB"}
	v := float64(n) / 1000
	unit := 0
	for v >= 999.95 && unit < len(units)-1 {
		v /= 1000
		unit++
	}
	return fmt.Sprintf("%.1f %s (%s)", v, units[unit], bytes)
}

func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// previewKindFor chooses how the content of u could be shown, going by its
// type only so that nothing has to be read to lay out the dialog.
func previewKindFor(u fyne.URI, info itemInfo) previewKind {
	if info.dir || info.archive || !info.regular || info.size == 0 {
		return previewNone
	}

	switch strings.ToLower(u.Extension()) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif", ".svg":
		return previewImage
	}

	mime := info.mime
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = mime[:i]
	}
	if strings.HasPrefix(mime, "text/") || strings.HasSuffix(mime, "+xml") || strings.HasSuffix(mime, "+json") {
		return previewText
	}
	switch mime {
	case "application/json", "application/xml", "application/javascript", "application/toml",
		"application/yaml", "application/x-yaml", "application/x-shellscript", "application/x-desktop",
		"application/x-php", "application/x-perl", "application/x-ruby", "application/sql":
		return previewText
	}
	return previewNone
}

// loadPreview reads the content of u and returns what to show for it, along
// with any details that reading it uncovered. It blocks, so call it off the
// UI thread.
func loadPreview(u fyne.URI, kind previewKind, info itemInfo) (fyne.CanvasObject, []infoRow) {
	var obj fyne.CanvasObject
	var rows []infoRow
	var err error
	switch kind {
	case previewImage:
		obj, rows, err = loadImagePreview(u, info)
	case previewText:
		obj, err = loadTextPreview(u)
	default:
		err = errors.New("content has no preview")
	}
	if err != nil {
		fyne.LogError("Could not preview "+u.Path(), err)
		msg := widget.NewLabel(noPreviewMessage)
		msg.Importance = widget.LowImportance
		return container.NewCenter(msg), nil
	}
	return obj, rows
}

func loadImagePreview(u fyne.URI, info itemInfo) (fyne.CanvasObject, []infoRow, error) {
	if info.size > previewMaxImage {
		return nil, nil, errors.New("image is too large to preview")
	}
	r, err := storage.Reader(u)
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, previewMaxImage+1))
	r.Close()
	if err != nil {
		return nil, nil, err
	}
	if len(data) > previewMaxImage {
		return nil, nil, errors.New("image is too large to preview")
	}

	if isSVG(u) {
		img := canvas.NewImageFromResource(fyne.NewStaticResource(u.Name(), data))
		img.FillMode = canvas.ImageFillContain
		return img, nil, nil
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}
	rows := []infoRow{{dimensionsLabel, fmt.Sprintf("%d × %d pixels", cfg.Width, cfg.Height)}}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > previewMaxPixels {
		return nil, rows, errors.New("image is too large to preview")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, rows, err
	}

	img := canvas.NewImageFromImage(scaleToFit(src, previewImageSize))
	img.FillMode = canvas.ImageFillContain
	return img, rows, nil
}

// scaleToFit shrinks img so that neither side is longer than max.
func scaleToFit(img image.Image, max int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return img
	}
	if w >= h {
		w, h = max, h*max/w
	} else {
		w, h = w*max/h, max
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

func loadTextPreview(u fyne.URI) (fyne.CanvasObject, error) {
	r, err := storage.Reader(u)
	if err != nil {
		return nil, err
	}
	buf := make([]byte, previewTextBytes)
	n, err := io.ReadFull(r, buf)
	r.Close()
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}

	text, ok := textExcerpt(buf[:n], n == len(buf))
	if !ok {
		return nil, errors.New("content is not text")
	}

	label := widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	bg.CornerRadius = theme.InputRadiusSize()
	return container.NewStack(bg, container.NewHScroll(label)), nil // the lines were limited to fit
}

// textExcerpt returns the start of some text content for display, cut is
// whether data stops before the end of the content. It reports false if the
// data does not look like text.
func textExcerpt(data []byte, cut bool) (string, bool) {
	if cut { // the cut may have landed inside a character
		for i := 0; i < utf8.UTFMax && len(data) > 0 && !utf8.Valid(data); i++ {
			data = data[:len(data)-1]
		}
	}
	if len(data) == 0 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", false
	}

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if cut && len(lines) > 1 {
		lines = lines[:len(lines)-1] // the last line is likely incomplete
	}
	for len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > previewTextLines {
		cut = true
	}
	if cut {
		if len(lines) >= previewTextLines {
			lines = lines[:previewTextLines-1] // leave a line to show there is more
		}
		lines = append(lines, "…")
	}
	text := strings.Join(lines, "\n")
	return strings.ReplaceAll(text, "\t", "    "), true
}
