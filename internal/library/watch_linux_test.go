package library

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
)

// Only an administrator can mount, so the tests below usually run nowhere but in containers.

// mountDisk puts an empty disk at dir until the test ends.
func mountDisk(t *testing.T, dir string) {
	t.Helper()
	mount(t, "yamusi-test", dir, "tmpfs", 0, "size=4m")
}

// mountAgain makes the directory at from appear at dir too, until the test ends.
func mountAgain(t *testing.T, from, dir string) {
	t.Helper()
	mount(t, from, dir, "", syscall.MS_BIND, "")
}

func mount(t *testing.T, from, dir, kind string, flags uintptr, options string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount(from, dir, kind, flags, options); err != nil {
		t.Skipf("can't mount here: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Unmount(dir, syscall.MNT_DETACH) })
}

func unmount(t *testing.T, dir string) {
	t.Helper()
	waitFor(t, func() bool { return syscall.Unmount(dir, 0) == nil }, func() any { return "still in use" })
}

func TestUnmountedDisk(t *testing.T) {
	b := newBench(t)
	mountDisk(t, b.music)
	b.add()
	b.song("Album/one.wav", "One")
	b.start()
	b.eventually("One")

	unmount(t, b.music)
	b.eventually("One?")
	mountDisk(t, b.music)
	b.song("Album/one.wav", "One")
	b.eventually("One")
	waitFor(t, func() bool { return b.problem() == "" }, func() any { return b.problem() })
	audiotest.Song(t, filepath.Join(b.music, "Album/two.wav"), map[string]string{"TITLE": "Two"})
	b.eventually("One", "Two")
}

// The change is scanned after the disk is gone, but its directory wasn't deleted.
func TestDiskUnmountedRightAfterAChange(t *testing.T) {
	b := newBench(t)
	mountDisk(t, b.music)
	b.add()
	b.song("Album/one.wav", "One")
	var changes atomic.Int32
	b.onChanged = func() { changes.Add(1) }
	b.tick = time.Hour // Only the change may request a scan.
	b.quiet = 300 * time.Millisecond
	b.start()
	waitIdle(t, b, &changes)
	b.want("One")

	b.song("Album/two.wav", "Two")
	unmount(t, b.music)
	b.eventually("One?")
	if b.problem() == "" {
		t.Error("the folder counts as available")
	}
}

func TestDiskThatIsConnectedAfterTheStart(t *testing.T) {
	b := newBench(t)
	disk, elsewhere := b.music+"-disk", b.music+"-elsewhere"
	b.music = filepath.Join(disk, "Music")
	mountDisk(t, disk)
	b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	b.want("One")
	mountAgain(t, disk, elsewhere) // Keeps the content.
	unmount(t, disk)

	b.start()
	b.eventually("One?")
	mountAgain(t, elsewhere, disk)
	b.eventually("One")
	b.song("Album/two.wav", "Two")
	b.eventually("One", "Two")
}

// The system has a single watch for both folders, so one of them must not look lost forever.
func TestSameDirectoryTwice(t *testing.T) {
	b := newBench(t)
	b.song("Album/one.wav", "One")
	twin := b.music + "-twin"
	mountAgain(t, b.music, twin)
	b.add()
	if _, err := b.db.AddMusicFolder(t.Context(), twin, ""); err != nil {
		t.Fatal(err)
	}
	var scans, changes atomic.Int32
	b.onProgress = func(p model.ScanProgress) {
		if !p.Running {
			scans.Add(1)
		}
	}
	b.onChanged = func() { changes.Add(1) }
	b.start()
	waitIdle(t, b, &changes)
	b.want("One", "One")
	before := scans.Load()
	time.Sleep(10 * b.tick)
	if n := scans.Load() - before; n != 0 {
		t.Errorf("%d more scans while nothing changed", n)
	}
}
