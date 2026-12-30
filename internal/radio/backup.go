package radio

import (
	"context"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/store"
)

// Backup is the part for the saved stations.
func (s *Service) Backup() backup.Part { return backupPart{s} }

type backupPart struct{ *Service }

type savedStation struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	URL            string `json:"url"`
	Favicon        string `json:"favicon,omitempty"`
	RadioBrowserID string `json:"radioBrowserId,omitempty"`
}

func (backupPart) Name() string { return "stations" }

func (p backupPart) Export(ctx context.Context, out backup.Out) error {
	stations, err := p.store.Stations(ctx)
	if err != nil {
		return err
	}
	list := make([]savedStation, len(stations))
	for i, st := range stations {
		list[i] = savedStation(st)
	}
	return out.JSON(list)
}

func (p backupPart) Prepare(_ context.Context, in backup.In) (backup.Restore, error) {
	var list []savedStation
	if err := in.JSON(&list); err != nil {
		return backup.Restore{}, err
	}
	stations := make([]store.Station, len(list))
	ids, addresses, found := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, saved := range list {
		if err := backup.CheckID(saved.ID, ids); err != nil {
			return backup.Restore{}, err
		}
		st := store.Station(saved)
		st.Name = store.CleanStationName(st.Name)
		address, err := cleanAddress(st.URL)
		if err != nil || st.Name == "" || address != st.URL || addresses[st.URL] || len(st.Favicon) > maxAddress {
			return backup.Restore{}, backup.Damaged("wrong station")
		}
		if id := st.RadioBrowserID; id != "" && (!uuidFormat.MatchString(id) || found[id]) {
			return backup.Restore{}, backup.Damaged("wrong ID of Radio Browser")
		}
		addresses[st.URL], found[st.RadioBrowserID] = true, true
		stations[i] = st
	}
	return backup.Restore{
		Apply: func(ctx context.Context, tx *store.Tx) error { return p.store.ReplaceStations(ctx, tx, stations) },
		Finish: func(ok bool) {
			if ok {
				p.onChange()
			}
		},
	}, nil
}
