package upnp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// userAgent is a name that receivers know from Yamaha's app. aiomusiccast found that with other
	// names, a play command switches Main to the server input, even when another zone is meant.
	userAgent = "MusicCast/4673 (iOS)"

	// slowFactor stretches the timeout for actions during which the receiver may contact the server
	// that has the music.
	slowFactor = 3
)

// ErrNoTransport means that the receiver's AVTransport service is unknown.
var ErrNoTransport = errors.New("the receiver doesn't accept music from yamusi")

// TransportState is what a receiver does with the media it was given.
type TransportState string

// Transport states. Receivers may report others.
const (
	StateStopped       TransportState = "STOPPED"
	StatePlaying       TransportState = "PLAYING"
	StateTransitioning TransportState = "TRANSITIONING"
	StatePaused        TransportState = "PAUSED_PLAYBACK"
	StateNoMedia       TransportState = "NO_MEDIA_PRESENT"
)

// TransportInfo says whether the media plays.
type TransportInfo struct {
	State TransportState
	// OK is false when the receiver reports a problem, such as a file it can't read.
	OK bool
}

// PositionInfo says what plays and how far it is.
type PositionInfo struct {
	URI string
	// Position is nil if the receiver doesn't know it.
	Position *time.Duration
	// Duration is 0 if the receiver doesn't know it.
	Duration time.Duration
}

// MediaInfo says what the receiver was given.
type MediaInfo struct {
	URI string
	// NextURI is empty if nothing is set to follow, or if the receiver doesn't tell.
	NextURI string
	// Duration is 0 if the receiver doesn't know it.
	Duration time.Duration
}

// Transport makes a receiver play media from a server. It sends one request at a time, and is safe
// for concurrent use.
type Transport struct {
	service Service
	http    *http.Client
	timeout time.Duration
	// turn holds one token while a request runs. Unlike a mutex, waiting for it can be canceled.
	turn chan struct{}
}

// NewTransport returns a Transport for Device.AVTransport.
func NewTransport(service Service) *Transport {
	return &Transport{
		service: service,
		http:    newHTTPClient(),
		timeout: requestTimeout,
		turn:    make(chan struct{}, 1),
	}
}

// SetURI gives the receiver media to play. It doesn't start it.
func (t *Transport) SetURI(ctx context.Context, m Media) error {
	return t.command(ctx, action{name: "SetAVTransportURI", slow: true, args: []argument{
		{"CurrentURI", m.URL}, {"CurrentURIMetaData", m.didl()},
	}})
}

// SetNextURI gives the receiver media to play after the current one without a gap. Receivers
// sometimes ignore it, so check that the next media starts.
func (t *Transport) SetNextURI(ctx context.Context, m Media) error {
	return t.setNext(ctx, m.URL, m.didl())
}

// ClearNextURI makes the receiver stop after the current media.
func (t *Transport) ClearNextURI(ctx context.Context) error {
	return t.setNext(ctx, "", "")
}

func (t *Transport) setNext(ctx context.Context, uri, metadata string) error {
	return t.command(ctx, action{name: "SetNextAVTransportURI", slow: true, args: []argument{
		{"NextURI", uri}, {"NextURIMetaData", metadata},
	}})
}

// Play starts or continues playing.
func (t *Transport) Play(ctx context.Context) error {
	return t.command(ctx, action{name: "Play", slow: true, args: []argument{{"Speed", "1"}}})
}

// Stop stops playing.
func (t *Transport) Stop(ctx context.Context) error {
	return t.command(ctx, action{name: "Stop"})
}

// Pause pauses playing. It is unreliable for media from a server: Stop and a new start work better.
func (t *Transport) Pause(ctx context.Context) error {
	return t.command(ctx, action{name: "Pause"})
}

// Seek goes to a position in the current media, exact to the second.
func (t *Transport) Seek(ctx context.Context, position time.Duration) error {
	// Fractions are optional in the standard, and players often refuse them here.
	target, _, _ := strings.Cut(formatTime(position), ".")
	return t.command(ctx, action{name: "Seek", slow: true, args: []argument{
		{"Unit", "REL_TIME"}, {"Target", target},
	}})
}

// GetTransportInfo returns whether the media plays.
func (t *Transport) GetTransportInfo(ctx context.Context) (*TransportInfo, error) {
	out, err := t.query(ctx, "GetTransportInfo", "CurrentTransportState")
	if err != nil {
		return nil, err
	}
	return &TransportInfo{
		State: TransportState(out["CurrentTransportState"]),
		OK:    out["CurrentTransportStatus"] != "ERROR_OCCURRED",
	}, nil
}

// GetPositionInfo returns what plays and how far it is.
func (t *Transport) GetPositionInfo(ctx context.Context) (*PositionInfo, error) {
	out, err := t.query(ctx, "GetPositionInfo", "TrackURI")
	if err != nil {
		return nil, err
	}
	info := &PositionInfo{URI: known(out["TrackURI"])}
	info.Duration, _ = parseTime(out["TrackDuration"])
	if position, ok := parseTime(out["RelTime"]); ok {
		info.Position = &position
	}
	return info, nil
}

// GetMediaInfo returns what the receiver was given.
func (t *Transport) GetMediaInfo(ctx context.Context) (*MediaInfo, error) {
	out, err := t.query(ctx, "GetMediaInfo", "CurrentURI")
	if err != nil {
		return nil, err
	}
	info := &MediaInfo{URI: known(out["CurrentURI"]), NextURI: known(out["NextURI"])}
	info.Duration, _ = parseTime(out["MediaDuration"])
	return info, nil
}

// known turns the word for a value that the receiver doesn't have into nothing.
func known(value string) string {
	if value == "NOT_IMPLEMENTED" {
		return ""
	}
	return value
}

// command runs an action whose answer holds nothing but success or failure.
func (t *Transport) command(ctx context.Context, a action) error {
	_, err := t.call(ctx, a)
	return err
}

// query runs an action and returns the values of the answer. The required one has to be there.
func (t *Transport) query(ctx context.Context, name, required string) (map[string]string, error) {
	out, err := t.call(ctx, action{name: name})
	if err != nil {
		return nil, err
	}
	if _, ok := out[required]; !ok {
		return nil, fmt.Errorf("%s: %w: %s is missing", name, yxc.ErrBadAnswer, required)
	}
	return out, nil
}

func (t *Transport) call(ctx context.Context, a action) (map[string]string, error) {
	if t.service.URL == "" {
		return nil, fmt.Errorf("%s: %w", a.name, ErrNoTransport)
	}
	select {
	case t.turn <- struct{}{}:
		defer func() { <-t.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	timeout := t.timeout
	if a.slow {
		timeout *= slowFactor
	}
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := t.exchange(limited, a)
	if err != nil {
		if ctx.Err() != nil {
			// The caller gave up. That says nothing about the receiver.
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	return out, nil
}

// exchange sends one request and reads its answer.
func (t *Transport) exchange(ctx context.Context, a action) (map[string]string, error) {
	body := strings.NewReader(a.envelope(t.service.Type))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.service.URL, body)
	if err != nil {
		return nil, fmt.Errorf("write the request: %w", err)
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("User-Agent", userAgent)
	// The standard spells it like this. Go's spelling would be Soapaction.
	req.Header["SOAPACTION"] = []string{strconv.Quote(t.service.Type + "#" + a.name)}
	status, answer, err := send(t.http, req)
	if err != nil {
		return nil, err
	}
	return parseAnswer(status, answer)
}
