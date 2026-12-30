package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ffmpeg runs the external program. Every process is killed when its context ends.
type ffmpeg struct {
	program string
	log     *slog.Logger
}

const (
	// stderrLimit is how much of FFmpeg's messages is kept. The last ones say what went wrong.
	stderrLimit = 4 << 10
	// exitDelay is how long to wait for the pipes after the process ended.
	exitDelay = 2 * time.Second
)

// commonArgs come first in every call. Messages below an error are mostly about harmless oddities
// of a file.
var commonArgs = []string{"-hide_banner", "-nostdin", "-loglevel", "error"}

// command prepares a process. The returned function waits for it and explains a failure.
func (f *ffmpeg) command(ctx context.Context, args []string) (*exec.Cmd, func() error) {
	cmd := exec.CommandContext(ctx, f.program, append(commonArgs[:len(commonArgs):len(commonArgs)], args...)...)
	cmd.Env = cleanEnvironment(os.Environ())
	cmd.WaitDelay = exitDelay
	messages := &tail{limit: stderrLimit}
	cmd.Stderr = messages
	return cmd, func() error {
		err := cmd.Wait()
		text := messages.String()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return fmt.Errorf("run FFmpeg: %w: %s", err, text)
		case text != "":
			f.log.Debug("FFmpeg reported problems", "messages", text)
		}
		return nil
	}
}

// run runs FFmpeg to the end.
func (f *ffmpeg) run(ctx context.Context, args []string) error {
	cmd, wait := f.command(ctx, args)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start FFmpeg: %w", err)
	}
	return wait()
}

// hlsArgs choose the HLS reader. No other reader may have a try, because a station can send something
// else than the first time.
func (f *ffmpeg) hlsArgs(ctx context.Context) []string {
	args := []string{"-f", "hls"}
	// Newer versions refuse segments without a well-known file extension, which real stations have. That
	// protects against playlists that lead to private things, which the proxy does too. Older versions
	// refuse the option instead.
	const option = "extension_picky"
	help, err := exec.CommandContext(ctx, f.program, "-hide_banner", "-h", "demuxer=hls").Output()
	if err == nil && strings.Contains(string(help), option) {
		args = append(args, "-"+option, "0")
	}
	return args
}

// cleanEnvironment removes yamusi's own variables, which can hold the password, and the proxy
// variables, which would send FFmpeg somewhere else than the rest of the program.
func cleanEnvironment(all []string) []string {
	var out []string
	for _, variable := range all {
		name, _, _ := strings.Cut(variable, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "YAMUSI_") || strings.HasSuffix(name, "_PROXY") {
			continue
		}
		out = append(out, variable)
	}
	return out
}

// tail keeps the end of what is written to it.
type tail struct {
	mu    sync.Mutex
	limit int
	text  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.text = append(t.text, p...)
	if extra := len(t.text) - t.limit; extra > 0 {
		t.text = append(t.text[:0], t.text[extra:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.text))
}

// fileArgs converts, or cuts, a source into the file out.
func fileArgs(src source, out string) []string {
	r := src.rendition
	// Playlist formats that hide in a music file must not make FFmpeg open anything on the network.
	args := []string{"-protocol_whitelist", "file"}
	if r.start > 0 {
		// Before the input, FFmpeg seeks instead of decoding everything up to there.
		args = append(args, "-ss", seconds(r.start))
	}
	// The first audio stream only. Covers count as video.
	args = append(args, "-i", "file:"+src.path, "-map", "0:a:0", "-map_metadata", "-1", "-map_chapters", "-1")
	switch {
	case r.mode == modeCut:
		args = append(args, "-c:a", "copy", "-id3v2_version", "0", "-f", "mp3")
	case r.extension == "mp3":
		args = append(args, leadInArgs(r.leadIn)...)
		args = append(args, mp3Args(r.rate, 2, clipBitrate)...)
	default:
		args = append(args, flacArgs(r)...)
	}
	return append(args, "-y", "file:"+out)
}

func flacArgs(r rendition) []string {
	// FFmpeg keeps 24-bit samples in 32 bits.
	format, bits := "s16", "16"
	if r.depth > 16 {
		format, bits = "s32", "24"
	}
	return []string{
		"-ac", "2", "-ar", strconv.Itoa(r.rate), "-sample_fmt", format, "-bits_per_raw_sample", bits,
		// Higher levels take longer and save little.
		"-c:a", "flac", "-compression_level", "3", "-f", "flac",
	}
}

// mp3Args encodes at a constant bitrate, in kbit/s, without tags.
func mp3Args(rate, channels, bitrate int) []string {
	return []string{
		"-ac", strconv.Itoa(channels), "-ar", strconv.Itoa(rate), "-c:a", "libmp3lame", "-b:a", strconv.Itoa(bitrate) + "k",
		"-id3v2_version", "0", "-f", "mp3",
	}
}

func leadInArgs(leadIn time.Duration) []string {
	if leadIn <= 0 {
		return nil
	}
	ms := strconv.FormatInt(leadIn.Milliseconds(), 10)
	return []string{"-af", "aformat=channel_layouts=stereo,adelay=" + ms + "|" + ms}
}

func seconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}

// pipe runs FFmpeg with its output as a stream. A nil input means that args name one.
type pipe struct {
	io.Reader
	cancel context.CancelFunc
	wait   func() error
}

func (f *ffmpeg) pipe(ctx context.Context, input io.Reader, env, args []string) (*pipe, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd, wait := f.command(ctx, args)
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdin = input
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("start FFmpeg: %w", err)
	}
	return &pipe{Reader: out, cancel: cancel, wait: wait}, nil
}

// close waits for a process whose output ended, and kills it if it hasn't.
func (p *pipe) close(ended bool) error {
	if !ended {
		p.cancel()
	}
	err := p.wait()
	p.cancel()
	if errors.Is(err, exec.ErrWaitDelay) {
		// FFmpeg finished without reading all of its input.
		return nil
	}
	return err
}
