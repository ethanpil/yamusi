package player

import (
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func TestJudge(t *testing.T) {
	begin := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	const now, next, earlier, foreign = "http://y/now0/a", "http://y/next0/a", "http://y/old0/a", "http://other/a"
	tests := map[string]struct {
		stream  func(*stream)
		observe func(*house.Observation)
		after   time.Duration
		want    verdict
	}{
		"plays":                {want: plays},
		"loads":                {observe: func(o *house.Observation) { o.Transport = upnp.StateTransitioning }, want: loads},
		"an action runs":       {observe: func(o *house.Observation) { o.Changing = true }, want: unclear},
		"offline":              {observe: func(o *house.Observation) { o.Online = false }, want: offline},
		"another input":        {observe: func(o *house.Observation) { o.Input = "spotify" }, want: left},
		"nobody listens":       {observe: func(o *house.Observation) { o.ZoneIDs = nil }, want: left},
		"next":                 {observe: func(o *house.Observation) { o.URL = next }, want: wentOn},
		"earlier":              {observe: func(o *house.Observation) { o.URL = earlier }, want: wrongSong},
		"foreign":              {observe: func(o *house.Observation) { o.URL = foreign }, want: taken},
		"no address":           {observe: func(o *house.Observation) { o.URL = "" }, want: plays},
		"only the state":       {observe: func(o *house.Observation) { o.Transport, o.State = "", model.StatePlaying }, want: plays},
		"paused by others":     {observe: func(o *house.Observation) { o.Transport = upnp.StatePaused }, want: halted},
		"stopped by others":    {observe: func(o *house.Observation) { o.Transport = upnp.StateStopped }, want: halted},
		"stopped at the end":   {observe: func(o *house.Observation) { o.Transport = upnp.StateStopped }, after: 98 * time.Second, want: ended},
		"plays past the end":   {after: 110 * time.Second, want: ended},
		"plays a bit too long": {after: 103 * time.Second, want: plays},
		"stopped with an error": {observe: func(o *house.Observation) {
			o.Transport, o.Error = upnp.StateStopped, "This can't be played."
		}, want: failed},
		"never started": {
			stream:  func(s *stream) { s.status = model.StateLoading },
			observe: func(o *house.Observation) { o.Transport = upnp.StateStopped }, want: failed,
		},
		"stopped by yamusi": {
			stream:  func(s *stream) { s.disturbed = true },
			observe: func(o *house.Observation) { o.Transport = upnp.StateStopped }, want: interrupted,
		},
		"a station broke off": {
			stream:  func(s *stream) { s.length, s.brokeOff = 0, true },
			observe: func(o *house.Observation) { o.Transport = upnp.StateStopped }, want: failed,
		},
		"paused": {
			stream:  func(s *stream) { s.goal.playing = false },
			observe: func(o *house.Observation) { o.Transport = upnp.StatePaused }, want: asExpected,
		},
		"goes on by remote": {stream: func(s *stream) { s.goal.playing = false }, want: resumed},
		"foreign while paused": {
			stream: func(s *stream) { s.goal.playing = false }, observe: func(o *house.Observation) { o.URL = foreign }, want: taken,
		},
		"foreign from before the first song": {
			stream:  func(s *stream) { s.done, s.now, s.next = unknown, load{}, nil },
			observe: func(o *house.Observation) { o.URL = foreign }, want: asExpected,
		},
		"foreign and silent after the first song was refused": {
			stream:  func(s *stream) { s.done = unknown },
			observe: func(o *house.Observation) { o.URL, o.Transport = foreign, upnp.StateStopped }, want: asExpected,
		},
		"foreign after the first song was sent": {
			stream:  func(s *stream) { s.done = unknown },
			observe: func(o *house.Observation) { o.URL = foreign }, want: taken,
		},
		"foreign and silent later": {
			stream:  func(s *stream) { s.done = s.goal },
			observe: func(o *house.Observation) { o.URL, o.Transport = foreign, upnp.StateStopped }, want: taken,
		},
		"foreign but silent while paused": {
			stream:  func(s *stream) { s.goal.playing = false },
			observe: func(o *house.Observation) { o.URL, o.Transport = foreign, upnp.StateStopped }, want: asExpected,
		},
	}
	for name, c := range tests {
		t.Run(name, func(t *testing.T) {
			s := &stream{
				goal: point{load: 1, playing: true}, status: model.StatePlaying, posAt: begin, length: 100 * time.Second, began: begin,
				now: load{Tag: "now0", URL: now}, next: &load{Tag: "next0", URL: next}, sent: []load{{Tag: "old0"}, {Tag: "now0"}, {Tag: "next0"}},
			}
			o := house.Observation{
				Online: true, Input: yxc.InputServer, Transport: upnp.StatePlaying, URL: now, ZoneIDs: []string{"a.main"}, At: begin.Add(10 * time.Second),
			}
			if c.after > 0 {
				o.At = begin.Add(c.after)
			}
			if c.stream != nil {
				c.stream(s)
			}
			if c.observe != nil {
				c.observe(&o)
			}
			if got := s.judge(o, 1, normalPace); got != c.want {
				t.Errorf("got %d, want %d", got, c.want)
			}
		})
	}
}
