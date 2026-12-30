package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

func TestSettingDefaultsAndNewFields(t *testing.T) {
	s, _ := openTest(t)
	type v1 struct {
		Every string
	}
	type v2 struct {
		Every string
		Hour  int
		On    bool
	}
	old := Setting[v1]{Key: "scan", Default: v1{Every: "daily"}}
	if got, err := old.Get(t.Context(), s); err != nil || got.Every != "daily" {
		t.Errorf("got %+v, %v", got, err)
	}
	must(t, old.Set(t.Context(), s, v1{Every: "weekly"}))
	updated := Setting[v2]{Key: "scan", Default: v2{Every: "daily", Hour: 3, On: true}}
	want := v2{Every: "weekly", Hour: 3, On: true}
	if got, err := updated.Get(t.Context(), s); err != nil || got != want {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	// Values equal to the zero value must win over the default.
	want.On = false
	must(t, updated.Set(t.Context(), s, want))
	if got, err := updated.Get(t.Context(), s); err != nil || got != want {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestSettingUpdateErrorSavesNothing(t *testing.T) {
	s, _ := openTest(t)
	k := Setting[int]{Key: "n", Default: 1}
	no := errors.New("no")
	_, err := k.Update(t.Context(), s, func(n *int) error { *n = 5; return no })
	wantErr(t, err, no)
	if got, err := k.Get(t.Context(), s); err != nil || got != 1 {
		t.Errorf("got %d, %v", got, err)
	}
}

func TestSettingOfWrongTypeIsAnError(t *testing.T) {
	s, _ := openTest(t)
	must(t, Setting[string]{Key: "n"}.Set(t.Context(), s, "text"))
	if _, err := (Setting[int]{Key: "n"}).Get(t.Context(), s); err == nil || !strings.Contains(err.Error(), "setting n") {
		t.Errorf("got %v", err)
	}
}

func TestLogin(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	token, login, err := s.CreateLogin(ctx, time.Hour)
	must(t, err)
	assertNotStored(t, s, token)
	if got, err := s.CheckLogin(ctx, token); err != nil || got != login || !got.ExpiresAt.Equal(c.t.Add(time.Hour)) {
		t.Errorf("got %+v, %v, want %+v", got, err, login)
	}
	_, err = s.CheckLogin(ctx, token+"x")
	wantErr(t, err, ErrNotFound)

	c.advance(50 * time.Minute)
	must(t, s.RenewLogin(ctx, token, time.Hour))
	c.advance(59 * time.Minute)
	_, err = s.CheckLogin(ctx, token)
	must(t, err)
	c.advance(time.Minute)
	_, err = s.CheckLogin(ctx, token)
	wantErr(t, err, ErrNotFound)
	wantErr(t, s.RenewLogin(ctx, token, time.Hour), ErrNotFound)

	_, _, err = s.CreateLogin(ctx, time.Hour)
	must(t, err)
	var n int
	must(t, s.read.QueryRowContext(ctx, "SELECT count(*) FROM login_sessions").Scan(&n))
	if n != 1 {
		t.Errorf("%d rows, want the expired login gone", n)
	}
}

func TestSigningOut(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	var tokens []string
	for range 3 {
		token, _, err := s.CreateLogin(ctx, time.Hour)
		must(t, err)
		tokens = append(tokens, token)
	}
	valid := func() (out []bool) {
		for _, token := range tokens {
			_, err := s.CheckLogin(ctx, token)
			out = append(out, err == nil)
		}
		return out
	}
	must(t, s.DeleteLogin(ctx, tokens[0]))
	if got := valid(); !reflect.DeepEqual(got, []bool{false, true, true}) {
		t.Errorf("after signing one out: %v", got)
	}

	k := Setting[string]{Key: "k"}
	boom := errors.New("boom")
	wantErr(t, k.UpdateAndSignOut(ctx, s, func(value *string) error { *value = "new"; return boom }), boom)
	if got := valid(); !reflect.DeepEqual(got, []bool{false, true, true}) {
		t.Errorf("after a refused change: %v", got)
	}
	must(t, k.UpdateAndSignOut(ctx, s, func(value *string) error { *value = "new"; return nil }))
	if got, err := k.Get(ctx, s); err != nil || got != "new" {
		t.Errorf("got %q, %v", got, err)
	}
	if got := valid(); !reflect.DeepEqual(got, []bool{false, false, false}) {
		t.Errorf("after signing all out: %v", got)
	}
}

func TestAPITokens(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	secret, token, err := s.CreateAPIToken(ctx, " Home panel ")
	must(t, err)
	assertNotStored(t, s, secret)
	if token.Name != "Home panel" || !strings.HasPrefix(secret, "yamusi_") {
		t.Errorf("got %+v, %q", token, secret)
	}
	_, _, err = s.CreateAPIToken(ctx, "  ")
	wantErr(t, err, ErrInvalid)

	list, err := s.APITokens(ctx)
	must(t, err)
	if !reflect.DeepEqual(list, []APIToken{token}) {
		t.Errorf("got %+v", list)
	}

	lastUsed := func() time.Time {
		t.Helper()
		_, err := s.CheckAPIToken(ctx, secret)
		must(t, err)
		list, err := s.APITokens(ctx)
		must(t, err)
		return *list[0].LastUsedAt
	}
	first := c.t
	if got := lastUsed(); !got.Equal(first) {
		t.Errorf("got %v", got)
	}
	c.advance(30 * time.Second)
	if got := lastUsed(); !got.Equal(first) {
		t.Errorf("a second use within a minute must not write, got %v", got)
	}
	c.advance(30 * time.Second)
	if got := lastUsed(); !got.Equal(c.t) {
		t.Errorf("got %v, want %v", got, c.t)
	}

	_, err = s.CheckAPIToken(ctx, "yamusi_wrong")
	wantErr(t, err, ErrNotFound)
	must(t, s.DeleteAPIToken(ctx, token.ID))
	_, err = s.CheckAPIToken(ctx, secret)
	wantErr(t, err, ErrNotFound)
	wantErr(t, s.DeleteAPIToken(ctx, token.ID), ErrNotFound)
}

func TestAPITokenWorksWhenItsUseCantBeNoted(t *testing.T) {
	var logs bytes.Buffer
	s := openAt(t, filepath.Join(t.TempDir(), FileName), WithLog(slog.New(slog.NewTextHandler(&logs, nil))))
	ctx := t.Context()
	secret, token, err := s.CreateAPIToken(ctx, "Panel")
	must(t, err)
	trigger := func(action string) {
		t.Helper()
		_, err := s.writer.ExecContext(ctx, "DROP TRIGGER IF EXISTS broken")
		must(t, err)
		_, err = s.writer.ExecContext(ctx, "CREATE TRIGGER broken BEFORE UPDATE ON api_tokens BEGIN SELECT RAISE("+action+"); END")
		must(t, err)
	}

	trigger("ABORT, 'disk full'")
	got, err := s.CheckAPIToken(ctx, secret)
	if err != nil || !reflect.DeepEqual(got, token) {
		t.Errorf("got %+v, %v", got, err)
	}
	if !strings.Contains(logs.String(), "disk full") || strings.Contains(logs.String(), secret) {
		t.Errorf("logs: %s", logs.String())
	}

	// Skipping the row looks like a token that was revoked after it was read.
	trigger("IGNORE")
	_, err = s.CheckAPIToken(ctx, secret)
	wantErr(t, err, ErrNotFound)
}

func TestAPITokenDoesNotWaitLongForAnotherWrite(t *testing.T) {
	s, _ := openTest(t)
	secret, _, err := s.CreateAPIToken(t.Context(), "Panel")
	must(t, err)
	must(t, s.write(t.Context(), func(*sql.Tx) error {
		ctx, cancel := context.WithTimeout(t.Context(), 10*lastUsedPatience)
		defer cancel()
		_, err := s.CheckAPIToken(ctx, secret)
		return err
	}))
}

const (
	big   = "00a0de0000a6"
	small = "00a0de000602"
)

func addReceivers(t *testing.T, s *Store, c *clock) {
	t.Helper()
	must(t, s.SaveReport(t.Context(), ReceiverReport{
		ID: big, Model: "RX-A6A", Host: "192.0.2.20", Firmware: "2.27", Features: `{"zone":[]}`,
		Zones: []ZoneReport{{"zone2", "Patio"}, {"main", "Living Room"}},
	}))
	c.advance(time.Second)
	must(t, s.SaveReport(t.Context(), ReceiverReport{
		ID: small, Model: "RX-S602", Host: "192.0.2.21", Firmware: "1.52", Zones: []ZoneReport{{"main", ""}},
	}))
}

func TestReceiverDefaults(t *testing.T) {
	s, c := openTest(t)
	start := c.t
	addReceivers(t, s, c)
	got, err := s.Receivers(t.Context())
	must(t, err)
	settings := ZoneSettings{MaxVolume: 100, AnnounceVolume: 30}
	want := []Receiver{
		{ID: big, Model: "RX-A6A", Host: "192.0.2.20", Firmware: "2.27", Features: `{"zone":[]}`, AddedAt: start, Zones: []Zone{
			{ID: big + ".main", ReceiverID: big, Key: "main", ReportedName: "Living Room", ZoneSettings: settings},
			{ID: big + ".zone2", ReceiverID: big, Key: "zone2", ReportedName: "Patio", ZoneSettings: settings},
		}},
		{ID: small, Model: "RX-S602", Host: "192.0.2.21", Firmware: "1.52", AddedAt: c.t, Zones: []Zone{
			{ID: small + ".main", ReceiverID: small, Key: "main", ZoneSettings: settings},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got[0].DisplayName() != "RX-A6A" || got[0].Zones[0].DisplayName() != "Living Room" || got[1].Zones[0].DisplayName() != "main" {
		t.Error("wrong default names")
	}
}

func TestNewReportKeepsWhatPeopleChose(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	addReceivers(t, s, c)
	chosen := ZoneSettings{Name: "Lounge", MaxVolume: 60, AnnounceVolume: 45, DoNotDisturb: true}
	must(t, s.UpdateReceiver(ctx, big, "Downstairs", "sofa"))
	must(t, s.UpdateZone(ctx, big+".main", chosen))
	c.advance(time.Hour)
	must(t, s.SaveReport(ctx, ReceiverReport{
		ID: big, Model: "RX-A6A", Host: "192.0.2.99", Firmware: "3.0", Zones: []ZoneReport{{"main", "Renamed"}},
	}))
	all, err := s.Receivers(ctx)
	must(t, err)
	r := all[0]
	if r.ID != big {
		t.Fatal("a new report must not change the order")
	}
	if r.Host != "192.0.2.99" || r.Firmware != "3.0" || r.Zones[0].ReportedName != "Renamed" {
		t.Errorf("the report wasn't saved: %+v", r)
	}
	if r.DisplayName() != "Downstairs" || r.Icon != "sofa" || r.Zones[0].ZoneSettings != chosen || r.Zones[0].DisplayName() != "Lounge" {
		t.Errorf("choices were lost: %+v", r)
	}
	if r.Features != `{"zone":[]}` || len(r.Zones) != 2 {
		t.Errorf("a thin report must not erase features or zones: %+v", r)
	}
}

func TestReceiverErrors(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	addReceivers(t, s, c)
	ok := ZoneSettings{MaxVolume: 100, AnnounceVolume: 30}
	wantErr(t, s.SaveReport(ctx, ReceiverReport{Host: "192.0.2.1"}), ErrInvalid)
	wantErr(t, s.UpdateReceiver(ctx, "nope", "", ""), ErrNotFound)
	wantErr(t, s.UpdateZone(ctx, "nope.main", ok), ErrNotFound)
	wantErr(t, s.DeleteReceiver(ctx, "nope"), ErrNotFound)
	for _, z := range []ZoneSettings{{MaxVolume: 0, AnnounceVolume: 30}, {MaxVolume: 101, AnnounceVolume: 30}, {MaxVolume: 50}} {
		wantErr(t, s.UpdateZone(ctx, big+".main", z), ErrInvalid)
	}
}

func TestReceiversOfOneModelGetDifferentNames(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	for _, id := range []string{"a", "b", "c", "b"} {
		must(t, s.SaveReport(ctx, ReceiverReport{ID: id, Model: "RX-S602", Host: "192.0.2.1"}))
		c.advance(time.Second)
	}
	names := func() (names []string) {
		all, err := s.Receivers(ctx)
		must(t, err)
		for _, r := range all {
			names = append(names, r.DisplayName())
		}
		return names
	}
	if got := names(); !slices.Equal(got, []string{"RX-S602", "RX-S602 2", "RX-S602 3"}) {
		t.Errorf("got %q", got)
	}
	must(t, s.UpdateReceiver(ctx, "a", "Attic", ""))
	must(t, s.SaveReport(ctx, ReceiverReport{ID: "d", Model: "RX-S602", Host: "192.0.2.1"}))
	if got := names(); got[3] != "RX-S602" {
		t.Errorf("the model name is free again, but got %q", got)
	}
}

func TestGroups(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	addReceivers(t, s, c)
	if got, err := s.Groups(ctx); err != nil || got == nil || len(got) != 0 {
		t.Errorf("got %v, %v, want an empty list that isn't nil", got, err)
	}
	party, err := s.CreateGroup(ctx, model.Group{ID: "mine", Name: " Party ", Icon: "party",
		ZoneIDs: []string{small + ".main", big + ".main", small + ".main"}})
	must(t, err)
	if party.ID == "" || party.ID == "mine" || party.Name != "Party" {
		t.Errorf("got %+v", party)
	}
	c.advance(time.Second)
	down, err := s.CreateGroup(ctx, model.Group{Name: "Another", ZoneIDs: []string{big + ".main"}})
	must(t, err)

	party.Name, party.ZoneIDs = "Zzz", []string{big + ".zone2", small + ".main"}
	_, err = s.UpdateGroup(ctx, party)
	must(t, err)
	got, err := s.Groups(ctx)
	must(t, err)
	if !reflect.DeepEqual(got, []model.Group{party, down}) {
		t.Errorf("got %+v, want them in creation order with the zones as given", got)
	}

	must(t, s.DeleteReceiver(ctx, big))
	got, err = s.Groups(ctx)
	must(t, err)
	party.ZoneIDs = []string{small + ".main"}
	if !reflect.DeepEqual(got, []model.Group{party}) {
		t.Errorf("got %+v, want lost zones and empty groups gone", got)
	}
	must(t, s.DeleteGroup(ctx, party.ID))
	wantErr(t, s.DeleteGroup(ctx, party.ID), ErrNotFound)
}

func TestInvalidGroupChangesNothing(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	addReceivers(t, s, c)
	g, err := s.CreateGroup(ctx, model.Group{Name: "Good", ZoneIDs: []string{big + ".main"}})
	must(t, err)
	for _, bad := range []model.Group{
		{Name: " ", ZoneIDs: g.ZoneIDs},
		{Name: "Empty"},
		{Name: "Unknown", ZoneIDs: []string{big + ".main", "nope.main"}},
	} {
		_, err := s.CreateGroup(ctx, bad)
		wantErr(t, err, ErrInvalid)
		bad.ID = g.ID
		_, err = s.UpdateGroup(ctx, bad)
		wantErr(t, err, ErrInvalid)
	}
	g2 := g
	g2.ID = "nope"
	_, err = s.UpdateGroup(ctx, g2)
	wantErr(t, err, ErrNotFound)
	if got, err := s.Groups(ctx); err != nil || !reflect.DeepEqual(got, []model.Group{g}) {
		t.Errorf("got %+v, %v", got, err)
	}
}
