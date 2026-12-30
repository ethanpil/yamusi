package model

import "time"

// Announcement is a recording to play in zones.
type Announcement struct {
	ID       string  `json:"id"`
	Name     string  `json:"name,omitempty" doc:"Missing until the announcement is saved"`
	Saved    bool    `json:"saved" doc:"False for one that yamusi deletes an hour after its upload"`
	Duration float64 `json:"duration" doc:"Seconds"`
	AudioURL string  `json:"audioUrl" doc:"Where to listen to it in the browser"`

	CreatedAt time.Time `json:"createdAt"`
}
