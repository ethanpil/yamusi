package store

import "github.com/ethanpil/yamusi/internal/model"

// GeneralSettings holds what people change on the settings page. It lives here, and not in the
// API, because the features that obey it can't import the API.
var GeneralSettings = Setting[model.Settings]{
	Key:     "general",
	Default: model.Settings{ScanEvery: "daily", RadioSearch: true},
}
