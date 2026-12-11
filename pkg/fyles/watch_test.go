package fyles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"
	"github.com/fsnotify/fsnotify"
)

// fastWatch shortens the delays of watching for the length of a test.
func fastWatch(t *testing.T) {
	quiet, max, poll := watchQuiet, watchMaxWait, watchPoll
	watchQuiet, watchMaxWait, watchPoll = 20*time.Millisecond, 200*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() {
		watchQuiet, watchMaxWait, watchPoll = quiet, max, poll
	})
}

func expectChange(t *testing.T, changes <-chan *dirWatch, w *dirWatch, what string) {
	t.Helper()
	select {
	case got := <-changes:
		if got != w {
			t.Errorf("%s reported by another watch", what)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s was not reported", what)
	}
}

func expectQuiet(t *testing.T, changes <-chan *dirWatch, what string) {
	t.Helper()
	select {
	case <-changes:
		t.Errorf("%s was reported", what)
	case <-time.After(150 * time.Millisecond):
	}
}

func testWatchDir(t *testing.T, writes bool) {
	fastWatch(t)
	dir := t.TempDir()
	changes := make(chan *dirWatch, 16)
	w := watchDir(dir, func(w *dirWatch) { changes <- w })
	defer w.stop()

	expectQuiet(t, changes, "nothing happening")

	file := filepath.Join(dir, "new.txt")
	if err := os.WriteFile(file, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	expectChange(t, changes, w, "a new file")
	expectQuiet(t, changes, "a single change, twice")

	if writes {
		if err := os.WriteFile(file, []byte("hello again"), 0o644); err != nil {
			t.Fatal(err)
		}
		expectChange(t, changes, w, "a write")
	}

	if err := os.Rename(file, filepath.Join(dir, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	expectChange(t, changes, w, "a rename")

	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	expectChange(t, changes, w, "a new folder")

	if err := os.Remove(filepath.Join(dir, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	expectChange(t, changes, w, "a removal")

	w.stop()
	w.stop() // harmless to repeat
	time.Sleep(50 * time.Millisecond)
	for len(changes) > 0 {
		<-changes // anything noticed before the stop
	}
	os.WriteFile(filepath.Join(dir, "late.txt"), nil, 0o644)
	expectQuiet(t, changes, "a change after stopping")
}

func TestWatchDir(t *testing.T) {
	testWatchDir(t, true)
}

func TestWatchDir_Polling(t *testing.T) {
	orig := newNotifier
	newNotifier = func() (*fsnotify.Watcher, error) {
		return nil, errors.New("not on this platform")
	}
	defer func() { newNotifier = orig }()

	testWatchDir(t, false) // only the listing is polled
}

func TestWatchDir_Busy(t *testing.T) {
	fastWatch(t)
	dir := t.TempDir()
	changes := make(chan *dirWatch, 16)
	w := watchDir(dir, func(w *dirWatch) { changes <- w })
	defer w.stop()

	// constant activity must still be reported, without waiting for it to end
	stop := time.After(time.Second)
	reported := 0
	for i := 0; ; i++ {
		os.WriteFile(filepath.Join(dir, "busy.txt"), []byte{byte(i)}, 0o644)
		select {
		case <-changes:
			reported++
		case <-stop:
			if reported == 0 {
				t.Error("nothing reported while the directory was busy")
			}
			if reported > 10 {
				t.Errorf("%d reports in a second, they should be batched", reported)
			}
			return
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestPanelFollowsDir(t *testing.T) {
	// Stand in for the watcher, which would report on its own goroutine.
	var started []*dirWatch
	orig := startDirWatch
	startDirWatch = func(path string, _ func(*dirWatch)) *dirWatch {
		w := &dirWatch{path: path, done: make(chan struct{})}
		started = append(started, w)
		return w
	}
	defer func() { startDirWatch = orig }()
	stopped := func(w *dirWatch) bool {
		select {
		case <-w.done:
			return true
		default:
			return false
		}
	}

	test.NewTempApp(t)
	dir := t.TempDir()
	other := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o644)

	p := NewFylesPanel(func(fyne.URI) {}, nil)
	p.HideParent = true
	p.SetDir(storage.NewFileURI(dir))
	if len(started) != 0 {
		t.Fatal("a panel that is not shown should not watch")
	}

	w := test.NewWindow(p)
	defer w.Close()
	w.Resize(fyne.NewSize(400, 300))
	if len(started) != 1 || p.watch != started[0] || p.watch.path != dir {
		t.Fatalf("showing the panel started %d watches", len(started))
	}

	os.WriteFile(filepath.Join(dir, "added.txt"), []byte("hi"), 0o644)
	p.dirChanged(p.watch)
	if got := names(p.items); !equal(got, []string{"added", "notes"}) {
		t.Errorf("after adding, items = %v", got)
	}
	os.Remove(filepath.Join(dir, "notes.txt"))
	p.dirChanged(p.watch)
	if got := names(p.items); !equal(got, []string{"added"}) {
		t.Errorf("after removing, items = %v", got)
	}

	p.SetDir(storage.NewFileURI(dir)) // as after a rename, keeps the same watch
	if len(started) != 1 || stopped(started[0]) {
		t.Error("showing the same directory again should keep watching it")
	}

	p.SetDir(storage.NewFileURI(other))
	if len(started) != 2 || !stopped(started[0]) || p.watch != started[1] || p.watch.path != other {
		t.Fatal("changing directory should move the watch")
	}
	os.WriteFile(filepath.Join(other, "elsewhere.txt"), nil, 0o644)
	p.dirChanged(started[0]) // a late report about the old directory
	if len(p.items) != 0 {
		t.Errorf("a stopped watch updated the panel: %v", names(p.items))
	}
	p.dirChanged(p.watch)
	if got := names(p.items); !equal(got, []string{"elsewhere"}) {
		t.Errorf("in the new directory, items = %v", got)
	}

	// no longer shown, such as its window closing
	p.renderer.Destroy()
	if p.watch != nil || !stopped(started[1]) {
		t.Error("the watch should stop with the renderer")
	}
	os.WriteFile(filepath.Join(other, "missed.txt"), nil, 0o644)
	p.CreateRenderer()
	if len(started) != 3 || p.watch != started[2] {
		t.Fatal("showing the panel again should resume watching")
	}
	if got := names(p.items); !equal(got, []string{"elsewhere", "missed"}) {
		t.Errorf("changes while hidden were not picked up: %v", got)
	}

	p.SetListing([]fyne.URI{storage.NewFileURI(filepath.Join(dir, "added.txt"))})
	if p.watch != nil || !stopped(started[2]) {
		t.Error("a custom listing has no directory to watch")
	}
}

func TestWatchDir_Exported(t *testing.T) {
	fastWatch(t)
	dir := t.TempDir()
	changes := make(chan struct{}, 16)
	stop := WatchDir(dir, func() { changes <- struct{}{} })

	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changes:
	case <-time.After(2 * time.Second):
		t.Fatal("adding a file was not reported")
	}

	stop()
	time.Sleep(100 * time.Millisecond) // let anything already noticed drain
	for len(changes) > 0 {
		<-changes
	}
	if err := os.WriteFile(filepath.Join(dir, "later.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changes:
		t.Fatal("a change was reported after stopping")
	case <-time.After(300 * time.Millisecond):
	}
}
