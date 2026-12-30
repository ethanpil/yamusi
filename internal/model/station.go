package model

// Station is a radio station that people saved.
type Station struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	ArtURL string `json:"artUrl,omitempty"`
	// FoundID is missing if people entered the address.
	FoundID string `json:"foundId,omitempty" doc:"Its ID in search results. A stream has this ID if it was played from there"`
}

// FoundStation is a result of a search for stations.
type FoundStation struct {
	ID          string   `json:"id" doc:"Plays the station as an item of kind station, or saves it"`
	Name        string   `json:"name"`
	ArtURL      string   `json:"artUrl,omitempty"`
	Tags        []string `json:"tags" doc:"Genres and topics, in lower case"`
	CountryCode string   `json:"countryCode,omitempty" doc:"Two letters, as in ISO 3166-1"`
	Codec       string   `json:"codec,omitempty" doc:"Such as MP3"`
	Bitrate     int      `json:"bitrate,omitempty" doc:"kbit/s"`
	SavedID     string   `json:"savedId,omitempty" doc:"The ID of the saved station, if it is saved"`
}

// StationSearch is a part of the results of a search for stations, the most popular first.
type StationSearch struct {
	Items []FoundStation `json:"items"`
	More  bool           `json:"more" doc:"True if there are more results"`
}

// StationCountry is a country with stations.
type StationCountry struct {
	Code         string `json:"code" doc:"Two letters, as in ISO 3166-1"`
	Name         string `json:"name" doc:"In English"`
	StationCount int    `json:"stationCount"`
}

// StationTag is a genre or topic with stations.
type StationTag struct {
	Name         string `json:"name"`
	StationCount int    `json:"stationCount"`
}
