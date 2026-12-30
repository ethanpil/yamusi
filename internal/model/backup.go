package model

import "time"

// RestoreResult says how a restore went.
type RestoreResult struct {
	CreatedAt time.Time `json:"createdAt" doc:"When the backup was made"`
	Copy      string    `json:"copy" doc:"The copy of how everything was before, to go back"`
	Warnings  []string  `json:"warnings" doc:"What isn't complete, in sentences for people"`
}

// BackupCopy is a backup that yamusi made by itself before a restore.
type BackupCopy struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size" doc:"Bytes"`
	CreatedAt time.Time `json:"createdAt"`
}
