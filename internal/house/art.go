package house

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// artTimeout is short, because other requests to the receiver wait meanwhile.
	artTimeout = 5 * time.Second
	maxArt     = 5 << 20
)

// artTypes are the pictures that every browser can show and that can't contain scripts.
var artTypes = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

// Picture is the cover of something that a receiver plays by itself.
type Picture struct {
	Data []byte
	// Type is the MIME type.
	Type string
	// Version is Source.ArtVersion of this picture.
	Version string
}

// Art returns the cover that a receiver has for its network player now. It is store.ErrNotFound if there is
// none, or if it can't be fetched. The house keeps the latest one, so that many clients don't disturb the receiver.
func (h *House) Art(ctx context.Context, receiverID string) (Picture, error) {
	d, err := h.find(receiverID)
	if err != nil {
		return Picture{}, err
	}
	address, version, own := h.currentArt(d)
	if address == "" {
		return Picture{}, store.ErrNotFound
	}
	if own {
		if err := d.turn.take(ctx); err != nil {
			return Picture{}, err
		}
		defer d.turn.release()
	}
	h.mu.Lock()
	last := d.art
	h.mu.Unlock()
	if last.Version == version {
		return last, nil
	}
	if own {
		leave, err := h.enter()
		if err != nil {
			return Picture{}, fmt.Errorf("%w: %w", err, store.ErrNotFound)
		}
		defer leave()
	}
	picture, err := fetchArt(ctx, address, own)
	if err != nil {
		if ctx.Err() != nil {
			return Picture{}, ctx.Err()
		}
		h.log.Debug("couldn't get a cover from a receiver", "receiver", d.id, "error", err)
		return Picture{}, fmt.Errorf("get a cover: %w", store.ErrNotFound)
	}
	picture.Version = version
	h.mu.Lock()
	d.art = picture
	h.mu.Unlock()
	return picture, nil
}

// currentArt returns the cover's address, and whether it is on the receiver itself. Services can have theirs elsewhere.
func (h *House) currentArt(d *device) (address, version string, own bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	play := d.live.play
	if play == nil || d.features == nil {
		return "", "", false
	}
	_, address = d.playing(play.Input)
	target, err := url.Parse(address)
	return address, d.artVersion(address), err == nil && target.Hostname() == d.ip
}

// artVersion is called with mu held. Receivers use the same address for every cover, and only count them.
func (d *device) artVersion(address string) string {
	if address == "" {
		return ""
	}
	return strconv.FormatUint(uint64(crc32.ChecksumIEEE([]byte(address))), 36) + "-" + strconv.Itoa(d.live.play.ArtID)
}

func fetchArt(ctx context.Context, address string, own bool) (Picture, error) {
	ctx, cancel := context.WithTimeout(ctx, artTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Picture{}, err
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	if !own {
		dialer.Control = onlyElsewhere
	}
	client := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: dialer.DialContext},
		// A receiver has no reason to send yamusi to another address.
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if own || len(via) > 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return Picture{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Picture{}, fmt.Errorf("the answer is %s", response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxArt+1))
	if err != nil {
		return Picture{}, err
	}
	kind := http.DetectContentType(data)
	if len(data) > maxArt || !slices.Contains(artTypes, kind) {
		return Picture{}, fmt.Errorf("%d bytes of %s aren't a picture to show", len(data), kind)
	}
	return Picture{Data: data, Type: kind}, nil
}

// onlyElsewhere refuses addresses that only this computer can reach. A device on the network that pretends to be a
// receiver could otherwise make yamusi ask for them.
func onlyElsewhere(_, address string, _ syscall.RawConn) error {
	target, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if ip := target.Addr().Unmap(); ip.IsLoopback() || !ip.IsGlobalUnicast() {
		return errors.New("the cover's address isn't allowed")
	}
	return nil
}
