package model

// Scene sets zones and volumes, and can start something.
type Scene struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Icon  string      `json:"icon"`
	Zones []SceneZone `json:"zones"`
	// Item is nil if the scene leaves the music alone.
	Item *PlayItem `json:"item,omitempty" doc:"What starts in the zones that aren't turned off. Missing if the scene leaves the music alone"`
	// ItemName is its last known name if it is gone.
	ItemName string `json:"itemName,omitempty" doc:"The name of the item, for display"`
	Missing  bool   `json:"missing,omitempty" doc:"True if the item was deleted"`
}

// SceneZone is what a scene does with a zone.
type SceneZone struct {
	ZoneID string `json:"zoneId" minLength:"1"`
	Off    bool   `json:"off,omitempty" doc:"Turn the zone off"`
	Volume *int   `json:"volume,omitempty" minimum:"0" maximum:"100" doc:"Missing to leave the volume alone"`
}

// SceneDraft is what zones do now, to save it as a scene.
type SceneDraft struct {
	Zones    []SceneZone `json:"zones"`
	Item     *PlayItem   `json:"item,omitempty" doc:"What plays there, if a scene can start it"`
	ItemName string      `json:"itemName,omitempty"`
	Problem  string      `json:"problem,omitempty" doc:"Why there is no item although something plays"`
}
