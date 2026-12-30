package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Receiver is what yamusi remembers about a receiver. The live state is in model.Receiver.
type Receiver struct {
	ID string
	// Name is the name people chose, or one with a number. When it is empty, show the model.
	Name     string
	Icon     string
	Model    string
	Host     string
	Firmware string
	// Features is the last capability report as JSON, or empty. It lets the zones and inputs of a
	// receiver be known while it is off.
	Features string
	AddedAt  time.Time
	Zones    []Zone
}

// Zone is what yamusi remembers about a zone.
type Zone struct {
	ID         string
	ReceiverID string
	// Key is the receiver's own name for it, such as main or zone2.
	Key string
	// ReportedName is the name set in the receiver.
	ReportedName string
	ZoneSettings
}

// ZoneSettings is what people can change about a zone.
type ZoneSettings struct {
	// Name is the name people chose. It is empty to use the receiver's.
	Name           string
	MaxVolume      int
	AnnounceVolume int
	DoNotDisturb   bool
}

// DisplayName returns the name to show for the receiver.
func (r Receiver) DisplayName() string {
	if r.Name != "" {
		return r.Name
	}
	return r.Model
}

// DisplayName returns the name to show for the zone.
func (z Zone) DisplayName() string {
	switch {
	case z.Name != "":
		return z.Name
	case z.ReportedName != "":
		return z.ReportedName
	}
	return z.Key
}

// ReceiverReport is what a receiver says about itself.
type ReceiverReport struct {
	ID       string
	Model    string
	Host     string
	Firmware string
	Features string
	Zones    []ZoneReport
}

// ZoneReport is what a receiver says about one of its zones.
type ZoneReport struct {
	Key  string
	Name string
}

// SaveReport remembers a receiver, or updates what is known about it. It never touches what
// people chose. A zone that is missing from the report is kept, so that one odd answer can't
// erase its settings and group memberships. An empty Features keeps the previous report.
//
// A new receiver of a model that is there already gets a number, such as "RX-S602 2". Otherwise nobody
// could tell them or their zones apart.
func (s *Store) SaveReport(ctx context.Context, r ReceiverReport) error {
	if r.ID == "" || r.Host == "" {
		return fmt.Errorf("%w: the receiver's answer was incomplete. Try again", ErrInvalid)
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		name, err := freeName(ctx, tx, r.ID, r.Model)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO receivers (id, name, model, host, firmware, features, added_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				model = excluded.model, host = excluded.host, firmware = excluded.firmware,
				features = CASE excluded.features WHEN '' THEN features ELSE excluded.features END`,
			r.ID, name, r.Model, r.Host, r.Firmware, r.Features, s.now().UnixMilli())
		if err != nil {
			return err
		}
		for _, z := range r.Zones {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO zones (id, receiver_id, key, reported_name) VALUES (?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET reported_name = excluded.reported_name`,
				ZoneID(r.ID, z.Key), r.ID, z.Key, z.Name)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("save receiver %s: %w", r.ID, err)
	}
	return nil
}

// freeName returns a name for a new receiver, or "" if its model name is free.
func freeName(ctx context.Context, tx *sql.Tx, id, model string) (string, error) {
	name := ""
	for number := 2; ; number++ {
		var taken bool
		err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM receivers
				WHERE id <> ? AND CASE name WHEN '' THEN model ELSE name END = ? COLLATE NOCASE)`,
			id, cmp.Or(name, model)).Scan(&taken)
		if err != nil || !taken {
			return name, err
		}
		name = fmt.Sprintf("%s %d", model, number)
	}
}

// ZoneID returns the ID of a receiver's zone.
func ZoneID(receiverID, key string) string { return receiverID + "." + key }

// Receivers lists the receivers with their zones, in the order they were added, which never
// changes.
func (s *Store) Receivers(ctx context.Context) ([]Receiver, error) {
	var receivers []Receiver
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		receivers, err = queryAll(ctx, tx, scanReceiver, `
			SELECT id, name, icon, model, host, firmware, features, added_at
			FROM receivers ORDER BY added_at, id`)
		if err != nil {
			return err
		}
		zones, err := queryAll(ctx, tx, scanZone, `
			SELECT id, receiver_id, key, reported_name, name, max_volume, announce_volume, do_not_disturb
			FROM zones ORDER BY key`) // "main" sorts before "zone2".
		if err != nil {
			return err
		}
		byReceiver := map[string][]Zone{}
		for _, z := range zones {
			byReceiver[z.ReceiverID] = append(byReceiver[z.ReceiverID], z)
		}
		for i := range receivers {
			receivers[i].Zones = byReceiver[receivers[i].ID]
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list receivers: %w", err)
	}
	return receivers, nil
}

// UpdateReceiver saves the name and icon people chose. An empty name goes back to the default.
func (s *Store) UpdateReceiver(ctx context.Context, id, name, icon string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, "UPDATE receivers SET name = ?, icon = ? WHERE id = ?",
			cleanText(name), icon, id)
	})
	if err != nil {
		return fmt.Errorf("update receiver %s: %w", id, err)
	}
	return nil
}

// UpdateZone saves the settings of a zone.
func (s *Store) UpdateZone(ctx context.Context, id string, z ZoneSettings) error {
	if err := z.validate(); err != nil {
		return err
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, `
			UPDATE zones SET name = ?, max_volume = ?, announce_volume = ?, do_not_disturb = ? WHERE id = ?`,
			cleanText(z.Name), z.MaxVolume, z.AnnounceVolume, z.DoNotDisturb, id)
	})
	if err != nil {
		return fmt.Errorf("update zone %s: %w", id, err)
	}
	return nil
}

func (z ZoneSettings) validate() error {
	if z.MaxVolume < 1 || z.MaxVolume > 100 {
		return fmt.Errorf("%w: maximum volume must be from 1 to 100", ErrInvalid)
	}
	if z.AnnounceVolume < 1 || z.AnnounceVolume > 100 {
		return fmt.Errorf("%w: announcement volume must be from 1 to 100", ErrInvalid)
	}
	return nil
}

// DeleteReceiver forgets a receiver, its zones, and their settings. Groups and scenes lose those zones, and
// are deleted if no zone is left.
func (s *Store) DeleteReceiver(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := execOne(ctx, tx, "DELETE FROM receivers WHERE id = ?", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"DELETE FROM zone_groups WHERE id NOT IN (SELECT group_id FROM zone_group_members)")
		if err != nil {
			return err
		}
		return deleteEmptyScenes(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("delete receiver %s: %w", id, err)
	}
	return nil
}

func scanReceiver(row scanner) (Receiver, error) {
	var r Receiver
	var added int64
	err := row.Scan(&r.ID, &r.Name, &r.Icon, &r.Model, &r.Host, &r.Firmware, &r.Features, &added)
	r.AddedAt = fromMillis(added)
	return r, err
}

func scanZone(row scanner) (Zone, error) {
	var z Zone
	err := row.Scan(&z.ID, &z.ReceiverID, &z.Key, &z.ReportedName,
		&z.Name, &z.MaxVolume, &z.AnnounceVolume, &z.DoNotDisturb)
	return z, err
}
