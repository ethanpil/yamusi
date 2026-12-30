// Package audiotest makes small audio files and pictures for tests, without any other program.
package audiotest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"
)

// sampleRate keeps the files small.
const sampleRate = 8000

// WAV returns a silent mono WAV file with the given number of 16-bit samples.
func WAV(samples int) []byte {
	var b bytes.Buffer
	size := uint32(samples * 2)
	b.WriteString("RIFF")
	write(&b, 36+size)
	b.WriteString("WAVEfmt ")
	write(&b, uint32(16))
	write(&b, []uint16{1, 1})
	write(&b, []uint32{sampleRate, sampleRate * 2})
	write(&b, []uint16{2, 16})
	b.WriteString("data")
	write(&b, size)
	b.Write(make([]byte, size))
	return b.Bytes()
}

func write(b *bytes.Buffer, v any) {
	if err := binary.Write(b, binary.LittleEndian, v); err != nil {
		panic(err) // Only possible with a type that has no fixed size.
	}
}

// Song writes a WAV file of a tenth of a second with tags, such as "TITLE", and creates its
// directory.
func Song(t testing.TB, path string, tags map[string]string) {
	t.Helper()
	File(t, path, WAV(sampleRate/10))
	Tag(t, path, tags)
}

// Tag replaces the tags of a file.
func Tag(t testing.TB, path string, tags map[string]string) {
	t.Helper()
	lists := make(map[string][]string, len(tags))
	for name, value := range tags {
		lists[name] = []string{value}
	}
	if err := taglib.WriteTags(path, lists, taglib.Clear); err != nil {
		t.Fatalf("tag %s: %v", path, err)
	}
}

// Embed puts a picture into an audio file.
func Embed(t testing.TB, path string, picture []byte) {
	t.Helper()
	if err := taglib.WriteImage(path, picture); err != nil {
		t.Fatalf("add a picture to %s: %v", path, err)
	}
}

// File writes a file and creates its directory.
func File(t testing.TB, path string, content []byte) {
	t.Helper()
	if err := TryFile(path, content); err != nil {
		t.Fatal(err)
	}
}

// TryFile is File for names that some systems refuse.
func TryFile(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}

// Copy copies a file.
func Copy(t testing.TB, from, to string) {
	t.Helper()
	content, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	File(t, to, content)
}

// JPEG returns a picture filled with one color.
func JPEG(t testing.TB, width, height int, fill color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, fill)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
