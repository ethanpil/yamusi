package announce

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// lab has everything but real zones.
type lab struct {
	*Service
	t       *testing.T
	changes int

	mu       sync.Mutex
	now      time.Time
	zones    []model.Zone
	conflict error
	failure  error
	plays    []player.InterruptRequest
	notices  []string
}

func newLab(t *testing.T) *lab {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("FFmpeg isn't installed")
	}
	l := &lab{t: t, now: time.Now(), zones: []model.Zone{
		{ID: "a.main", AnnounceVolume: 40, MaxVolume: 100}, {ID: "b.main", AnnounceVolume: 50, MaxVolume: 30},
		{ID: "c.main", AnnounceVolume: 40, MaxVolume: 100, DoNotDisturb: true},
	}}
	clock := func() time.Time {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.now
	}
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, store.FileName), store.WithClock(clock))
	must(t, err)
	t.Cleanup(func() { _ = db.Close() })
	l.Service = New(t.Context(), Options{
		Store: db, Player: l, House: l, Media: l, DataDir: dir, FFmpeg: "ffmpeg", Log: slog.New(slog.DiscardHandler),
		OnChange: func() { l.changes++ },
	})
	l.Service.now = clock
	return l
}

func (l *lab) Interrupt(_ context.Context, req player.InterruptRequest) (*player.Outcome, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.failure != nil {
		return nil, l.failure
	}
	l.plays = append(l.plays, req)
	return &player.Outcome{StreamID: "s" + strconv.Itoa(len(l.plays))}, nil
}

func (l *lab) Notify(_, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notices = append(l.notices, text)
}

func (l *lab) Receivers() []model.Receiver {
	l.mu.Lock()
	defer l.mu.Unlock()
	return []model.Receiver{{ID: "a", Host: "192.0.2.1", Zones: l.zones}}
}

func (l *lab) Zone(id string) (model.Zone, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, z := range l.zones {
		if z.ID == id {
			return z, nil
		}
	}
	return model.Zone{}, store.ErrNotFound
}

func (l *lab) CheckConnect(house.ConnectRequest) error { return l.conflict }

func (l *lab) Clip(context.Context, media.ClipRequest) (media.Item, error) { return media.Item{}, nil }
func (l *lab) Prepare(context.Context, media.Item) error                   { return nil }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// sound makes a recording. Its filter describes a sound for FFmpeg.
func sound(t *testing.T, name, filter string, args ...string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	all := append([]string{"-loglevel", "error", "-f", "lavfi", "-i", filter}, args...)
	if out, err := exec.CommandContext(t.Context(), "ffmpeg", append(all, path)...).CombinedOutput(); err != nil { //nolint:forbidigo // A test.
		t.Fatalf("%v: %s", err, out)
	}
	content, err := os.ReadFile(path)
	must(t, err)
	return content
}

func (l *lab) add(name string, audio []byte) model.Announcement {
	l.t.Helper()
	a, err := l.Add(l.t.Context(), name, bytes.NewReader(audio))
	must(l.t, err)
	return a
}

func (l *lab) files() []string {
	l.t.Helper()
	list, err := os.ReadDir(l.dir)
	must(l.t, err)
	var names []string
	for _, f := range list {
		names = append(names, f.Name())
	}
	return names
}

func TestAddEveryFormat(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	const tone = "sine=f=440:r=48000:d=4"
	for name, args := range map[string][]string{
		// Browsers send WebM to a pipe, so it says no length.
		"chrome.webm":  {"-c:a", "libopus", "-live", "1"},
		"firefox.ogg":  {"-c:a", "libopus"},
		"safari.mp4":   {"-c:a", "aac", "-movflags", "frag_keyframe+empty_moov"},
		"file.mp3":     nil,
		"file.wav":     {"-ar", "8000"},
		"file.flac":    nil,
		"file.m4a":     nil,
		"quiet.wav":    {"-af", "volume=-24dB"},
		"loud.wav":     {"-af", "volume=15dB"},
		"surround.wav": {"-ac", "6"},
	} {
		a := l.add(name, sound(t, name, tone, args...))
		if math.Abs(a.Duration-4) > 0.1 {
			t.Errorf("%s: %v seconds", name, a.Duration)
		}
		stored, err := l.Store.Announcement(t.Context(), a.ID)
		must(t, err)
		change, err := l.gain(t.Context(), filepath.Join(l.dir, stored.File))
		if err != nil || math.Abs(change) > 1.5 {
			t.Errorf("%s: %v dB from the target, %v", name, change, err)
		}
	}
	if len(l.files()) != 10 {
		t.Errorf("files %v", l.files())
	}
}

// With 24 bits, 10 minutes of noise would be larger than a backup may have.
func TestStoresSixteenBits(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	one, err := l.Store.Announcement(t.Context(), l.add("Dinner", sound(t, "a.wav", "sine=d=1", "-c:a", "pcm_s24le")).ID)
	must(t, err)
	head, err := os.ReadFile(filepath.Join(l.dir, one.File))
	must(t, err)
	if bits := (head[20]&1<<4 | head[21]>>4) + 1; bits != 16 {
		t.Errorf("%d bits", bits)
	}
}

func TestAddRefuses(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	secret := filepath.Join(l.dir, "..", "secret.wav")
	must(t, os.WriteFile(secret, sound(t, "a.wav", "sine=d=1"), 0o600))
	for name, test := range map[string]struct {
		audio []byte
		want  error
	}{
		"empty":    {nil, errUnreadable},
		"text":     {[]byte("this is no music"), errUnreadable},
		"playlist": {[]byte("#EXTM3U\n#EXTINF:1,\nfile:" + secret + "\n"), errUnreadable},
		"concat":   {[]byte("ffconcat version 1.0\nfile '" + secret + "'\n"), errUnreadable},
		"picture":  {sound(t, "a.png", "color=d=1", "-frames:v", "1"), errUnreadable},
		"silence":  {sound(t, "a.wav", "anullsrc=d=2"), errSilent},
		"long":     {sound(t, "a.flac", "sine=d=610:r=8000"), errTooLong},
	} {
		if _, err := l.Add(t.Context(), "x", bytes.NewReader(test.audio)); !errors.Is(err, store.ErrInvalid) || err.Error() != test.want.Error() {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := l.Add(t.Context(), "", io.MultiReader(strings.NewReader("RIFF"), broken{})); !errors.Is(err, ErrCutOff) || errors.Is(err, store.ErrInvalid) {
		t.Errorf("cut off: %v", err)
	}
	if _, err := l.convert(t.Context(), strings.NewReader("12345"), 4, true); !errors.Is(err, errTooBig) {
		t.Errorf("too big: %v", err)
	}
	if left := l.files(); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestSaveAndTidy(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	audio := sound(t, "a.wav", "sine=d=1")
	draft, kept := l.add("", audio), l.add("", audio)
	if draft.Saved || l.changes != 0 {
		t.Errorf("draft %+v, %d changes", draft, l.changes)
	}
	kept, err := l.Rename(t.Context(), kept.ID, "Dinner")
	must(t, err)
	busy := l.add("", audio)
	l.use(busy.ID, 1)
	list, err := l.List(t.Context())
	must(t, err)
	if len(list) != 1 || list[0] != kept || !kept.Saved || l.changes != 1 {
		t.Errorf("list %+v, %d changes", list, l.changes)
	}
	must(t, os.WriteFile(filepath.Join(l.dir, "upload-1"), nil, 0o600))
	l.mu.Lock()
	l.now = l.now.Add(keepUnsaved + time.Minute)
	l.mu.Unlock()
	l.tidy(t.Context())
	l.tidyFiles(t.Context())
	if _, err := l.Get(t.Context(), draft.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the draft: %v", err)
	}
	if n := len(l.files()); n != 2 {
		t.Errorf("files %v", l.files())
	}
	file, _, err := l.Open(t.Context(), kept.ID)
	must(t, err)
	must(t, file.Close())
	must(t, l.Delete(t.Context(), kept.ID))
	if n := len(l.files()); n != 1 {
		t.Errorf("files %v", l.files())
	}
}

func TestPlay(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a := l.add("Dinner", sound(t, "a.wav", "sine=d=1"))
	result, err := l.Play(t.Context(), Request{ID: a.ID, ZoneIDs: []string{"a.main", "b.main", "c.main", "a.main"}})
	must(t, err)
	first := l.plays[0]
	if result.StreamID != "s1" || result.Queued || !slices.Equal(result.Skipped, []string{"c.main"}) ||
		!slices.Equal(first.ZoneIDs, []string{"a.main", "b.main"}) || !slices.Equal(first.Avoid, []string{"c.main"}) {
		t.Errorf("result %+v, request %+v", result, first)
	}
	if first.Volume("a.main") != 40 || first.Volume("b.main") != 30 || first.Live.Duration != time.Second+leadIn || first.Live.Now.Title != "Dinner" {
		t.Errorf("volumes %d and %d, %+v", first.Volume("a.main"), first.Volume("b.main"), first.Live)
	}

	// The next ones wait for it, in their order, and one that is deleted meanwhile never plays.
	volume := 90
	for _, req := range []Request{
		{ID: a.ID, ZoneIDs: []string{"a.main"}, Volume: &volume}, {ID: l.add("", sound(t, "a.wav", "sine=d=1")).ID, ZoneIDs: []string{"a.main"}},
	} {
		if result, err = l.Play(t.Context(), req); err != nil || !result.Queued {
			t.Fatalf("result %+v, %v", result, err)
		}
		time.Sleep(20 * time.Millisecond) // They ask at least this long after each other.
	}
	l.conflict = &model.Conflict{Kind: model.ConflictShared}
	if _, err := l.Play(t.Context(), Request{ID: a.ID, ZoneIDs: []string{"a.main"}}); !errors.Is(err, l.conflict) {
		t.Errorf("no question: %v", err)
	}
	must(t, l.Delete(t.Context(), a.ID))
	first.Done(nil)
	l.eventually("the last one plays", func() bool { return len(l.plays) == 2 })
	if l.plays[1].Item.ID == a.ID {
		t.Error("a deleted announcement plays")
	}
	l.plays[1].Done(player.ErrNotHeard)
	if len(l.notices) != 1 || l.notices[0] != "Announcement didn't play to the end. Try it again." {
		t.Errorf("notices %q", l.notices)
	}
	if len(l.used) != 0 || len(l.turn) != 0 || l.waiting != 0 {
		t.Errorf("still busy: %v, %d, %d", l.used, len(l.turn), l.waiting)
	}
}

// Do not disturb also counts if it is turned on while an announcement waits.
func TestUndisturbedLater(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a := l.add("Dinner", sound(t, "a.wav", "sine=d=1"))
	for _, zones := range [][]string{{"a.main"}, {"a.main"}, {"a.main", "b.main"}} {
		_, err := l.Play(t.Context(), Request{ID: a.ID, ZoneIDs: zones})
		must(t, err)
		time.Sleep(20 * time.Millisecond) // They ask at least this long after each other.
	}
	l.mu.Lock()
	l.zones = slices.Clone(l.zones)
	l.zones[0].DoNotDisturb = true
	l.mu.Unlock()
	l.plays[0].Done(nil)
	l.eventually("the last one plays", func() bool { return len(l.plays) == 2 })
	if !slices.Equal(l.plays[1].ZoneIDs, []string{"b.main"}) || len(l.notices) > 0 {
		t.Errorf("zones %v, notices %q", l.plays[1].ZoneIDs, l.notices)
	}
}

func TestPlayRefuses(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a := l.add("Dinner", sound(t, "a.wav", "sine=d=1"))
	if _, err := l.Play(t.Context(), Request{ID: a.ID, ZoneIDs: []string{"c.main"}}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("disturbed: %v", err)
	}
	if _, err := l.Play(t.Context(), Request{ID: "x", ZoneIDs: []string{"a.main"}}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := l.Announce(t.Context(), a.ID, []string{"x"}, ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown zone: %v", err)
	}
	l.failure = &model.Conflict{Kind: model.ConflictShared}
	if _, err := l.Announce(t.Context(), a.ID, []string{"a.main"}, ""); !errors.Is(err, l.failure) {
		t.Errorf("no question: %v", err)
	}
	l.failure = nil
	if out, err := l.Announce(t.Context(), a.ID, []string{"a.main"}, house.ResolveAuto); err != nil || out.StreamID != "s1" {
		t.Errorf("the turn wasn't passed on: %+v, %v", out, err)
	}
}

func (l *lab) eventually(what string, ok func() bool) {
	l.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		l.mu.Lock()
		done := ok()
		l.mu.Unlock()
		if done {
			return
		}
	}
	l.t.Fatalf("still waiting until %s", what)
}

func TestRunEnds(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a := l.add("Dinner", sound(t, "a.wav", "sine=d=1"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.Run(ctx)
	}()
	for range 2 {
		_, err := l.Play(t.Context(), Request{ID: a.ID, ZoneIDs: []string{"a.main"}})
		must(t, err)
	}
	cancel()
	<-done
	if len(l.plays) != 1 || len(l.notices) != 0 {
		t.Errorf("%d plays, notices %q", len(l.plays), l.notices)
	}
	if _, err := l.Play(t.Context(), Request{ID: a.ID, ZoneIDs: []string{"a.main"}}); err == nil {
		t.Error("another one waits forever")
	}
}
