package sim

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func TestNewRejectsBadOptions(t *testing.T) {
	for name, options := range map[string]Options{
		"fixture":   {Fixture: "nope"},
		"device ID": {Fixture: RXA6A, DeviceID: "xyz"},
		"speed":     {Fixture: RXA6A, Speed: -1},
		"address":   {Fixture: RXA6A, Addr: "0.0.0.0:0"},
		"port":      {Fixture: RXA6A, Addr: "127.0.0.1:nope"},
		"SSDP":      {Fixture: RXA6A, SSDP: "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			if r, err := New(options); err == nil {
				r.Close()
				t.Error("no error")
			}
		})
	}
}

func TestIdentity(t *testing.T) {
	r, c := start(t, Options{Fixture: RXS602, Name: "Kitchen", DeviceID: "00A0DE00BEEF",
		ZoneNames: map[string]string{yxc.Zone2: "Garden"}})
	info, err := c.GetDeviceInfo(t.Context())
	must(t, err)
	if info.DeviceID != "00a0de00beef" || info.DeviceID != r.DeviceID() || info.Model != "RX-S602" {
		t.Errorf("device information: %+v", info)
	}
	features, err := c.GetFeatures(t.Context())
	must(t, err)
	if len(features.Zones) != 2 || !features.IsNetUSB(yxc.InputServer) {
		t.Error("the features are not those of the fixture")
	}
	names, err := c.GetNames(t.Context())
	must(t, err)
	if names.Zone(yxc.Zone2) != "Garden" || names.Input("hdmi1") != "HDMI1" || names.Input("net_radio") != "Net Radio" ||
		names.SoundProgram("cellar_club") != "Cellar Club" {
		t.Errorf("names: %+v", names)
	}
	network, err := c.GetNetworkStatus(t.Context())
	must(t, err)
	if network.Name != "Kitchen" || network.IPAddress != r.Host() {
		t.Errorf("network status: %+v", network)
	}
	location, err := c.GetLocationInfo(t.Context())
	must(t, err)
	if !location.Zones[yxc.Zone2] || location.Zones[yxc.Zone3] {
		t.Errorf("location: %+v", location)
	}
}

func TestPower(t *testing.T) {
	r, err := New(Options{Fixture: RXA6A, PowerOnDelay: 300 * time.Millisecond})
	must(t, err)
	defer r.Close()
	c := yxc.New(r.Addr())
	wantCode(t, c.SetVolume(t.Context(), yxc.ZoneMain, 50), yxc.CodeGuarded)
	must(t, c.SetPower(t.Context(), yxc.ZoneMain, true))
	status, err := c.GetStatus(t.Context(), yxc.ZoneMain)
	must(t, err)
	if status.IsOn() {
		t.Error("the zone was on right away")
	}
	eventually(t, "Main is on, although somebody keeps asking", func() bool {
		must(t, c.SetPower(t.Context(), yxc.ZoneMain, true))
		return r.State().Zone(yxc.ZoneMain).On
	})
	must(t, c.SetVolume(t.Context(), yxc.ZoneMain, 50))
	must(t, c.SetPower(t.Context(), yxc.ZoneMain, false))
	must(t, c.SetPower(t.Context(), yxc.ZoneMain, true))
	must(t, c.SetPower(t.Context(), yxc.ZoneMain, false))
	time.Sleep(400 * time.Millisecond)
	if r.State().Zone(yxc.ZoneMain).On {
		t.Error("turning the zone off didn't end waking up")
	}
}

func TestSleepTimer(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A, Speed: 15_000})
	wantCode(t, c.SetSleep(t.Context(), yxc.ZoneMain, 31), yxc.CodeInvalidParameter)
	must(t, c.SetSleep(t.Context(), yxc.ZoneMain, 120))
	if got := r.State().Zone(yxc.ZoneMain).Sleep; got != 120 {
		t.Errorf("sleep is %d", got)
	}
	eventually(t, "Main sleeps", func() bool { return !r.State().Zone(yxc.ZoneMain).On })
	if got := r.State().Zone(yxc.ZoneMain).Sleep; got != 0 {
		t.Errorf("sleep is still %d", got)
	}
}

func TestVolume(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	ctx := t.Context()
	r.SetMaxVolume(yxc.ZoneMain, 100)
	must(t, c.SetVolume(ctx, yxc.ZoneMain, 100))
	wantCode(t, c.SetVolume(ctx, yxc.ZoneMain, 101), yxc.CodeInvalidParameter)
	wantCode(t, c.SetVolume(ctx, yxc.ZoneMain, -1), yxc.CodeInvalidParameter)
	if got := r.State().Zone(yxc.ZoneMain).Volume; got != 100 {
		t.Errorf("volume is %d", got)
	}
	r.SetMaxVolume(yxc.ZoneMain, 80)
	status, err := c.GetStatus(ctx, yxc.ZoneMain)
	must(t, err)
	if *status.Volume != 80 || *status.MaxVolume != 80 || status.ActualVolume.Value != -40.5 {
		t.Errorf("status: volume %d of %d, %v dB", *status.Volume, *status.MaxVolume, status.ActualVolume.Value)
	}
	must(t, c.SetMute(ctx, yxc.ZoneMain, true))
	if !r.State().Zone(yxc.ZoneMain).Mute {
		t.Error("not muted")
	}
	r.SetFixedVolume(yxc.ZoneMain, true)
	wantCode(t, c.SetVolume(ctx, yxc.ZoneMain, 10), yxc.CodeGuarded)
	wantCode(t, c.SetMute(ctx, yxc.ZoneMain, false), yxc.CodeGuarded)
	status, err = c.GetStatus(ctx, yxc.ZoneMain)
	must(t, err)
	if !status.VolumeDisabled() || !status.MuteDisabled() {
		t.Error("the flags don't show the fixed volume")
	}
	status, err = c.GetStatus(ctx, yxc.Zone4)
	must(t, err)
	if status.Volume != nil || status.Mute != nil {
		t.Error("Zone 4 has a volume")
	}
	r.SetPowerByRemote(yxc.Zone4, true)
	wantCode(t, c.SetVolume(ctx, yxc.Zone4, 10), yxc.CodeInvalidRequest)
}

func TestRawVolumeRequests(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXA6A})
	for _, step := range []struct {
		query  string
		volume int
	}{
		{"volume=up", defaultVolume + 1},
		{"volume=down&step=5", defaultVolume - 4},
		{"volume=down&step=500", 0},
		{"volume=up&step=500", 161},
		{"volume=up&step=0", 161},
		{"volume=loud", 161},
	} {
		getRaw(t, r, "main/setVolume?"+step.query)
		if got := r.State().Zone(yxc.ZoneMain).Volume; got != step.volume {
			t.Errorf("after %s the volume is %d, want %d", step.query, got, step.volume)
		}
	}
}

func getRaw(t *testing.T, r *Receiver, endpoint string) {
	t.Helper()
	res, err := http.Get("http://" + r.Addr() + controlPath + endpoint)
	must(t, err)
	must(t, res.Body.Close())
}

func TestInputsPerZone(t *testing.T) {
	ctx := t.Context()
	a, ca := start(t, Options{Fixture: RXA6A})
	a.SetPowerByRemote(yxc.Zone4, true)
	must(t, ca.SetInput(ctx, yxc.Zone4, "hdmi2", ""))
	wantCode(t, ca.SetInput(ctx, yxc.Zone4, yxc.InputServer, ""), yxc.CodeInvalidParameter)
	wantCode(t, ca.SetInput(ctx, yxc.ZoneMain, yxc.InputMainSync, ""), yxc.CodeInvalidParameter)
	wantCode(t, ca.SetInput(ctx, yxc.ZoneMain, "hdmi1", "nonsense"), yxc.CodeInvalidParameter)
	must(t, ca.PrepareInputChange(ctx, yxc.ZoneMain, "hdmi3"))
	wantCode(t, ca.PrepareInputChange(ctx, yxc.ZoneMain, "hdmi9"), yxc.CodeInvalidParameter)
	wantInput(t, a, yxc.ZoneMain, "hdmi1")

	s, cs := start(t, Options{Fixture: RXS602})
	s.SetPowerByRemote(yxc.Zone2, true)
	must(t, cs.SetInput(ctx, yxc.Zone2, "aux", ""))
	wantCode(t, cs.SetInput(ctx, yxc.Zone2, yxc.InputServer, ""), yxc.CodeInvalidParameter)
	wantCode(t, cs.SetInput(ctx, yxc.Zone3, "aux", ""), yxc.CodeInvalidRequest)
}

func TestNetworkInputsMoveTogether(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	ctx := t.Context()
	r.SetPowerByRemote(yxc.Zone2, true)
	r.SetPowerByRemote(yxc.Zone3, true)
	must(t, c.SetInput(ctx, yxc.ZoneMain, "spotify", ""))
	must(t, c.SetInput(ctx, yxc.Zone2, "hdmi2", ""))
	must(t, c.SetInput(ctx, yxc.Zone3, yxc.InputServer, yxc.ModeNoAutoplay))
	wantInput(t, r, yxc.ZoneMain, yxc.InputServer)
	wantInput(t, r, yxc.Zone2, "hdmi2")
	wantInput(t, r, yxc.Zone3, yxc.InputServer)
	must(t, c.SetInput(ctx, yxc.Zone3, "tuner", ""))
	wantInput(t, r, yxc.ZoneMain, yxc.InputServer)
}

func TestMainSyncFollowsMain(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	ctx := t.Context()
	r.SetPowerByRemote(yxc.Zone2, true)
	must(t, c.SetInput(ctx, yxc.Zone2, yxc.InputMainSync, ""))
	wantHears(t, r, yxc.Zone2, "input:hdmi1")
	r.PlayByOtherApp(yxc.ZoneMain, "spotify", "Song", time.Hour)
	wantHears(t, r, yxc.Zone2, "Song")
	wantInput(t, r, yxc.Zone2, yxc.InputMainSync)
	must(t, c.SetPower(ctx, yxc.ZoneMain, false))
	wantHears(t, r, yxc.Zone2, "")
	if got := r.State().Player.Playback; got != "stop" {
		t.Errorf("the player goes on with %q for nobody", got)
	}
}

func TestPartyMode(t *testing.T) {
	r, c := start(t, Options{Fixture: RXS602})
	ctx := t.Context()
	r.SetInputByRemote(yxc.Zone2, "aux")
	r.SetPowerByRemote(yxc.Zone2, false)
	wantCode(t, c.SetPartyMute(ctx, true), yxc.CodeGuarded)
	must(t, c.SetPartyMode(ctx, true))
	r.PlayByOtherApp(yxc.ZoneMain, "airplay", "Song", time.Hour)
	wantHears(t, r, yxc.Zone2, "Song")
	wantInput(t, r, yxc.Zone2, "airplay")
	wantCode(t, c.SetInput(ctx, yxc.Zone2, "aux", ""), yxc.CodeGuarded)
	status, err := c.GetFuncStatus(ctx)
	must(t, err)
	if !*status.PartyMode {
		t.Error("party mode isn't reported")
	}
	must(t, c.StepPartyVolume(ctx, true))
	must(t, c.SetPartyMute(ctx, true))
	for _, z := range r.State().Zones {
		if z.Volume != defaultVolume+1 || !z.Mute {
			t.Errorf("%s: volume %d, mute %v", z.ID, z.Volume, z.Mute)
		}
	}
	must(t, c.SetPartyMode(ctx, false))
	if z := r.State().Zone(yxc.Zone2); z.On || z.Input != "aux" {
		t.Errorf("after party mode: %+v", z)
	}
	r.SetPartyModeByRemote(true)
	if !r.State().PartyMode {
		t.Error("the remote control didn't start party mode")
	}
}

func TestPartyModeWakesZones(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A, PowerOnDelay: time.Millisecond})
	must(t, c.SetPartyMode(t.Context(), true))
	eventually(t, "Zones 2 and 3 are on", func() bool {
		s := r.State()
		return s.Zone(yxc.Zone2).On && s.Zone(yxc.Zone3).On
	})
	if r.State().Zone(yxc.Zone4).On {
		t.Error("Zone 4 is on, too")
	}
	r.SetPartyModeByRemote(false)
	if s := r.State(); s.Zone(yxc.Zone2).On || s.Zone(yxc.Zone3).On || !s.Zone(yxc.ZoneMain).On {
		t.Errorf("after party mode: %+v", s.Zones)
	}
}

func TestCloseWaitsForAnswers(t *testing.T) {
	r, err := New(Options{Fixture: RXS602, Quirks: Quirks{Delay: time.Hour}})
	must(t, err)
	failed := make(chan error, 1)
	go func() {
		_, err := yxc.New(r.Addr()).GetStatus(t.Context(), yxc.ZoneMain)
		failed <- err
	}()
	eventually(t, "the request is there", func() bool { return r.State().MaxParallel == 1 })
	r.Close()
	lan.mu.Lock()
	parallel := r.parallel
	lan.mu.Unlock()
	if parallel != 0 {
		t.Errorf("%d requests go on after Close", parallel)
	}
	if err := <-failed; !errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("got %v", err)
	}
}

func TestPartyModeLeavesZone4OnHDMI(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	r.SetInputByRemote(yxc.Zone4, "hdmi2")
	must(t, c.SetPartyMode(t.Context(), true))
	wantHears(t, r, yxc.Zone4, "input:hdmi1")
	must(t, c.SetInput(t.Context(), yxc.ZoneMain, "phono", ""))
	wantHears(t, r, yxc.Zone4, "input:hdmi2")
}

func TestScenes(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	must(t, c.RecallScene(t.Context(), yxc.Zone2, 2))
	if z := r.State().Zone(yxc.Zone2); !z.On || z.Input != "hdmi2" {
		t.Errorf("the scene set %+v", z)
	}
	wantCode(t, c.RecallScene(t.Context(), yxc.Zone2, 9), yxc.CodeInvalidParameter)
}

func TestSoundSettings(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	ctx, zone := t.Context(), yxc.ZoneMain
	r.SetPowerByRemote(yxc.Zone2, true)
	five := 5
	must(t, errors.Join(
		c.SetSoundProgram(ctx, zone, "drama"),
		c.SetSurroundAI(ctx, zone, true),
		c.SetPureDirect(ctx, zone, true),
		c.SetEnhancer(ctx, zone, true),
		c.SetExtraBass(ctx, zone, true),
		c.SetAdaptiveDRC(ctx, zone, true),
		c.SetDialogueLevel(ctx, zone, 3),
		c.SetDialogueLift(ctx, zone, 5),
		c.SetSubwooferVolume(ctx, zone, -12),
		c.SetToneControl(ctx, zone, yxc.ToneControl{Bass: &five}),
		c.SetSurroundDecoderType(ctx, zone, "auto"),
		c.SetSurroundDecoderType(ctx, zone, "toggle"),
		c.SetLinkControl(ctx, zone, "speed"),
		c.SetLinkAudioDelay(ctx, zone, "lip_sync"),
		c.ControlCursor(ctx, zone, "up"),
		c.ControlMenu(ctx, zone, "home"),
		c.SetBalance(ctx, yxc.Zone2, -20),
		c.SetMono(ctx, yxc.Zone2, true),
		c.SetToneControl(ctx, yxc.Zone2, yxc.ToneControl{Mode: "bypass"}),
	))
	s, err := c.GetStatus(ctx, zone)
	must(t, err)
	if s.SoundProgram != "drama" || !*s.SurroundAI || !*s.PureDirect || !*s.Enhancer || !*s.ExtraBass ||
		!*s.AdaptiveDRC || *s.DialogueLevel != 3 || *s.DialogueLift != 5 || *s.SubwooferVolume != -12 ||
		s.ToneControl.Bass != 5 || s.ToneControl.Treble != 0 || s.SurroundDecoderType != "dolby_surround" ||
		s.LinkControl != "speed" || s.LinkAudioDelay != "lip_sync" || s.Mono != nil {
		t.Errorf("status of Main: %+v", s)
	}
	s, err = c.GetStatus(ctx, yxc.Zone2)
	must(t, err)
	if *s.Balance != -20 || !*s.Mono || s.ToneControl.Mode != "bypass" {
		t.Errorf("status of Zone 2: %+v", s)
	}
	thirteen := 13
	wantCode(t, c.SetSoundProgram(ctx, zone, "polka"), yxc.CodeInvalidParameter)
	wantCode(t, c.SetDialogueLevel(ctx, zone, 4), yxc.CodeInvalidParameter)
	wantCode(t, c.SetToneControl(ctx, zone, yxc.ToneControl{Treble: &thirteen}), yxc.CodeInvalidParameter)
	wantCode(t, c.SetToneControl(ctx, zone, yxc.ToneControl{Mode: "auto"}), yxc.CodeInvalidParameter)
	wantCode(t, c.SetMono(ctx, zone, true), yxc.CodeInvalidRequest)
	wantCode(t, c.ControlCursor(ctx, zone, "sideways"), yxc.CodeInvalidParameter)
	programs, err := c.GetSoundPrograms(ctx, zone)
	must(t, err)
	if !slices.Contains(programs, "munich") {
		t.Errorf("sound programs: %v", programs)
	}
}

func TestRawRequests(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602})
	for _, test := range []struct {
		request string
		code    yxc.Code
	}{
		{"main/setPower?power=toggle", 0},
		{"main/setPower?power=toggle", 0},
		{"main/setPower?power=maybe", yxc.CodeInvalidParameter},
		{"main/setMute?enable=1", yxc.CodeInvalidParameter},
		{"system/setPartyMode?enable=1", yxc.CodeInvalidParameter},
		{"system/setPartyVolume?volume=5", yxc.CodeInvalidParameter},
		{"system/setPartyVolume?volume=up", yxc.CodeGuarded},
		{"system/setPartyMute", yxc.CodeInvalidParameter},
		{"system/getNameText?id=main", 0},
		{"system/getNameText?id=tuner", 0},
		{"system/getNameText?id=nothing", yxc.CodeInvalidParameter},
		{"netusb/setPlayback?playback=dance", yxc.CodeInvalidParameter},
		{"netusb/recallPreset?num=1", yxc.CodeInvalidParameter},
		{"netusb/storePreset?num=0", yxc.CodeInvalidParameter},
		{"netusb/setListControl?list_id=other&type=return", yxc.CodeInvalidParameter},
		{"netusb/getMcPlaylist?bank=6&index=0", yxc.CodeInvalidParameter},
		{"tuner/getPresetInfo?band=fm", yxc.CodeInvalidParameter},
		{"tuner/setFreq?band=fm&tuning=sideways", yxc.CodeInvalidParameter},
		{"tuner/setFreq?band=dab&tuning=up", yxc.CodeInvalidParameter},
		{"tuner/switchPreset?dir=up", yxc.CodeInvalidParameter},
		{"tuner/storePreset?num=41", yxc.CodeInvalidParameter},
		{"dist/startDistribution", yxc.CodeInvalidParameter},
	} {
		getRaw(t, r, test.request)
		calls := r.Calls()
		if got := calls[len(calls)-1].Code; got != int(test.code) {
			t.Errorf("%s answered %d, want %d", test.request, got, test.code)
		}
	}
	if !r.State().Zone(yxc.ZoneMain).On {
		t.Error("two toggles didn't turn Main on again")
	}
}

func TestDecoderToggleWrapsAround(t *testing.T) {
	values := []string{"toggle", "a", "b"}
	if got := nextChoice(values, "b"); got != "a" {
		t.Errorf("after the last comes %q", got)
	}
}

func TestRequestsThatDontExist(t *testing.T) {
	r, c := start(t, Options{Fixture: RXS602})
	getRaw(t, r, "main/makeCoffee")
	getRaw(t, r, "dist/setServerInfo")
	getRaw(t, r, "nowhere")
	for _, call := range r.Calls() {
		if call.Code != int(yxc.CodeInvalidRequest) {
			t.Errorf("%s answered %d", call.Endpoint, call.Code)
		}
	}
	_, err := c.GetSignalInfo(t.Context(), yxc.Zone2)
	wantCode(t, err, yxc.CodeInvalidRequest)
	res, err := http.Get("http://" + r.Addr() + "/nothing")
	must(t, err)
	must(t, res.Body.Close())
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("status %d", res.StatusCode)
	}
}

func TestQuirksOfTheConnection(t *testing.T) {
	r, c := start(t, Options{Fixture: RXS602})
	ctx := t.Context()
	r.Refuse("main/setVolume", yxc.CodeInternalError, 1)
	wantCode(t, c.SetVolume(ctx, yxc.ZoneMain, 40), yxc.CodeInternalError)
	must(t, c.SetVolume(ctx, yxc.ZoneMain, 40))
	calls := r.CallsTo("main/setVolume")
	if len(calls) != 2 || calls[0].Code != 2 || calls[1].Query.Get("volume") != "40" {
		t.Errorf("calls: %+v", calls)
	}
	r.ForgetCalls()
	if len(r.Calls()) != 0 {
		t.Error("the calls weren't forgotten")
	}

	r.ChangeQuirks(func(q *Quirks) { q.Delay = time.Minute })
	slow := yxc.New(r.Addr(), yxc.WithTimeout(20*time.Millisecond))
	if _, err := slow.GetStatus(ctx, yxc.ZoneMain); !errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("slow receiver: %v", err)
	}
	r.ChangeQuirks(func(q *Quirks) { q.Delay = 0 })

	r.SetOffline(true)
	if _, err := c.GetStatus(ctx, yxc.ZoneMain); !errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("offline receiver: %v", err)
	}
	r.SetOffline(false)
	if _, err := c.GetStatus(ctx, yxc.ZoneMain); err != nil {
		t.Errorf("receiver that came back: %v", err)
	}
}

func TestMaxParallelShowsOverlappingRequests(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602, Quirks: Quirks{Delay: 200 * time.Millisecond}})
	done := make(chan struct{})
	for range 2 {
		go func() {
			defer func() { done <- struct{}{} }()
			_, _ = yxc.New(r.Addr()).GetStatus(t.Context(), yxc.ZoneMain)
		}()
	}
	<-done
	<-done
	if got := r.State().MaxParallel; got != 2 {
		t.Errorf("MaxParallel is %d", got)
	}
}

// Receivers go on with what somebody asked for, also if nobody waits for the answer.
func TestMaxParallelCountsRequestsThatWereCutOff(t *testing.T) {
	r, c := start(t, Options{Fixture: RXS602, Quirks: Quirks{Delay: 500 * time.Millisecond}})
	hasty := yxc.New(r.Addr(), yxc.WithTimeout(100*time.Millisecond))
	if err := hasty.SetVolume(t.Context(), yxc.ZoneMain, 40); !errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("got %v", err)
	}
	_, err := c.GetStatus(t.Context(), yxc.ZoneMain)
	must(t, err)
	if got := r.State().MaxParallel; got != 2 {
		t.Errorf("MaxParallel is %d", got)
	}
	if got := r.State().Zone(yxc.ZoneMain).Volume; got != 40 {
		t.Errorf("the volume is %d", got)
	}
}

func TestCallLogStaysBounded(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602})
	r.do(func() {
		for range maxCalls + 1 {
			r.logCall(Call{})
		}
	})
	if got := len(r.Calls()); got > maxCalls || got < maxCalls/2 {
		t.Errorf("%d calls are kept", got)
	}
}

func TestRemotePanicsOnMistakes(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXS602})
	for name, f := range map[string]func(){
		"zone":  func() { r.SetPowerByRemote("zone9", true) },
		"input": func() { r.SetInputByRemote(yxc.Zone2, yxc.InputServer) },
		"app":   func() { r.PlayByOtherApp(yxc.ZoneMain, "hdmi1", "", 0) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if text, _ := recover().(string); !strings.HasPrefix(text, "sim: ") {
					t.Error("no panic")
				}
			}()
			f()
		})
	}
	if !r.State().Zone(yxc.ZoneMain).On {
		t.Error("the receiver is stuck after a panic")
	}
}
