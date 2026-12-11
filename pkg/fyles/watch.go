package fyles

import (
	"os"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

var (
	// watchQuiet is how long a directory must be left alone before a change is
	// reported, so that a burst of activity leads to a single update.
	watchQuiet = 200 * time.Millisecond
	// watchMaxWait is the longest a change is held back while activity
	// continues, such as a large file being written.
	watchMaxWait = 2 * time.Second
	// watchPoll is how often a directory is checked where the system cannot
	// notify us of changes.
	watchPoll = 2 * time.Second
)

// newNotifier opens the file system notifications of this platform.
var newNotifier = fsnotify.NewWatcher

// startDirWatch is how a panel follows its directory.
var startDirWatch = watchDir

// dirWatch reports the changes made in a single directory until it is stopped.
type dirWatch struct {
	path string
	done chan struct{}

	quiet, maxWait, pollEvery time.Duration // the delays in use when it started
	once                      sync.Once
}

// WatchDir watches the directory at path, calling changed callback after its content
// was altered. A burst of activity is reported once. The returned function ends the watch.
//
// changed is called on another goroutine, so it can read the directory again
// but must use fyne.Do to update anything on screen. This is a helper only,
// a panel showing a directory through Panel.SetDir follows it without any help.
func WatchDir(path string, changed func()) (stop func()) {
	w := watchDir(path, func(*dirWatch) {
		changed()
	})
	return w.stop
}

// watchDir starts watching the directory at path, calling changed (on another
// goroutine) after its content was added to, removed, renamed or written.
//
// File system notifications are used where the platform has them (Linux,
// Android, BSDs, macOS and Windows). Anywhere else, or if the directory cannot
// be watched that way, its modification time is polled instead.
func watchDir(path string, changed func(*dirWatch)) *dirWatch {
	w := &dirWatch{path: path, done: make(chan struct{}),
		quiet: watchQuiet, maxWait: watchMaxWait, pollEvery: watchPoll}

	notify, err := newNotifier()
	if err == nil {
		if err = notify.Add(path); err != nil {
			notify.Close()
		}
	}
	if err != nil {
		go w.poll(changed)
	} else {
		go w.listen(notify, changed)
	}
	return w
}

// stop ends the watch. A change that was already noticed may still be reported.
func (w *dirWatch) stop() {
	w.once.Do(func() {
		close(w.done)
	})
}

func (w *dirWatch) listen(notify *fsnotify.Watcher, changed func(*dirWatch)) {
	defer notify.Close()

	var fire <-chan time.Time
	var first time.Time // when the oldest unreported change was seen
	schedule := func() {
		now := time.Now()
		if fire == nil {
			first = now
		}
		wait := w.quiet
		if left := first.Add(w.maxWait).Sub(now); left < wait {
			wait = left
		}
		fire = time.After(wait)
	}

	for {
		select {
		case <-w.done:
			return
		case ev, ok := <-notify.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod {
				continue // only attributes changed, nothing that we show
			}
			schedule()
		case _, ok := <-notify.Errors:
			if !ok {
				return
			}
			schedule() // most likely events were dropped, so look again
		case <-fire:
			fire = nil
			changed(w)
		}
	}
}

func (w *dirWatch) poll(changed func(*dirWatch)) {
	tick := time.NewTicker(w.pollEvery)
	defer tick.Stop()

	last := dirStamp(w.path)
	for {
		select {
		case <-w.done:
			return
		case <-tick.C:
			if now := dirStamp(w.path); !now.Equal(last) {
				last = now
				changed(w)
			}
		}
	}
}

// dirStamp is the time that the content of the directory at path last changed,
// or the zero time if it cannot be read.
func dirStamp(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}
