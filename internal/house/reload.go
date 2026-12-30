package house

import (
	"context"
	"slices"
)

// Reload reads the receivers from the database again, after a backup was restored. It also starts with those that are new
// there. Receivers that people removed count as wanted again then.
func (h *House) Reload(ctx context.Context) error {
	if err := h.adopting.take(ctx); err != nil {
		return err
	}
	defer h.adopting.release()
	saved, err := h.store.Receivers(ctx)
	if err != nil {
		return err
	}
	var added []*device
	h.remember(ctx, func(m *memory) {
		for _, r := range saved {
			if slices.ContainsFunc(h.devices, func(d *device) bool { return d.id == r.ID }) {
				continue
			}
			d := h.newDevice(r)
			h.devices, added = append(h.devices, d), append(added, d)
			m.Forgotten = remove(m.Forgotten, r.ID)
			delete(h.removed, r.ID)
		}
	})
	for _, d := range added {
		h.start(d)
	}
	return h.reload(ctx)
}
