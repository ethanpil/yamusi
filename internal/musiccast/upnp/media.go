package upnp

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Media is something for a receiver to play, with what it shows on its display.
type Media struct {
	URL string
	// MIME is the type, such as audio/flac.
	MIME   string
	Title  string
	Artist string
	Album  string
	ArtURL string
	// Duration is 0 if there is no end, such as for radio, or if it is unknown.
	Duration time.Duration
	// Size is the number of bytes, or 0 if it is unknown.
	Size int64
	// Seekable says that the server at URL answers range requests.
	Seekable bool
}

// seekable are the DLNA flags for a server that answers range requests and streams at the speed the
// receiver reads.
const seekable = "DLNA.ORG_OP=01;DLNA.ORG_FLAGS=01700000000000000000000000000000"

// didl describes the media in DIDL-Lite, the format that receivers read titles from.
func (m Media) didl() string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"` +
		` xmlns:dc="http://purl.org/dc/elements/1.1/"` +
		` xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">` +
		`<item id="0" parentID="-1" restricted="1">`)
	// The standard requires a title, even an empty one.
	b.WriteString(element("dc:title", m.Title))
	for _, field := range [][2]string{
		{"dc:creator", m.Artist},
		{"upnp:artist", m.Artist},
		{"upnp:album", m.Album},
		{"upnp:albumArtURI", m.ArtURL},
	} {
		if field[1] != "" {
			b.WriteString(element(field[0], field[1]))
		}
	}
	b.WriteString(element("upnp:class", "object.item.audioItem.musicTrack"))
	b.WriteString("<res" + m.resourceAttributes() + ">" + escape(m.URL) + "</res></item></DIDL-Lite>")
	return b.String()
}

func (m Media) resourceAttributes() string {
	flags := "*"
	if m.Seekable {
		flags = seekable
	}
	out := ` protocolInfo="` + escape("http-get:*:"+m.MIME+":"+flags) + `"`
	if m.Duration > 0 {
		out += ` duration="` + formatTime(m.Duration) + `"`
	}
	if m.Size > 0 {
		out += ` size="` + strconv.FormatInt(m.Size, 10) + `"`
	}
	return out
}

// element writes an XML element with a text in it.
func element(name, text string) string {
	return "<" + name + ">" + escape(text) + "</" + name + ">"
}

// formatTime writes a duration as UPnP does: 0:03:25.500.
func formatTime(d time.Duration) string {
	ms := max(d, 0).Milliseconds()
	return fmt.Sprintf("%d:%02d:%02d.%03d", ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000)
}

// parseTime reads a UPnP duration. Receivers write words such as NOT_IMPLEMENTED, or nothing, for a
// time they don't know, which makes ok false.
func parseTime(s string) (d time.Duration, ok bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 3 {
		return 0, false
	}
	hours, errH := strconv.ParseUint(parts[0], 10, 16)
	minutes, errM := strconv.ParseUint(parts[1], 10, 8)
	whole, fraction, _ := strings.Cut(parts[2], ".")
	seconds, errS := strconv.ParseUint(whole, 10, 8)
	if errH != nil || errM != nil || errS != nil {
		return 0, false
	}
	d = time.Duration(hours)*time.Hour + time.Duration(minutes)*time.Minute + time.Duration(seconds)*time.Second
	// The standard also allows a fraction such as 1/2. No receiver is known to use it, and it is
	// less than a second, so it is left out.
	if part, err := strconv.ParseFloat("0."+fraction, 64); err == nil {
		d += time.Duration(part * float64(time.Second))
	}
	return d, true
}
