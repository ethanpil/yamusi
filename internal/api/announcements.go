package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/model"
)

const (
	announcementType = "audio/flac"
	// recordingTimeout is how long an upload can take. The largest ones need a while over a slow Wi-Fi connection.
	recordingTimeout = 5 * time.Minute
)

type announcementList struct {
	Items []model.Announcement `json:"items"`
}

// recordingUpload leaves the body to the handler, so that it goes straight to the disk.
type recordingUpload struct {
	Name string `query:"name" maxLength:"100" doc:"Saves the announcement. Without it, yamusi deletes the announcement an hour later"`
	body io.Reader
}

func (in *recordingUpload) Resolve(ctx huma.Context) []error {
	if err := ctx.SetReadDeadline(time.Now().Add(recordingTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return []error{err}
	}
	in.body = ctx.BodyReader()
	return nil
}

// AnnouncementNameInput names an announcement.
type AnnouncementNameInput struct {
	Name string `json:"name" minLength:"1" maxLength:"100"`
}

// AnnounceInput says where to play an announcement.
type AnnounceInput struct {
	ZonesInput
	Volume *int `json:"volume,omitempty" minimum:"1" maximum:"100" doc:"Percent, for all zones up to their own maximum. Without it, each zone uses its announcement volume"`
	ResolveInput
}

// AnnounceOutcome is what became of an announcement.
type AnnounceOutcome struct {
	Outcome
	Skipped []string `json:"skipped" doc:"Zones that don't play it, because do not disturb is on"`
	Queued  bool     `json:"queued,omitempty" doc:"It plays after another announcement, so the rest isn't known yet"`
}

func announcementOp(method, path, id, summary string) huma.Operation {
	return houseOp("Announcements", method, "/announcements"+path, id, summary)
}

// audioURL adds the address of the recording to an announcement.
func audioURL(a model.Announcement) model.Announcement {
	a.AudioURL = BasePath + "/announcements/" + a.ID + "/audio"
	return a
}

// Announcements registers the routes for announcements.
func Announcements(s *announce.Service) Feature {
	return func(api huma.API) {
		huma.Register(api, announcementOp(http.MethodGet, "", "list-announcements", "List the saved announcements by name"),
			func(ctx context.Context, _ *struct{}) (*body[announcementList], error) {
				list, err := s.List(ctx)
				for i := range list {
					list[i] = audioURL(list[i])
				}
				return answer(announcementList{list}, err)
			})
		one := func(a model.Announcement, err error) (*body[model.Announcement], error) {
			return answer(audioURL(a), err)
		}
		huma.Register(api, announcementOp(http.MethodGet, "/{id}", "get-announcement", "Get an announcement, saved or not"),
			func(ctx context.Context, in *ItemInput) (*body[model.Announcement], error) {
				return one(s.Get(ctx, in.ID))
			})

		upload := announcementOp(http.MethodPost, "", "upload-announcement", "Upload a recording or an audio file")
		upload.Description = "The body is the file, 50 MiB and 10 minutes at most: WebM, Ogg, MP4, MP3, FLAC, WAV, AIFF, or AAC. " +
			"Yamusi makes all announcements equally loud."
		upload.DefaultStatus = http.StatusCreated
		upload.RequestBody = &huma.RequestBody{Required: true, Content: map[string]*huma.MediaType{
			"application/octet-stream": {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
		}}
		huma.Register(api, upload, func(ctx context.Context, in *recordingUpload) (*body[model.Announcement], error) {
			return one(s.Add(ctx, in.Name, in.body))
		})
		huma.Register(api, announcementOp(http.MethodPatch, "/{id}", "rename-announcement", "Name an announcement. This also saves one that wasn't saved"),
			func(ctx context.Context, in *struct {
				ItemInput
				Body AnnouncementNameInput
			}) (*body[model.Announcement], error) {
				return one(s.Rename(ctx, in.ID, in.Body.Name))
			})
		huma.Register(api, announcementOp(http.MethodDelete, "/{id}", "delete-announcement", "Delete an announcement"),
			func(ctx context.Context, in *ItemInput) (*struct{}, error) { return nil, s.Delete(ctx, in.ID) })

		audio := announcementOp(http.MethodGet, "/{id}/audio", "get-announcement-audio", "Listen to an announcement")
		audio.Description = "Supports range requests."
		audio.Responses = map[string]*huma.Response{
			"200": {Description: "The recording", Content: map[string]*huma.MediaType{
				announcementType: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
			}},
			"default": errorResponse(api),
		}
		huma.Register(api, audio, func(ctx context.Context, in *ItemInput) (*huma.StreamResponse, error) {
			file, version, err := s.Open(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return &huma.StreamResponse{Body: func(ctx huma.Context) {
				defer file.Close()
				r, w := humago.Unwrap(ctx)
				w.Header().Set("Content-Type", announcementType)
				w.Header().Set("ETag", `"`+version+`"`)
				w.Header().Set("Cache-Control", "private, no-cache")
				http.ServeContent(w, r, "", time.Time{}, file)
			}}, nil
		})

		play := announcementOp(http.MethodPost, "/{id}/play", "play-announcement", "Play an announcement in zones")
		play.Description = "It interrupts what the zones play. Afterward, they get back their music, position, source, volume, and power, " +
			"except where someone changed that meanwhile. If another announcement plays, this one waits for it."
		huma.Register(api, WithConflict(api, play), func(ctx context.Context, in *struct {
			ItemInput
			Body AnnounceInput
		}) (*body[AnnounceOutcome], error) {
			if err := in.Body.check(); err != nil {
				return nil, err
			}
			result, err := s.Play(context.WithoutCancel(ctx), announce.Request{
				ID: in.ID, ZoneIDs: in.Body.ZoneIDs, Volume: in.Body.Volume, Resolve: in.Body.Resolve,
			})
			if result == nil {
				result = &announce.Result{}
			}
			done, err := outcome(&result.Outcome, err)
			if err != nil {
				return nil, err
			}
			return &body[AnnounceOutcome]{AnnounceOutcome{
				Outcome: done.Body, Skipped: append([]string{}, result.Skipped...), Queued: result.Queued,
			}}, nil
		})
	}
}
