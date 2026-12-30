package model

import "time"

// SchedulePlan is what people choose for a schedule. Its dates and times are local ones of the server.
type SchedulePlan struct {
	Name    string `json:"name" minLength:"1" maxLength:"60"`
	Enabled bool   `json:"enabled"`
	// Date is for a schedule that runs once. Weekdays are for all others.
	Date     string    `json:"date,omitempty" format:"date" doc:"For a schedule that runs once, such as 2026-12-31. Leave out weekdays then"`
	Weekdays []Weekday `json:"weekdays,omitempty" maxItems:"7" enum:"monday,tuesday,wednesday,thursday,friday,saturday,sunday" doc:"For a schedule that runs every week. Leave out date then"`
	Start    string    `json:"start" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" patternDescription:"HH:MM" doc:"Such as 07:30"`
	// End and Length are two ways to say when it ends. Without both, it ends with its music.
	End    string `json:"end,omitempty" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" patternDescription:"HH:MM" doc:"Such as 08:15. A time before the start is on the next day"`
	Length int    `json:"length,omitempty" minimum:"1" maximum:"1440" doc:"Minutes, instead of end. Stations, inputs, tuners, presets, and what repeats need one of both"`
	// Item or SceneID is what it starts.
	Item    *PlayItem `json:"item,omitempty" doc:"What to play. Leave it out for a scene"`
	SceneID string    `json:"sceneId,omitempty"`
	ZoneIDs []string  `json:"zoneIds,omitempty" maxItems:"200" doc:"Not for scenes, which have their own"`
	Volume  *int      `json:"volume,omitempty" minimum:"0" maximum:"100" doc:"Each zone gets it, up to its own maximum. Missing to leave it alone. Scenes and announcements have their own"`
	FadeIn  int       `json:"fadeIn,omitempty" minimum:"0" maximum:"60" doc:"Minutes in which the volume rises from 0. Not for scenes and announcements"`
	Repeat  string    `json:"repeat,omitempty" enum:"off,all,one" doc:"Only for songs. Off if it is missing"`
}

// Weekday is the English name of a day in lowercase, such as monday.
type Weekday string

// Schedule is a saved schedule with what comes of it.
type Schedule struct {
	ID string `json:"id"`
	SchedulePlan
	// ItemName is its last known name if it is gone.
	ItemName string `json:"itemName" doc:"The name of the item or scene, for display"`
	Missing  bool   `json:"missing,omitempty" doc:"True if the item or scene was deleted"`
	// Next and NextEnd aren't there if it won't run again. NextEnd isn't there if it ends with its music.
	Next    *time.Time `json:"next,omitempty" doc:"The next start, in the server's time zone"`
	NextEnd *time.Time `json:"nextEnd,omitempty" doc:"Missing if it ends with its music"`
	Skipped *time.Time `json:"skipped,omitempty" doc:"The start that people chose to skip"`
	// Running says that it plays now.
	Running bool       `json:"running"`
	EndsAt  *time.Time `json:"endsAt,omitempty" doc:"While it runs: when it ends. Missing if it ends with its music"`
}
