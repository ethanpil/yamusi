package yxc

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "sim", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func features(t *testing.T, name string) *Features {
	t.Helper()
	f, err := newReceiver(t, string(fixture(t, name+".features.json"))).GetFeatures(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFeaturesOfA6A(t *testing.T) {
	f := features(t, "rx-a6a")
	if len(f.Zones) != 4 || f.System.ZoneCount != 4 || len(f.System.Inputs) != 32 {
		t.Fatalf("%d zones, %d inputs", len(f.Zones), len(f.System.Inputs))
	}
	main, ok := f.Zone(ZoneMain)
	if !ok || !main.HasFunc(FuncSurroundAI) || !main.HasFunc("auro_matic_strength") || !main.HasInput(InputServer) {
		t.Errorf("main = %+v", main)
	}
	if r, ok := main.Range(FuncVolume); !ok || r != (Range{ID: "volume", Max: 161, Step: 1}) {
		t.Errorf("volume range = %+v", r)
	}
	if r, _ := main.Range("actual_volume_db"); r.Min != -80.5 || r.Step != 0.5 {
		t.Errorf("dB range = %+v", r)
	}
	if _, ok := main.Range(FuncBalance); ok {
		t.Error("main has no balance")
	}
	if f.ZoneHasFunc(Zone4, FuncVolume) || !f.ZoneHasFunc(Zone4, FuncPower) || f.ZoneHasFunc("zone5", FuncPower) {
		t.Error("wrong functions for zone4 or zone5")
	}
	if !f.IsNetUSB(InputServer) || !f.IsNetUSB("bluetooth") || f.IsNetUSB(InputTuner) || f.IsNetUSB("nonsense") {
		t.Error("wrong inputs use the network player")
	}
	if input, _ := f.Input(InputMCLink); input.Linkable || !input.Renamable {
		t.Errorf("mc_link = %+v", input)
	}
	if !f.HasFunc(FuncPartyMode) || !f.HasFunc("works_with_sonos") {
		t.Error("system functions are missing")
	}
	if !f.Distribution.CanServe(Zone2) || f.Distribution.CanServe(Zone3) || f.Distribution.MaxClients() != 19 {
		t.Errorf("distribution = %+v", f.Distribution)
	}
	if r, _ := f.Tuner.Range(BandFM); r.Step != 200 || f.Tuner.Preset.Type != BandCommon {
		t.Errorf("tuner = %+v", f.Tuner)
	}
	if f.NetUSB.MCPlaylist.Count != 5 || f.NetUSB.Recent.Count != 40 {
		t.Errorf("netusb = %+v", f.NetUSB)
	}
	again, err := ParseFeatures(f.Raw)
	if err != nil || !reflect.DeepEqual(again, f) {
		t.Errorf("reading the stored report again gives something else: %v", err)
	}
}

func TestFeaturesOfS602(t *testing.T) {
	f := features(t, "rx-s602")
	zone2, _ := f.Zone(Zone2)
	if zone2.HasInput(InputServer) || !zone2.HasInput(InputTuner) || zone2.ZoneB {
		t.Errorf("zone2 = %+v", zone2)
	}
	if got := f.Distribution.ZonesThatServe(); len(got) != 1 || got[0] != ZoneMain {
		t.Errorf("zones that serve = %v", got)
	}
	a6a := features(t, "rx-a6a")
	if !f.Distribution.CanLead(&a6a.Distribution) {
		t.Error("the S602 can lead the A6A")
	}
}

func TestDistributionDefaults(t *testing.T) {
	var old DistributionFeatures
	if !old.CanServe(ZoneMain) || old.CanServe(Zone2) || old.MaxClients() != 9 || !old.CanLead(&old) {
		t.Error("wrong defaults for old firmware")
	}
	recent := DistributionFeatures{Version: 2.04, CompatibleClients: []int{2}}
	if recent.CanLead(&old) || old.CanLead(&recent) || !recent.CanLead(&recent) {
		t.Error("old and recent firmware can't be linked")
	}
}

func TestDeviceInfo(t *testing.T) {
	info, err := newReceiver(t, string(fixture(t, "rx-a6a.device.json"))).GetDeviceInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := DeviceInfo{
		Model: "RX-A6A", DeviceID: "00a0de0000a6", Destination: "U", Firmware: 2.27, APIVersion: 2.17,
		NetModuleGeneration: 2, NetModuleVersion: "2503", CategoryCode: 1, OperationMode: "normal",
	}
	if *info != want {
		t.Errorf("info = %+v", info)
	}
}

func TestStatus(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"power":"on","sleep":30,"volume":81,"mute":false,"max_volume":161,
		"input":"hdmi2","distribution_enable":true,"tone_control":{"mode":"manual","bass":0,"treble":-2},
		"dialogue_level":3,"link_control":"standard","disable_flags":1,
		"actual_volume":{"mode":"db","value":-40.0,"unit":"dB"},"party_enable":false}`)
	s, err := r.GetStatus(t.Context(), ZoneMain)
	if err != nil {
		t.Fatal(err)
	}
	if !s.IsOn() || *s.Volume != 81 || *s.Mute || s.Input != "hdmi2" || s.ToneControl.Treble != -2 ||
		s.ActualVolume.Value != -40 || *s.PartyEnable || !s.VolumeDisabled() || s.MuteDisabled() {
		t.Errorf("status = %+v", s)
	}
	if s.Balance != nil || s.PureDirect != nil {
		t.Error("settings that weren't reported must be nil")
	}
}

func TestOddStatus(t *testing.T) {
	// Text for numbers and the reverse, wrong types, null, a duplicate, a raw line break, and
	// broken UTF-8.
	r := newReceiver(t, "\ufeff{\"response_code\":\"0\",\"power\":\"on\",\"volume\":\"40\",\"mute\":1,"+
		"\"max_volume\":\"loud\",\"input\":7,\"input_text\":\"Caf\xc3\nBar\",\"tone_control\":[],\"balance\":null,"+
		"\"enhancer\":\"on\",\"pure_direct\":\"auto\",\"sleep\":30.0,\"sleep\":60,\"actual_volume\":5}\x00")
	s, err := r.GetStatus(t.Context(), ZoneMain)
	if err != nil {
		t.Fatal(err)
	}
	if *s.Volume != 40 || !*s.Mute || s.Input != "7" || !*s.Enhancer || s.Sleep != 60 {
		t.Errorf("status = %s", mustJSON(t, s))
	}
	if s.InputText != "Caf\uFFFD Bar" {
		t.Errorf("text = %q", s.InputText)
	}
	if s.MaxVolume != nil || s.ToneControl != nil || s.Balance != nil || s.PureDirect != nil || s.ActualVolume != nil {
		t.Error("values that make no sense must stay nil")
	}
}

// Receivers cut texts without regard for characters, also between the two halves of an escaped emoji.
func TestHalfAnEscapedCharacter(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"input":"server","track":"Party \ud83c","artist":"\udf89 Band",`+
		`"album":"\ud83c\udf89","unknown \ud83c":["\ud83c"],"play_time":7}`)
	info, err := r.GetPlayInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if info.Track != "Party \uFFFD" || info.Artist != "\uFFFD Band" || info.Album != "\U0001F389" || info.PlayTime != 7 {
		t.Errorf("play info = %+v", info)
	}
	event, err := ParseEvent([]byte(`{"device_id":"00A0DE0000A6","netusb":{"play_message":"\ud83c","play_time":7}}`))
	if err != nil || event.NetUSB.PlayMessage != "\uFFFD" || *event.NetUSB.PlayTime != 7 {
		t.Errorf("event = %+v, %v", event, err)
	}
}

func TestZoneAnswers(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"audio":{"error":0,"format":"FLAC","fs":"192 kHz","bit":"24 bit"},
		"sound_program_list":["munich","straight"]}`)
	signal, err := r.GetSignalInfo(t.Context(), ZoneMain)
	if err != nil || signal.Audio.Format != "FLAC" || signal.Audio.SampleRate != "192 kHz" || signal.Audio.BitDepth != "24 bit" {
		t.Errorf("signal = %+v, %v", signal, err)
	}
	programs, err := r.GetSoundPrograms(t.Context(), ZoneMain)
	if err != nil || len(programs) != 2 || r.uri != "main/getSoundProgramList" {
		t.Errorf("programs = %v, %v", programs, err)
	}
}

func TestSystemAnswers(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"party_mode":true,"speaker_pattern":1,
		"zone_list":[{"id":"main","text":"Living Room"}],"input_list":[{"id":"hdmi1","text":"BD Player"}],
		"sound_program_list":[{"id":"munich","text":"Hall in Munich"}]}`)
	status, err := r.GetFuncStatus(t.Context())
	if err != nil || !*status.PartyMode || *status.SpeakerPattern != 1 || status.HDMIOut1 != nil {
		t.Errorf("func status = %+v, %v", status, err)
	}
	names, err := r.GetNames(t.Context())
	if err != nil || names.Zone(ZoneMain) != "Living Room" || names.Input("hdmi1") != "BD Player" ||
		names.SoundProgram("munich") != "Hall in Munich" || names.Zone(Zone2) != "" {
		t.Errorf("names = %+v, %v", names, err)
	}
	r = newReceiver(t, `{"response_code":0,"id":"9A","name":"Home","zone_list":{"main":true,"zone2":false},
		"stereo_pair_status":"none"}`)
	location, err := r.GetLocationInfo(t.Context())
	if err != nil || location.Name != "Home" || !location.Zones[ZoneMain] || location.Zones[Zone2] {
		t.Errorf("location = %+v, %v", location, err)
	}
}

func TestNetworkStatusKeepsSecretsOut(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"network_name":"AVR","connection":"wireless_lan","ip_address":"192.0.2.1",
		"wireless_lan":{"ssid":"x","key":"hunter2","ch":6,"strength":88},"airplay_pin":"hunter2"}`)
	status, err := r.GetNetworkStatus(t.Context())
	if err != nil || status.IPAddress != "192.0.2.1" || status.WiFi.Strength != 88 {
		t.Errorf("status = %+v, %v", status, err)
	}
	if bytes.Contains([]byte(mustJSON(t, status)), []byte("hunter2")) {
		t.Error("a secret got through")
	}
}

func TestTunerAnswers(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"preset_info":[{"band":"unknown","number":0},
		{"band":"fm","number":87500,"text":"BBC1 "}]}`)
	presets, err := r.GetTunerPresets(t.Context(), BandCommon)
	if err != nil || len(presets) != 1 || presets[0] != (TunerPreset{Num: 2, Band: "fm", Frequency: 87500, Text: "BBC1"}) {
		t.Errorf("presets = %+v, %v", presets, err)
	}
	if r.uri != "tuner/getPresetInfo?band=common" {
		t.Errorf("sent %s", r.uri)
	}
	r = newReceiver(t, `{"response_code":0,"band":"dab","fm":{"preset":0,"freq":87500,"tuned":true},
		"dab":{"preset":10,"id":10000,"status":"ready","freq":225648,"service_label":"BBC Radio 1"}}`)
	info, err := r.GetTunerPlayInfo(t.Context())
	if err != nil || info.AM != nil || !info.FM.Tuned || info.DAB.Preset != 10 || info.DAB.ServiceLabel != "BBC Radio 1" {
		t.Errorf("play info = %s, %v", mustJSON(t, info), err)
	}
}

func TestPlayInfo(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"input":"server","playback":"play","play_time":200,"total_time":314,
		"artist":"A","albumart_url":"/art.jpg","albumart_id":18,"attribute":16777239}`)
	info, err := r.GetPlayInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !info.Can(CanPlay|CanPause|CanLink) || info.Can(CanPrevious) || !info.Can(CanNext) {
		t.Errorf("attribute = %b", info.Attribute)
	}
	position, known := info.Position()
	duration, long := info.Duration()
	if position != 200*time.Second || !known || duration != 314*time.Second || !long {
		t.Errorf("position %v, duration %v", position, duration)
	}
	for _, answer := range []string{`{"response_code":0}`, `{"response_code":0,"play_time":-60000}`} {
		info, err := newReceiver(t, answer).GetPlayInfo(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, known := info.Position(); known {
			t.Errorf("%s: position is known", answer)
		}
		if _, known := info.Duration(); known {
			t.Errorf("%s: duration is known", answer)
		}
	}
}

func TestAttributeUsesAll32Bits(t *testing.T) {
	// An RX-A8A reports this for TIDAL.
	info, err := newReceiver(t, `{"response_code":0,"input":"tidal","playback":"play","attribute":3439337887}`).GetPlayInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !info.Can(CanPlay|CanStop|CanPause|CanPrevious|CanNext|CanLink) || info.Can(IsPushed) {
		t.Errorf("attribute = %b", info.Attribute)
	}
}

func TestNetUSBLists(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,
		"preset_info":[{"input":"net_radio","text":"Jazz"},{"input":"unknown","text":""},{"input":"pandora","text":"Queen"}],
		"recent_info":[{"input":"unknown"},{"input":"server","text":"Song","albumart_url":"http://a.example/1.jpg","play_count":3}],
		"name_list":["Dinner","Party "]}`)
	presets, err := r.GetPresets(t.Context())
	if err != nil || len(presets) != 2 || presets[1] != (Preset{Num: 3, Input: "pandora", Text: "Queen"}) {
		t.Errorf("presets = %+v, %v", presets, err)
	}
	recent, err := r.GetRecentItems(t.Context())
	if err != nil || len(recent) != 1 || recent[0].Num != 2 || recent[0].PlayCount != 3 {
		t.Errorf("recent = %+v, %v", recent, err)
	}
	playlists, err := r.GetMCPlaylists(t.Context())
	if err != nil || len(playlists) != 2 || playlists[1] != (MCPlaylist{Bank: 2, Name: "Party"}) {
		t.Errorf("playlists = %+v, %v", playlists, err)
	}
}

func TestList(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"input":"usb","menu_layer":3,"max_line":40,"index":32,"menu_name":"Songs",
		"list_info":[{"text":"Folder","attribute":2},{"text":"Song","subtexts":["Band"],"attribute":20}]}`)
	list, err := r.GetList(t.Context(), "usb", 35)
	if err != nil {
		t.Fatal(err)
	}
	if want := "netusb/getListInfo?input=usb&index=32&size=8&lang=en"; r.uri != want {
		t.Errorf("sent %s, want %s", r.uri, want)
	}
	if list.PlayingIndex != -1 || list.Total != 40 || !list.Items[0].CanOpen() || list.Items[0].CanPlay() || !list.Items[1].CanPlay() {
		t.Errorf("list = %+v", list)
	}
	if _, err := r.GetList(t.Context(), "usb", -1); err == nil {
		t.Error("accepted a negative index")
	}
}

func TestMCPlaylistPages(t *testing.T) {
	const total = 11
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var index int
		_, _ = fmt.Sscan(r.URL.Query().Get("index"), &index)
		_, _ = fmt.Fprintf(w, `{"response_code":0,"max_line":%d,"track_info":[`, total)
		for i := index; i < min(index+pageSize, total); i++ {
			if i > index {
				_, _ = fmt.Fprint(w, ",")
			}
			_, _ = fmt.Fprintf(w, `{"input":"server","text":"%d"}`, i)
		}
		_, _ = fmt.Fprint(w, "]}")
	}))
	defer server.Close()
	tracks, err := New(server.Listener.Addr().String()).GetMCPlaylist(t.Context(), 1)
	if err != nil || len(tracks) != total || tracks[total-1].Text != "10" {
		t.Errorf("tracks = %+v, %v", tracks, err)
	}
}

func TestMCPlaylistEndsWhenTheReceiverMiscounts(t *testing.T) {
	r := newReceiver(t, `{"response_code":0,"max_line":99999999,"track_info":[{"text":"a"},{"text":"b"},{"text":"c"},
		{"text":"d"},{"text":"e"},{"text":"f"},{"text":"g"},{"text":"h"}]}`)
	tracks, err := r.GetMCPlaylist(t.Context(), 1)
	if err != nil || len(tracks) != maxPlaylistSize {
		t.Errorf("%d tracks, %v", len(tracks), err)
	}
}

func TestDistributionRoles(t *testing.T) {
	const group = `"group_id":"9A237BF5AB80ED3C7251DFF49825CA42"`
	const noGroup = `"group_id":"00000000000000000000000000000000"`
	const clients = `"client_list":[{"ip_address":"192.0.2.5","data_type":"base"}]`
	tests := map[string]struct {
		answer string
		want   Role
	}{
		"leader":                    {group + `,"role":"server",` + clients, RoleServer},
		"leader that says none":     {group + `,"role":"none",` + clients, RoleServer},
		"follower":                  {group + `,"role":"client"`, RoleClient},
		"mc_link without a group":   {noGroup + `,"role":"client"`, RoleNone},
		"empty group ID":            {`"group_id":"","role":"client"`, RoleNone},
		"old clients without group": {noGroup + `,"role":"server",` + clients, RoleNone},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := newReceiver(t, `{"response_code":0,"status":" working ",`+tt.answer+`}`)
			info, err := r.GetDistributionInfo(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if info.Role() != tt.want || info.Status != LinkWorking || info.ServerZone != ZoneMain {
				t.Errorf("role %s, info %+v", info.Role(), info)
			}
		})
	}
}

func TestParseEvent(t *testing.T) {
	event, err := ParseEvent([]byte("{\"device_id\":\"00A0DE0000A6\",\"zone2\":{\"power\":\"on\",\"volume\":50}," +
		"\"netusb\":{\"play_error\":2,\"play_time\":50,\"play_message\":\"cut \xe3\x81\",\"play_info_updated\":true," +
		"\"preset_control\":{\"type\":\"store\",\"num\":3,\"result\":\"success\"}}," +
		"\"dist\":{\"dist_info_updated\":true},\"future\":{\"x\":[1]}}"))
	if err != nil {
		t.Fatal(err)
	}
	if event.DeviceID != "00a0de0000a6" || event.Zone(ZoneMain) != nil || event.Zone("future") != nil || event.System != nil {
		t.Errorf("event = %+v", event)
	}
	if z := event.Zone(Zone2); z == nil || *z.Power != PowerOn || *z.Volume != 50 || z.Mute != nil || z.Input != nil {
		t.Errorf("zone2 = %+v", z)
	}
	n := event.NetUSB
	if *n.PlayError != PlayErrorUnavailable || *n.PlayTime != 50 || !n.PlayInfoUpdated || n.PresetControl.Result != "success" {
		t.Errorf("netusb = %+v", n)
	}
	if n.PlayMessage != "cut \uFFFD" || !event.Dist.InfoUpdated {
		t.Errorf("message = %q", n.PlayMessage)
	}
	if n.PlayError.String() == PlayError(77).String() {
		t.Error("a known error has no text of its own")
	}
}

func FuzzParseEvent(f *testing.F) {
	f.Add([]byte(`{"main":{"volume":30},"netusb":{"play_error":0}}`))
	f.Add([]byte("{\"main\":\"\xff\",\"zone2\":[{}]}"))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, packet []byte) {
		event, err := ParseEvent(packet)
		if (event == nil) == (err == nil) {
			t.Errorf("event %v with error %v", event, err)
		}
	})
}
