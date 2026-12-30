package sim

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// readAhead is how much music a receiver loads before it is heard.
	readAhead = 10 * time.Second
	// guessedByteRate paces media of unknown size. It is above what CD quality needs, so stations and
	// converted files are never held back for long.
	guessedByteRate = 200_000
	chunkSize       = 32 << 10
	paceInterval    = 10 * time.Millisecond

	mediaTimeout = 15 * time.Second
)

// MediaRequest is a request that a receiver made for media.
type MediaRequest struct {
	At  time.Time
	URL string
	// Range is the header of the same name. It is empty for a whole file.
	Range string
	// Status is the HTTP status, or 0 without an answer.
	Status int
	// BytesRead is how much came so far.
	BytesRead int64
	// Done is true when the receiver reads no more.
	Done bool
	// Err says why the media didn't play, or is empty.
	Err string
}

// playFailure is a problem with media, with the code that receivers report for it.
type playFailure struct {
	code yxc.PlayError
	text string
}

func (e *playFailure) Error() string { return e.text }

func unavailable(format string, args ...any) error {
	return &playFailure{code: yxc.PlayErrorUnavailable, text: fmt.Sprintf(format, args...)}
}

var mediaClient = &http.Client{
	Transport: &http.Transport{
		// Receivers know no proxies.
		Proxy:                 nil,
		DisableKeepAlives:     true,
		DisableCompression:    true,
		DialContext:           (&net.Dialer{Timeout: mediaTimeout}).DialContext,
		ResponseHeaderTimeout: mediaTimeout,
	},
}

// download is one attempt to play pushed media.
type download struct {
	receiver *Receiver
	item     *item
	at       time.Duration
	run      uint
	record   *MediaRequest
}

// fetch loads and plays media in the background. The lock is held.
func (r *Receiver) fetch(it *item, at time.Duration) {
	if r.closed {
		// Close already waits for the downloads it knows.
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	r.player.cancel = cancel
	d := &download{
		receiver: r, item: it, at: at, run: r.player.run,
		record: &MediaRequest{At: time.Now(), URL: it.uri, Range: rangeFrom(it, at)},
	}
	if len(r.media) >= maxCalls {
		r.media = append(r.media[:0:0], r.media[maxCalls/2:]...)
	}
	r.media = append(r.media, d.record)
	r.routines.Go(func() {
		defer cancel()
		d.finish(ctx, d.play(ctx))
	})
}

// rangeFrom asks for the part of the file that starts at a position. Like the position itself it is an
// estimate, because the bytes aren't spread evenly.
func rangeFrom(it *item, at time.Duration) string {
	if at <= 0 || it.size == 0 || it.duration == 0 {
		return ""
	}
	return "bytes=" + strconv.FormatInt(int64(float64(it.size)*float64(at)/float64(it.duration)), 10) + "-"
}

// play returns when the media has been read, or can't be played.
func (d *download) play(ctx context.Context) error {
	response, err := d.request(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	body := bufio.NewReaderSize(response.Body, chunkSize)
	if d.at == 0 {
		// Peek fails at the end of a short file. What it returns is all there is.
		head, err := body.Peek(sniffSize)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if err := d.inspect(response, head); err != nil {
			return err
		}
	}
	if err := sleep(ctx, d.receiver.options.StartDelay); err != nil {
		return err
	}
	d.current(func(r *Receiver) { r.startClock() })
	return d.read(ctx, body)
}

func (d *download) request(ctx context.Context) (*http.Response, error) {
	if !strings.HasPrefix(d.record.URL, "http://") {
		return nil, errors.New("receivers play only http addresses")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.record.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MusicCast-Simulator")
	want := http.StatusOK
	if d.record.Range != "" {
		req.Header.Set("Range", d.record.Range)
		want = http.StatusPartialContent
	}
	response, err := mediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	d.receiver.do(func() { d.record.Status = response.StatusCode })
	if response.StatusCode != want {
		_ = response.Body.Close()
		return nil, fmt.Errorf("HTTP status %s", response.Status)
	}
	return response, nil
}

// inspect finds out what the media is, and refuses what the model can't play.
func (d *download) inspect(response *http.Response, head []byte) error {
	size := max(response.ContentLength, 0)
	format := identify(head, size)
	if format.name == "" {
		contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		return unavailable("unsupported format, sent as %q", contentType)
	}
	if limit := d.receiver.sampleRate; format.sampleRate > limit {
		return unavailable("%s is more than the %d kHz that the model plays", format.rateText(), limit/1000)
	}
	duration := format.duration
	if duration == 0 {
		duration = headerDuration(response.Header)
	}
	d.receiver.do(func() {
		d.item.format, d.item.size = format, size
		d.item.ranges = response.Header.Get("Accept-Ranges") == "bytes"
		// The controller's metadata counts only when the file itself doesn't tell.
		if duration > 0 {
			d.item.duration = duration
		}
	})
	return nil
}

func headerDuration(header http.Header) time.Duration {
	for _, name := range []string{"X-Content-Duration", "Content-Duration"} {
		if seconds, err := strconv.ParseFloat(header.Get(name), 64); err == nil && seconds > 0 {
			return time.Duration(seconds * float64(time.Second))
		}
	}
	return 0
}

// read takes the media at the pace at which it plays.
func (d *download) read(ctx context.Context, body io.Reader) error {
	chunk := make([]byte, chunkSize)
	for {
		if err := d.waitForTurn(ctx); err != nil {
			return err
		}
		n, err := body.Read(chunk)
		d.receiver.do(func() { d.record.BytesRead += int64(n) })
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// waitForTurn returns when the receiver has room for more.
func (d *download) waitForTurn(ctx context.Context) error {
	for {
		var full bool
		d.receiver.do(func() { full = d.isAhead() })
		if !full {
			return ctx.Err()
		}
		if err := sleep(ctx, paceInterval); err != nil {
			return err
		}
	}
}

func (d *download) isAhead() bool {
	rate := float64(guessedByteRate)
	if d.item.size > 0 && d.item.duration > 0 {
		rate = float64(d.item.size) / d.item.duration.Seconds()
	}
	wanted := (d.receiver.position() - d.at + readAhead).Seconds() * rate
	return float64(d.record.BytesRead) > wanted
}

// current runs f if the receiver still plays this media.
func (d *download) current(f func(*Receiver)) {
	d.receiver.do(func() {
		if d.receiver.player.run == d.run {
			f(d.receiver)
		}
	})
}

func (d *download) finish(ctx context.Context, err error) {
	d.receiver.do(func() { d.record.Done = true })
	if ctx.Err() != nil {
		// The receiver itself ended it.
		return
	}
	if err != nil {
		code := yxc.PlayErrorAccess
		var failure *playFailure
		if errors.As(err, &failure) {
			code = failure.code
		}
		d.current(func(r *Receiver) {
			d.record.Err = err.Error()
			r.fail(code)
		})
		return
	}
	//nolint:contextcheck // The next item must outlive the download of this one.
	d.current(func(r *Receiver) {
		if d.item.duration == 0 {
			// Without a known length, the music ends where the data does.
			r.player.drained = true
			r.finishDrained()
		}
	})
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
