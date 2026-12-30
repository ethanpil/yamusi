package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAnnouncements(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	dinner, err := s.AddAnnouncement(ctx, Announcement{Name: "dinner", File: "a.flac", Duration: 1500 * time.Millisecond})
	must(t, err)
	draft, err := s.AddAnnouncement(ctx, Announcement{File: "b.flac", Duration: time.Second})
	must(t, err)
	if got, err := s.Announcement(ctx, dinner.ID); err != nil || got.Name != "dinner" || got.File != "a.flac" || got.Duration != 1500*time.Millisecond {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, name := range []string{"", "  ", strings.Repeat("x", 101)} {
		if err := s.RenameAnnouncement(ctx, dinner.ID, name); !errors.Is(err, ErrInvalid) {
			t.Errorf("renamed to %q: %v", name, err)
		}
	}
	must(t, s.RenameAnnouncement(ctx, draft.ID, " Bedtime "))
	if deleted, err := s.DeleteUnsavedAnnouncement(ctx, draft.ID); err != nil || deleted {
		t.Errorf("deleted a saved one: %v, %v", deleted, err)
	}
	list, err := s.Announcements(ctx)
	must(t, err)
	if len(list) != 2 || list[0].Name != "Bedtime" || list[1].Name != "dinner" {
		t.Errorf("list %+v", list)
	}
	if err := s.Replace(ctx, func(tx *Tx) error {
		return s.ReplaceAnnouncements(ctx, tx, []Announcement{{ID: dinner.ID, Name: "Lunch", File: "c.flac"}})
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Announcement(ctx, dinner.ID); err != nil || got.File != "c.flac" {
		t.Errorf("got %+v, %v", got, err)
	}
	must(t, s.DeleteAnnouncement(ctx, dinner.ID))
	for _, err := range []error{s.DeleteAnnouncement(ctx, dinner.ID), s.RenameAnnouncement(ctx, dinner.ID, "x")} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("got %v", err)
		}
	}
}

func TestInterruptions(t *testing.T) {
	s, _ := openTest(t)
	must(t, s.SaveInterruption(t.Context(), Interruption{ID: "a", State: json.RawMessage(`{"n":1}`)}))
	must(t, s.SaveInterruption(t.Context(), Interruption{ID: "a", State: json.RawMessage(`{"n":2}`)}))
	list, err := s.Interruptions(t.Context())
	if err != nil || len(list) != 1 || string(list[0].State) != `{"n":2}` {
		t.Errorf("got %v, %v", list, err)
	}
	must(t, s.DeleteInterruption(t.Context(), "a"))
	if list, err = s.Interruptions(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("got %v, %v", list, err)
	}
}
