package store

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func stationNames(list []Station) string {
	var names []string
	for _, st := range list {
		names = append(names, st.Name)
	}
	return strings.Join(names, ", ")
}

func TestStations(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	ids := map[string]string{}
	for i, name := range []string{" Harbor\nFM ", "Night Jazz", "Café Jazz"} {
		st, err := s.AddStation(ctx, Station{ID: "ignored", Name: name, URL: fmt.Sprintf("http://radio.example/%d", i)})
		must(t, err)
		ids[st.Name] = st.ID
	}
	order := func(want string) {
		t.Helper()
		list, err := s.Stations(ctx)
		must(t, err)
		if got := stationNames(list); got != want {
			t.Errorf("stations = %s, want %s", got, want)
		}
	}
	order("Harbor FM, Night Jazz, Café Jazz")
	must(t, s.MoveStation(ctx, ids["Café Jazz"], ids["Harbor FM"]))
	order("Café Jazz, Harbor FM, Night Jazz")
	must(t, s.MoveStation(ctx, ids["Café Jazz"], ""))
	order("Harbor FM, Night Jazz, Café Jazz")
	must(t, s.MoveStation(ctx, ids["Harbor FM"], ids["Café Jazz"]))
	must(t, s.MoveStation(ctx, ids["Harbor FM"], ids["Harbor FM"]))
	order("Night Jazz, Harbor FM, Café Jazz")
	wantErr(t, s.MoveStation(ctx, "x", ""), ErrNotFound)
	wantErr(t, s.MoveStation(ctx, ids["Harbor FM"], "x"), ErrNotFound)

	_, err := s.AddStation(ctx, Station{Name: "Twin", URL: "http://radio.example/1"})
	wantErr(t, err, ErrInvalid)
	_, err = s.AddStation(ctx, Station{Name: " ", URL: "http://radio.example/9"})
	wantErr(t, err, ErrInvalid)
	_, err = s.UpdateStation(ctx, Station{ID: "x", Name: "Nobody", URL: "http://radio.example/9"})
	wantErr(t, err, ErrNotFound)
	_, err = s.UpdateStation(ctx, Station{ID: ids["Harbor FM"], Name: "Port", URL: "http://radio.example/0", RadioBrowserID: "u"})
	must(t, err)
	_, err = s.UpdateStation(ctx, Station{ID: ids["Night Jazz"], Name: "Night Jazz", URL: "http://radio.example/1", RadioBrowserID: "u"})
	wantErr(t, err, ErrInvalid)
	order("Night Jazz, Port, Café Jazz")

	for text, want := range map[string]string{"jazz": "Night Jazz, Café Jazz", "cafe": "Café Jazz", "jazz ni": "Night Jazz", "x": "", " ": ""} {
		list, err := s.SearchStations(ctx, text, 10)
		must(t, err)
		if got := stationNames(list.Items); got != want || list.Total != len(list.Items) {
			t.Errorf("search for %q = %s, want %s", text, got, want)
		}
	}
	must(t, s.DeleteStation(ctx, ids["Night Jazz"]))
	wantErr(t, s.DeleteStation(ctx, ids["Night Jazz"]), ErrNotFound)
	_, err = s.Station(ctx, ids["Night Jazz"])
	wantErr(t, err, ErrNotFound)
}

func TestHeardStations(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	for i := range maxHeard + 5 {
		c.advance(time.Second)
		must(t, s.SaveHeardStation(ctx, Station{Name: "S", URL: "http://a", RadioBrowserID: fmt.Sprint(i)}, c.now()))
	}
	_, _, err := s.HeardStation(ctx, "4")
	wantErr(t, err, ErrNotFound)
	c.advance(time.Second)
	confirmed := c.now().Add(-time.Hour)
	must(t, s.SaveHeardStation(ctx, Station{Name: "Again", URL: "http://b", RadioBrowserID: "5"}, confirmed))
	st, at, err := s.HeardStation(ctx, "5")
	must(t, err)
	if st.Name != "Again" || st.URL != "http://b" || st.RadioBrowserID != "5" || !at.Equal(confirmed) {
		t.Errorf("got %+v at %s", st, at)
	}
}
