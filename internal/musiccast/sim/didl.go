package sim

import (
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// didl is the part of DIDL-Lite metadata that receivers show or use.
type didl struct {
	XMLName xml.Name `xml:"urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/ DIDL-Lite"`
	Items   []struct {
		Title    string `xml:"title"`
		Creator  string `xml:"creator"`
		Artist   string `xml:"artist"`
		Album    string `xml:"album"`
		ArtURI   string `xml:"albumArtURI"`
		Resource []struct {
			URI      string `xml:",chardata"`
			Duration string `xml:"duration,attr"`
		} `xml:"res"`
	} `xml:"item"`
}

// newPushedItem reads what a controller sent. Empty metadata is allowed. Broken metadata is refused, so
// that mistakes in escaping show up.
func newPushedItem(uri, meta string) (*item, error) {
	it := &item{input: "server", pushed: true, uri: uri, meta: meta}
	if strings.TrimSpace(meta) == "" {
		return it, nil
	}
	var doc didl
	if err := xml.Unmarshal([]byte(meta), &doc); err != nil {
		return nil, fmt.Errorf("read the metadata: %w", err)
	}
	if len(doc.Items) != 1 {
		return nil, errors.New("the metadata doesn't have exactly one item")
	}
	about := doc.Items[0]
	it.title, it.artist, it.album, it.art = about.Title, about.Artist, about.Album, about.ArtURI
	if it.artist == "" {
		it.artist = about.Creator
	}
	for _, resource := range about.Resource {
		if strings.TrimSpace(resource.URI) != uri || resource.Duration == "" {
			continue
		}
		duration, err := parseClock(resource.Duration)
		if err != nil {
			return nil, err
		}
		it.duration = duration
	}
	return it, nil
}

// parseClock reads times as UPnP writes them, such as "0:03:25.000".
func parseClock(text string) (time.Duration, error) {
	parts := strings.Split(text, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("%q isn't a time", text)
	}
	hours, errHours := strconv.ParseUint(parts[0], 10, 16)
	minutes, errMinutes := strconv.ParseUint(parts[1], 10, 8)
	seconds, errSeconds := strconv.ParseFloat(parts[2], 64)
	if errors.Join(errHours, errMinutes, errSeconds) != nil || minutes > 59 || seconds < 0 || seconds >= 60 {
		return 0, fmt.Errorf("%q isn't a time", text)
	}
	return time.Duration(hours)*time.Hour + time.Duration(minutes)*time.Minute +
		time.Duration(seconds*float64(time.Second)), nil
}

func formatClock(d time.Duration) string {
	seconds := int(d.Seconds())
	return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}
