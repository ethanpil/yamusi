package sim

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const group = "9A237BF5AB80ED3C7251DFF49825CA42"

// pair is an RX-A6A that can lead an RX-S602.
type pair struct {
	leader, client             *Receiver
	leaderRemote, clientRemote *yxc.Client
}

func newPair(t *testing.T, leader Options) pair {
	t.Helper()
	var p pair
	leader.Fixture = RXA6A
	p.leader, p.leaderRemote = start(t, leader)
	p.client, p.clientRemote = start(t, Options{Fixture: RXS602})
	return p
}

// link follows the documented steps up to startDistribution.
func (p pair) link(t *testing.T, zone string) error {
	t.Helper()
	ctx := t.Context()
	must(t, p.clientRemote.SetClientInfo(ctx, yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}, ServerIP: p.leader.Addr()}))
	must(t, p.leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Zone: zone, Change: yxc.AddClients, Clients: []string{p.client.Addr()}}))
	return p.leaderRemote.StartDistribution(ctx, 0)
}

// wantUnlinked doesn't ask what the client says, because clients don't forget their group.
func (p pair) wantUnlinked(t *testing.T) {
	t.Helper()
	if leader, client := p.leader.State().Link, p.client.State().Link; leader.Role != yxc.RoleNone || client.Working {
		t.Errorf("still linked: %+v, %+v", leader, client)
	}
	wantHears(t, p.client, yxc.ZoneMain, "")
}

func (p pair) playSong(t *testing.T, zone string) {
	t.Helper()
	p.leader.PlayByOtherApp(zone, "spotify", "Song", time.Hour)
}

func TestLinking(t *testing.T) {
	p := newPair(t, Options{BuildDelay: 500 * time.Millisecond})
	ctx := t.Context()
	p.playSong(t, yxc.ZoneMain)
	must(t, p.link(t, yxc.ZoneMain))
	wantCode(t, p.leaderRemote.StartDistribution(ctx, 0), yxc.CodeLinking)
	wantCode(t, p.leaderRemote.StopDistribution(ctx), yxc.CodeLinking)
	wantCode(t, p.leaderRemote.ClearServerInfo(ctx), yxc.CodeLinking)
	info, err := p.leaderRemote.GetDistributionInfo(ctx)
	must(t, err)
	if info.Role() != yxc.RoleServer || info.Status != yxc.LinkBuilding || info.GroupID != group || len(info.Clients) != 1 {
		t.Errorf("leader while linking: %+v", info)
	}
	wantInput(t, p.client, yxc.ZoneMain, yxc.InputMCLink)
	wantHears(t, p.client, yxc.ZoneMain, "")
	eventually(t, "the group works", func() bool { return p.leader.State().Link.Working })
	wantHears(t, p.client, yxc.ZoneMain, "Song")
	info, err = p.clientRemote.GetDistributionInfo(ctx)
	must(t, err)
	if info.Role() != yxc.RoleClient || info.GroupID != group {
		t.Errorf("client: %+v", info)
	}
	play, err := p.clientRemote.GetPlayInfo(ctx)
	must(t, err)
	if play.Input != yxc.InputMCLink || play.Track != "Song" || play.Playback != "play" || play.TotalTime != 3600 {
		t.Errorf("play info of the client: %+v", play)
	}
	wantCode(t, p.clientRemote.SetPlayback(ctx, yxc.PlaybackPause), yxc.CodeGuarded)

	// The documented way to end a group.
	must(t, p.leaderRemote.StopDistribution(ctx))
	must(t, p.leaderRemote.ClearServerInfo(ctx))
	p.wantUnlinked(t)
	wantInput(t, p.client, yxc.ZoneMain, yxc.InputMCLink)
	if got := p.client.State().Link.Group; got != group {
		t.Errorf("the client cleared its group %q by itself", got)
	}
	must(t, p.clientRemote.ClearClientInfo(ctx))
	info, err = p.clientRemote.GetDistributionInfo(ctx)
	must(t, err)
	if info.ReportedRole != yxc.RoleClient || info.Role() != yxc.RoleNone {
		t.Errorf("unlinked receiver on mc_link: %+v", info)
	}
	wantHears(t, p.leader, yxc.ZoneMain, "Song")
}

func TestLinkRemovesAClient(t *testing.T) {
	p := newPair(t, Options{})
	second, secondRemote := start(t, Options{Fixture: RXS602, DeviceID: "00A0DE000603"})
	ctx := t.Context()
	must(t, secondRemote.SetClientInfo(ctx, yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}}))
	must(t, p.leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Change: yxc.AddClients, Clients: []string{second.Addr()}}))
	p.playSong(t, yxc.ZoneMain)
	must(t, p.link(t, ""))
	wantHears(t, p.client, yxc.ZoneMain, "Song")
	wantHears(t, second, yxc.ZoneMain, "Song")

	must(t, secondRemote.ClearClientInfo(ctx))
	wantHears(t, second, yxc.ZoneMain, "")
	if got := p.leader.State().Link.Clients; len(got) != 2 {
		t.Errorf("the leader noticed by itself: %v", got)
	}
	must(t, p.leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Change: yxc.RemoveClients, Clients: []string{second.Addr()}}))
	must(t, p.leaderRemote.StartDistribution(ctx, 1))
	if got := p.leader.State().Link.Clients; len(got) != 1 || got[0] != p.client.Addr() {
		t.Errorf("clients: %v", got)
	}
	wantHears(t, p.client, yxc.ZoneMain, "Song")
	// Removing a client on the leader alone also silences it.
	must(t, p.leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Change: yxc.RemoveClients, Clients: []string{p.client.Addr()}}))
	wantHears(t, p.client, yxc.ZoneMain, "")
}

func TestLinkByAddressWithoutPort(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8")
	}
	leader, leaderRemote := start(t, Options{Fixture: RXA6A, Addr: "127.0.0.2:0"})
	client, clientRemote := start(t, Options{Fixture: RXS602, Addr: "127.0.0.3:0"})
	ctx := t.Context()
	must(t, clientRemote.SetClientInfo(ctx, yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}, ServerIP: leader.Host()}))
	must(t, leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Change: yxc.AddClients, Clients: []string{client.Host()}}))
	must(t, leaderRemote.StartDistribution(ctx, 0))
	wantHears(t, client, yxc.ZoneMain, "input:hdmi1")
	play, err := clientRemote.GetPlayInfo(ctx)
	must(t, err)
	if play.Artist != "Main" || play.Album != "HDMI1" {
		t.Errorf("play info with an input that has no metadata: %+v", play)
	}
}

func TestWhatEndsAGroup(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, p pair){
		"leader changes its input, with the quirk": func(t *testing.T, p pair) {
			p.leader.ChangeQuirks(func(q *Quirks) { q.UnlinkOnInputChange = true })
			must(t, p.leaderRemote.SetInput(t.Context(), yxc.ZoneMain, "hdmi2", ""))
		},
		"leader turns off":  func(_ *testing.T, p pair) { p.leader.SetPowerByRemote(yxc.ZoneMain, false) },
		"leader goes away":  func(_ *testing.T, p pair) { p.leader.SetOffline(true) },
		"client goes away":  func(_ *testing.T, p pair) { p.client.SetOffline(true) },
		"leader is cleared": func(t *testing.T, p pair) { must(t, p.leaderRemote.ClearServerInfo(t.Context())) },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t, Options{})
			p.playSong(t, yxc.ZoneMain)
			must(t, p.link(t, yxc.ZoneMain))
			wantHears(t, p.client, yxc.ZoneMain, "Song")
			end(t, p)
			p.wantUnlinked(t)
		})
	}
}

func TestWhatAGroupSurvives(t *testing.T) {
	p := newPair(t, Options{})
	ctx := t.Context()
	p.playSong(t, yxc.ZoneMain)
	must(t, p.link(t, yxc.ZoneMain))
	wantLinked := func() {
		t.Helper()
		leader, client := p.leader.State().Link, p.client.State().Link
		if !leader.Working || !client.Working || len(leader.Clients) != 1 {
			t.Errorf("not linked anymore: %+v, %+v", leader, client)
		}
	}
	// The clients hear whatever the leader is on, but not all inputs can be sent.
	must(t, p.leaderRemote.SetInput(ctx, yxc.ZoneMain, "hdmi2", ""))
	wantHears(t, p.client, yxc.ZoneMain, "input:hdmi2")
	p.leader.PlayByOtherApp(yxc.ZoneMain, "airplay", "Secret", time.Hour)
	wantHears(t, p.client, yxc.ZoneMain, "")
	play, err := p.clientRemote.GetPlayInfo(ctx)
	must(t, err)
	if play.Playback != "stop" || play.Track != "" {
		t.Errorf("play info of the client: %+v", play)
	}
	wantLinked()
	p.playSong(t, yxc.ZoneMain)

	// A client on another input stays in the group until somebody removes it.
	p.client.SetInputByRemote(yxc.ZoneMain, "tuner")
	wantHears(t, p.client, yxc.ZoneMain, "input:tuner")
	wantLinked()
	if got := p.client.State().Link.Zones; len(got) != 0 {
		t.Errorf("zones that hear the leader: %v", got)
	}
	must(t, p.clientRemote.SetInput(ctx, yxc.ZoneMain, yxc.InputMCLink, ""))
	wantHears(t, p.client, yxc.ZoneMain, "Song")
}

func TestHiddenLeader(t *testing.T) {
	p := newPair(t, Options{Quirks: Quirks{HideLeader: 1}})
	must(t, p.link(t, yxc.ZoneMain))
	for _, want := range []yxc.Role{yxc.RoleNone, yxc.RoleServer} {
		info, err := p.leaderRemote.GetDistributionInfo(t.Context())
		must(t, err)
		if info.ReportedRole != want || info.Role() != yxc.RoleServer {
			t.Errorf("reported role %q, want %q; corrected role %q", info.ReportedRole, want, info.Role())
		}
	}
}

func TestClientOfAnotherLeader(t *testing.T) {
	p := newPair(t, Options{})
	ctx := t.Context()
	must(t, p.clientRemote.SetClientInfo(ctx, yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}, ServerIP: "192.0.2.1"}))
	must(t, p.leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Change: yxc.AddClients, Clients: []string{p.client.Addr()}}))
	must(t, p.leaderRemote.StartDistribution(ctx, 0))
	p.wantUnlinked(t)
}

func TestLinkFailures(t *testing.T) {
	p := newPair(t, Options{Quirks: Quirks{FailLinks: 1}})
	wantCode(t, p.link(t, yxc.Zone2), yxc.CodeGuarded)
	p.playSong(t, yxc.Zone2)
	must(t, p.leaderRemote.StartDistribution(t.Context(), 0))
	if got := p.leader.State().Link.Role; got != yxc.RoleNone {
		t.Errorf("the failed leader has role %q", got)
	}
	must(t, p.link(t, yxc.Zone2))
	wantHears(t, p.client, yxc.ZoneMain, "Song")
}

func TestLinkRefusals(t *testing.T) {
	p := newPair(t, Options{})
	ctx := t.Context()
	wantCode(t, p.leaderRemote.StartDistribution(ctx, 0), yxc.CodeGuarded)
	wantCode(t, p.leaderRemote.StopDistribution(ctx), yxc.CodeGuarded)
	var many []string
	for i := range maxClientChanges + 1 {
		many = append(many, fmt.Sprintf("192.0.2.%d", i+1))
	}
	for name, info := range map[string]yxc.ServerInfo{
		"zone":     {GroupID: group, Zone: yxc.Zone3, Change: yxc.AddClients},
		"group ID": {GroupID: "short", Zone: yxc.ZoneMain, Change: yxc.AddClients},
		"change":   {GroupID: group, Zone: yxc.ZoneMain},
		"clients":  {GroupID: group, Zone: yxc.ZoneMain, Change: yxc.AddClients, Clients: many},
	} {
		if code := yxc.ErrorCode(p.leaderRemote.SetServerInfo(ctx, info)); code != yxc.CodeInvalidParameter {
			t.Errorf("%s: code %d", name, code)
		}
	}
	for name, info := range map[string]yxc.ClientInfo{
		// Zone 2 of the RX-S602 has no mc_link.
		"zone":     {GroupID: group, Zones: []string{yxc.Zone2}},
		"no zone":  {GroupID: group},
		"group ID": {GroupID: "short", Zones: []string{yxc.ZoneMain}},
	} {
		if code := yxc.ErrorCode(p.clientRemote.SetClientInfo(ctx, info)); code != yxc.CodeInvalidParameter {
			t.Errorf("%s: code %d", name, code)
		}
	}
	must(t, p.link(t, yxc.ZoneMain))
	server := yxc.ServerInfo{GroupID: yxc.NewGroupID(), Zone: yxc.ZoneMain, Change: yxc.AddClients}
	wantCode(t, p.leaderRemote.SetServerInfo(ctx, server), yxc.CodeGuarded)
	wantCode(t, p.clientRemote.SetServerInfo(ctx, server), yxc.CodeGuarded)
	wantCode(t, p.leaderRemote.SetClientInfo(ctx, yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}}), yxc.CodeGuarded)
	must(t, p.leaderRemote.SetGroupName(ctx, "Downstairs"))
	info, err := p.leaderRemote.GetDistributionInfo(ctx)
	must(t, err)
	if info.GroupName != "Downstairs" {
		t.Errorf("group name %q", info.GroupName)
	}
}

func TestLinkOfUnlinkableInput(t *testing.T) {
	p := newPair(t, Options{})
	must(t, p.leaderRemote.SetInput(t.Context(), yxc.ZoneMain, "airplay", ""))
	wantCode(t, p.link(t, yxc.ZoneMain), yxc.CodeGuarded)
}

func TestLinkWithoutClients(t *testing.T) {
	p := newPair(t, Options{})
	ctx := t.Context()
	must(t, p.leaderRemote.SetServerInfo(ctx, yxc.ServerInfo{GroupID: group, Change: yxc.AddClients, Clients: []string{p.client.Addr(), "192.0.2.1", "nonsense"}}))
	must(t, p.leaderRemote.StartDistribution(ctx, 0))
	if got := p.leader.State().Link.Role; got != yxc.RoleNone {
		t.Errorf("the leader has role %q, but no client was ready", got)
	}
}
