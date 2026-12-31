package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

// call sends a request and reads the answer into out, which may be nil.
func call(t *testing.T, status int, method, url string, content []byte, out any) http.Header {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, url, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		t.Fatalf("%s %s: status %d, want %d: %.500s", method, url, response.StatusCode, status, answer)
	}
	switch out := out.(type) {
	case nil:
	case *[]byte:
		*out = answer
	default:
		if err := json.Unmarshal(answer, out); err != nil {
			t.Fatal(err)
		}
	}
	return response.Header
}

// zipOf makes a backup with one part, which has a file.
func zipOf(t *testing.T, part, content string, file []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range map[string][]byte{
		"manifest.json": []byte(`{"format":"yamusi-backup","version":1,"createdAt":"2026-01-02T03:04:05Z","parts":["` + part + `"]}`), part + ".json": []byte(content), part + "/a.bin": file,
	} {
		out, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err == nil {
			_, err = out.Write(data)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestMoveToAnotherComputer takes a backup to a new installation, whose music is at another place, and runs a scene there.
func TestMoveToAnotherComputer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8")
	}
	receiver, err := sim.New(sim.Options{Fixture: sim.RXA6A, Addr: "127.0.6.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(receiver.Close)
	music, elsewhere := t.TempDir(), t.TempDir()
	song := func(dir, album, title string) {
		path := filepath.Join(dir, album, title+".wav")
		audiotest.File(t, path, silence(20*time.Second))
		audiotest.Tag(t, path, map[string]string{"TITLE": title, "ARTIST": "Paper Moons", "ALBUM": album})
	}
	song(music, "Numbers", "One")
	song(music, "Numbers", "Two")
	song(elsewhere, "Colors", "Blue") // It takes the ID of another song.
	song(elsewhere, "Numbers", "One")
	song(elsewhere, "Numbers", "Two")
	zones := []string{receiver.DeviceID() + ".main", receiver.DeviceID() + ".zone2"}

	a, base, stop := runApp(t, &config.Config{DataDir: t.TempDir(), HTTPAddr: "127.0.0.1:0", MusicDirs: []string{music}, Receivers: []string{receiver.Addr()}})
	p := &listener{t, base}
	track := firstTrack(t, base)
	p.wait("the receiver is there", func(s model.State) bool { return len(s.Receivers) == 1 && s.Receivers[0].Online })
	if _, err := a.store.AddStation(t.Context(), store.Station{Name: "Harbor FM", URL: "http://radio.example/live"}); err != nil {
		t.Fatal(err)
	}
	one, _ := json.Marshal(map[string]any{
		"name": "Evening", "icon": "Party", "item": map[string]any{"kind": "album", "id": track.AlbumID},
		"zones": []any{map[string]any{"zoneId": zones[0], "volume": 30}, map[string]any{"zoneId": zones[1], "off": true}},
	})
	var scene model.Scene
	call(t, 201, "POST", base+"/api/v1/scenes", one, &scene)
	var file []byte
	header := call(t, 200, "GET", base+"/api/v1/backup", nil, &file)
	if header.Get("Content-Type") != "application/zip" || !strings.HasPrefix(header.Get("Content-Disposition"), "attachment; filename=yamusi-") {
		t.Errorf("header %v", header)
	}
	stop()
	if err := os.RemoveAll(music); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	b, base := startApp(t, &config.Config{DataDir: dir, MusicDirs: []string{elsewhere}})
	p = &listener{t, base}
	firstTrack(t, base)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if tracks, err := b.store.Tracks(t.Context(), store.SortTitle, store.Range{Limit: 9}); err == nil && tracks.Total == 3 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("scanned %+v, %v", tracks, err)
		}
	}
	var problem struct{ Detail string }
	call(t, 422, "POST", base+"/api/v1/backup/restore", []byte("hello"), &problem)
	if problem.Detail != "This isn't a yamusi backup. Choose another file." {
		t.Errorf("a wrong file: %q", problem.Detail)
	}
	call(t, 422, "POST", base+"/api/v1/backup/restore", nil, nil)
	for _, bad := range []struct{ part, content string }{
		{"stations", `[{"id":"a","name":"x","url":"file:///etc/passwd"}]`},
		{"stations", `[{"id":"a","name":"x","url":"http://a.example/"},{"id":"b","name":"y","url":"http://a.example/"}]`},
		{"stations", `[{"id":"a","name":"x","url":"http://a.example/","radioBrowserId":"../x"}]`},
		{"scenes", `[{"id":"a","name":"x","icon":"Party","zones":[]}]`},
		{"scenes", `[{"id":"a","name":"x","icon":"<svg>","zones":[{"zoneId":"a","off":true}]}]`},
		{"scenes", `[{"id":"a","name":"x","icon":"Party","zones":[{"zoneId":"a"}],"item":{"kind":"announcement","id":"1"}}]`},
		{"scenes", `[{"id":"a","name":"x","icon":"Party","zones":[{"zoneId":"a","volume":101}]}]`},
	} {
		call(t, 422, "POST", base+"/api/v1/backup/restore", zipOf(t, bad.part, bad.content, nil), &problem)
		if problem.Detail != "This backup is damaged. Choose another file." {
			t.Errorf("%s: %q", bad.content, problem.Detail)
		}
	}
	// Uploads can be larger than other requests.
	call(t, 200, "POST", base+"/api/v1/backup/restore", zipOf(t, "scenes", "[]", make([]byte, 5<<20)), nil)
	var result model.RestoreResult
	call(t, 200, "POST", base+"/api/v1/backup/restore", file, &result)
	if len(result.Warnings) != 1 || result.Warnings[0] != "Yamusi can't use the music folder "+music+". Add its new place in the settings." || result.Copy == "" {
		t.Errorf("result %+v", result)
	}
	p.wait("the receiver came along", func(s model.State) bool { return len(s.Receivers) == 1 && s.Receivers[0].Online })
	if stations, err := b.store.Stations(t.Context()); err != nil || len(stations) != 1 || stations[0].Name != "Harbor FM" {
		t.Errorf("stations %+v, %v", stations, err)
	}
	if folders, err := b.store.MusicFolders(t.Context()); err != nil || len(folders) != 1 {
		t.Errorf("music folders %+v, %v", folders, err)
	}

	p.wait("the scene can run", func(model.State) bool {
		content, _ := json.Marshal(map[string]any{})
		response, err := http.Post(base+"/api/v1/scenes/"+scene.ID+"/run", "application/json", bytes.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		return response.Body.Close() == nil && response.StatusCode == 200
	})
	s := p.wait("the scene plays", func(s model.State) bool {
		return len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying && receiver.State().Zone("main").Hears != ""
	})
	if now := s.Streams[0]; now.Now.Title != "One" || now.Queue.Length != 2 {
		t.Errorf("plays %+v with %+v", now, now.Queue)
	}

	// Back to how it was.
	var copies struct{ Items []model.BackupCopy }
	call(t, 200, "GET", base+"/api/v1/backup/copies", nil, &copies)
	if len(copies.Items) != 2 || copies.Items[0].Name != result.Copy {
		t.Fatalf("copies %+v", copies)
	}
	call(t, 200, "GET", base+"/api/v1/backup/copies/"+result.Copy, nil, &file)
	if len(file) != int(copies.Items[0].Size) {
		t.Errorf("got %d bytes of %d", len(file), copies.Items[0].Size)
	}
	call(t, 404, "GET", base+"/api/v1/backup/copies/yamusi.db", nil, nil)
	call(t, 200, "POST", base+"/api/v1/backup/copies/"+result.Copy+"/restore", nil, nil)
	call(t, 404, "GET", base+"/api/v1/scenes/"+scene.ID, nil, nil)
	if left, _ := filepath.Glob(filepath.Join(dir, "backups", ".*")); len(left) > 0 {
		t.Errorf("left %q", left)
	}
}

// The server runs on, and notices the new password at once.
func TestResetPassword(t *testing.T) {
	dir := t.TempDir()
	_, base := startApp(t, &config.Config{DataDir: dir, AdminPassword: "forgotten one"})
	settings, login := base+"/api/v1/settings", base+"/api/v1/login"
	call(t, 401, "GET", settings, nil, nil)
	reset := func(code int, want string, vars map[string]string, args ...string) {
		t.Helper()
		got, stdout, stderr := runCommand(t.Context(), vars, append([]string{"reset-password"}, args...)...)
		if got != code || !strings.Contains(stdout+stderr, want) {
			t.Errorf("code %d, output:\n%s%s", got, stdout, stderr)
		}
	}
	reset(exitOK, "signed out", map[string]string{"YAMUSI_DATA_DIR": dir, "YAMUSI_ADMIN_PASSWORD": "a new password"})
	call(t, 401, "GET", settings, nil, nil)
	call(t, 401, "POST", login, []byte(`{"password":"forgotten one"}`), nil)
	call(t, 204, "POST", login, []byte(`{"password":"a new password"}`), nil)
	reset(exitOK, "Now everyone on your network", nil, "--data-dir", dir)
	call(t, 200, "GET", settings, nil, nil)

	empty := t.TempDir()
	reset(exitFailed, "no yamusi database in "+empty, nil, "--data-dir", empty)
	if files, _ := os.ReadDir(empty); len(files) > 0 {
		t.Errorf("made %v", files)
	}
	reset(exitUsage, `"please"`, nil, "please")
	reset(exitFailed, "8 characters", map[string]string{"YAMUSI_DATA_DIR": dir, "YAMUSI_ADMIN_PASSWORD": "short"})
	call(t, 200, "GET", settings, nil, nil)
	reset(exitOK, "Removes the admin password", nil, "-h")
}
