package library

import (
	"flag"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
)

var scaleFiles = flag.Int("library-files", 1500, "songs in the library of TestBigTree")

// TestBigTree scans a tree of many albums. For numbers that mean something, run it without -race:
//
//	go test ./internal/library -run TestBigTree -library-files 20000 -v
func TestBigTree(t *testing.T) {
	b := newBench(t)
	b.add()
	content := audiotest.WAV(80)
	for i := range *scaleFiles {
		audiotest.File(t, filepath.Join(b.music, fmt.Sprintf("Artist %d/Album %d/%02d song.wav", i/120, i/12, i%12)), content)
	}
	timed := func(what string) model.ScanProgress {
		start := time.Now()
		p := b.scanNow()
		took := time.Since(start)
		t.Logf("%s: %v, %v per file", what, took.Round(time.Millisecond), (took / time.Duration(*scaleFiles)).Round(time.Microsecond))
		return p
	}
	if p := timed("first scan"); p.Added != *scaleFiles || p.Checked != *scaleFiles {
		t.Errorf("got %+v", p)
	}
	if p := timed("unchanged"); p.Added+p.Updated+p.Removed != 0 || p.Checked != *scaleFiles {
		t.Errorf("got %+v", p)
	}
	rename(t, filepath.Join(b.music, "Artist 0"), filepath.Join(b.music, "Renamed"))
	if p := timed("one artist renamed"); p.Updated != 120 || p.Added+p.Removed != 0 {
		t.Errorf("got %+v", p)
	}
}
