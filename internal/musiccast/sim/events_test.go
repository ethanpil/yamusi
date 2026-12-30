package sim

import (
	"net/http"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func TestEvents(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602, EventExpiry: time.Hour})
	received := listenForEvents(t)
	ctx := t.Context()
	c := yxc.New(r.Addr(), yxc.WithEventPort(received.port))
	must(t, c.SetVolume(ctx, yxc.ZoneMain, 33))
	event := received.next(t, func(*yxc.Event) bool { return true })
	if event.DeviceID != r.DeviceID() || event.Main == nil || event.Main.Volume == nil || *event.Main.Volume != 33 || event.Main.Power != nil {
		t.Errorf("event: %+v", event)
	}
	// Nothing changed.
	must(t, c.SetVolume(ctx, yxc.ZoneMain, 33))
	received.none(t)
	r.SetMuteByRemote(yxc.ZoneMain, true)
	r.SetVolumeByRemote(yxc.ZoneMain, 20)
	if event := received.next(t, func(*yxc.Event) bool { return true }); event.Main.Mute == nil || !*event.Main.Mute {
		t.Errorf("event: %+v", event.Main)
	}
	if event := received.next(t, func(*yxc.Event) bool { return true }); *event.Main.Volume != 20 {
		t.Errorf("event: %+v", event.Main)
	}
	r.ChangeQuirks(func(q *Quirks) { q.DropEvents = true })
	r.SetVolumeByRemote(yxc.ZoneMain, 21)
	received.none(t)
	r.ChangeQuirks(func(q *Quirks) { q.DropEvents = false })

	r.PlayByOtherApp(yxc.ZoneMain, "spotify", "Song", time.Hour)
	received.next(t, func(e *yxc.Event) bool { return e.NetUSB != nil && e.NetUSB.PlayTime != nil })

	// A second program on the same host takes over the subscription.
	thief := listenForEvents(t)
	_, err := yxc.New(r.Addr(), yxc.WithEventPort(thief.port)).GetStatus(ctx, yxc.ZoneMain)
	must(t, err)
	if got := r.State().Subscribers; got != 1 {
		t.Errorf("%d subscribers", got)
	}
	r.SetVolumeByRemote(yxc.ZoneMain, 22)
	thief.next(t, func(e *yxc.Event) bool { return e.Main != nil && e.Main.Volume != nil })
}

func TestSubscriptionExpires(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602, EventExpiry: 20 * time.Millisecond})
	received := listenForEvents(t)
	_, err := yxc.New(r.Addr(), yxc.WithEventPort(received.port)).GetStatus(t.Context(), yxc.ZoneMain)
	must(t, err)
	time.Sleep(40 * time.Millisecond)
	r.SetVolumeByRemote(yxc.ZoneMain, 22)
	received.none(t)
	if got := r.State().Subscribers; got != 0 {
		t.Errorf("%d subscribers", got)
	}
}

func TestWrongSubscriptionsAreIgnored(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602})
	for _, header := range [][2]string{{"Other/1", "5000"}, {"MusicCast/1", "0"}, {"MusicCast/1", "x"}} {
		req, err := http.NewRequest(http.MethodGet, "http://"+r.Addr()+controlPath+"main/getStatus", nil)
		must(t, err)
		req.Header.Set("X-AppName", header[0])
		req.Header.Set("X-AppPort", header[1])
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		must(t, res.Body.Close())
	}
	if got := r.State().Subscribers; got != 0 {
		t.Errorf("%d subscribers", got)
	}
}
