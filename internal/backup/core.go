package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// These parts belong to no service of their own.

// longestName is how long names from a backup can be, in characters. The API allows less.
const longestName = 200

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// CheckID returns Damaged if yamusi can't have made an ID. seen notes the IDs so far, because each is unique.
func CheckID(id string, seen map[string]bool) error {
	if !idPattern.MatchString(id) || seen[id] {
		return Damaged(fmt.Sprintf("wrong ID %.80q", id))
	}
	seen[id] = true
	return nil
}

func checkIcon(icon string) error {
	if icon != "" && !slices.Contains(model.Icons, icon) {
		return Damaged(fmt.Sprintf("wrong icon %.80q", icon))
	}
	return nil
}

// then returns the Finish of a part that only has something to do after success.
func then(f func()) func(bool) {
	return func(ok bool) {
		if ok {
			f()
		}
	}
}

// Settings is the part for the general settings. changed is called after a restore.
func Settings(s *store.Store, changed func()) Part { return settingsPart{s, changed} }

type settingsPart struct {
	store   *store.Store
	changed func()
}

func (settingsPart) Name() string { return "settings" }

func (p settingsPart) Export(ctx context.Context, out Out) error {
	settings, err := store.GeneralSettings.Get(ctx, p.store)
	if err != nil {
		return err
	}
	return out.JSON(settings)
}

func (p settingsPart) Prepare(_ context.Context, in In) (Restore, error) {
	settings := store.GeneralSettings.Default
	if err := in.JSON(&settings); err != nil {
		return Restore{}, err
	}
	if !slices.Contains([]string{"hourly", "daily", "weekly", "monthly", "manual"}, settings.ScanEvery) {
		return Restore{}, Damaged("wrong scan interval")
	}
	return Restore{
		Apply:  func(ctx context.Context, tx *store.Tx) error { return store.GeneralSettings.SetTx(ctx, tx, settings) },
		Finish: then(p.changed),
	}, nil
}

// Folders is the part for the music folders. A restore adds those that are missing, and never removes any. add checks
// and saves one.
func Folders(s *store.Store, add func(ctx context.Context, path, name string) error) Part {
	return foldersPart{s, add}
}

type foldersPart struct {
	store *store.Store
	add   func(ctx context.Context, path, name string) error
}

type savedFolder struct {
	Path store.DiskPath `json:"path"`
	Name string         `json:"name"`
}

func (foldersPart) Name() string { return "folders" }

func (p foldersPart) Export(ctx context.Context, out Out) error {
	folders, err := p.store.MusicFolders(ctx)
	list := make([]savedFolder, len(folders))
	for i, f := range folders {
		list[i] = savedFolder{store.DiskPath(f.Path), f.Name}
	}
	if err != nil {
		return err
	}
	return out.JSON(list)
}

func (p foldersPart) Prepare(ctx context.Context, in In) (Restore, error) {
	var list []savedFolder
	if err := in.JSON(&list); err != nil {
		return Restore{}, err
	}
	known, err := p.store.MusicFolders(ctx)
	if err != nil {
		return Restore{}, err
	}
	if len(list) > 1000 {
		return Restore{}, Damaged("too many music folders")
	}
	list = slices.DeleteFunc(list, func(f savedFolder) bool {
		return slices.ContainsFunc(known, func(k model.MusicFolder) bool { return store.SamePath(k.Path, string(f.Path)) })
	})
	ctx = context.WithoutCancel(ctx)
	return Restore{
		Apply: func(context.Context, *store.Tx) error { return nil },
		// Checking a folder can take a while, so it doesn't belong in the transaction.
		Last: func() {
			for _, f := range list {
				if err := p.add(ctx, string(f.Path), store.CleanName(f.Name, longestName)); err != nil {
					in.Warn("Yamusi can't use the music folder " + model.Isolated(store.CleanName(store.ReadablePath(string(f.Path)), longestName)) + ". Add its new place in the settings.")
				}
			}
		},
	}, nil
}

// Receivers is the part for the names, icons, and zone settings of receivers. A restore also adds receivers that aren't
// known yet, because groups and scenes need their zones. Others stay. reload is called afterward.
func Receivers(s *store.Store, reload func()) Part { return receiversPart{s, reload} }

type receiversPart struct {
	store  *store.Store
	reload func()
}

type savedReceiver struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Icon     string      `json:"icon"`
	Model    string      `json:"model"`
	Host     string      `json:"host"`
	Firmware string      `json:"firmware"`
	Features string      `json:"features"`
	AddedAt  time.Time   `json:"addedAt"`
	Zones    []savedZone `json:"zones"`
}

type savedZone struct {
	Key            string `json:"key"`
	ReportedName   string `json:"reportedName"`
	Name           string `json:"name"`
	MaxVolume      int    `json:"maxVolume"`
	AnnounceVolume int    `json:"announceVolume"`
	DoNotDisturb   bool   `json:"doNotDisturb"`
}

func (receiversPart) Name() string { return "receivers" }

func (p receiversPart) Export(ctx context.Context, out Out) error {
	receivers, err := p.store.Receivers(ctx)
	if err != nil {
		return err
	}
	list := make([]savedReceiver, len(receivers))
	for i, r := range receivers {
		list[i] = savedReceiver{r.ID, r.Name, r.Icon, r.Model, r.Host, r.Firmware, r.Features, r.AddedAt, make([]savedZone, len(r.Zones))}
		for j, z := range r.Zones {
			list[i].Zones[j] = savedZone{z.Key, z.ReportedName, z.Name, z.MaxVolume, z.AnnounceVolume, z.DoNotDisturb}
		}
	}
	return out.JSON(list)
}

func (p receiversPart) Prepare(_ context.Context, in In) (Restore, error) {
	var list []savedReceiver
	if err := in.JSON(&list); err != nil {
		return Restore{}, err
	}
	receivers := make([]store.Receiver, len(list))
	seen := map[string]bool{}
	for i, saved := range list {
		if err := CheckID(saved.ID, seen); err != nil {
			return Restore{}, err
		}
		if err := checkIcon(saved.Icon); err != nil {
			return Restore{}, err
		}
		r, err := saved.receiver()
		if err != nil {
			return Restore{}, err
		}
		receivers[i] = r
	}
	return Restore{
		Apply:  func(ctx context.Context, tx *store.Tx) error { return p.store.RestoreReceivers(ctx, tx, receivers) },
		Finish: then(p.reload),
	}, nil
}

var zoneKeys = []string{yxc.ZoneMain, yxc.Zone2, yxc.Zone3, yxc.Zone4}

func (r savedReceiver) receiver() (store.Receiver, error) {
	out := store.Receiver{
		ID: r.ID, Name: store.CleanName(r.Name, longestName), Icon: r.Icon, Model: store.CleanName(r.Model, longestName),
		Host: r.Host, Firmware: store.CleanName(r.Firmware, longestName), Features: r.Features, AddedAt: r.AddedAt,
	}
	// A receiver has an address, and nothing else that yamusi would connect to.
	if _, err := netip.ParseAddr(r.Host); err != nil {
		if _, err := netip.ParseAddrPort(r.Host); err != nil {
			return out, Damaged("wrong address of a receiver")
		}
	}
	if len(r.Features) > 1<<20 || r.Features != "" && !json.Valid([]byte(r.Features)) {
		return out, Damaged("wrong report of a receiver")
	}
	if err := CheckTimes(r.AddedAt); err != nil {
		return out, err
	}
	keys := map[string]bool{}
	for _, z := range r.Zones {
		if !slices.Contains(zoneKeys, z.Key) || keys[z.Key] {
			return out, Damaged("wrong zone")
		}
		keys[z.Key] = true
		if z.MaxVolume < 1 || z.MaxVolume > 100 || z.AnnounceVolume < 1 || z.AnnounceVolume > 100 {
			return out, Damaged("wrong volume of a zone")
		}
		out.Zones = append(out.Zones, store.Zone{
			ID: store.ZoneID(r.ID, z.Key), ReceiverID: r.ID, Key: z.Key, ReportedName: store.CleanName(z.ReportedName, longestName),
			ZoneSettings: store.ZoneSettings{
				Name: store.CleanName(z.Name, longestName), MaxVolume: z.MaxVolume, AnnounceVolume: z.AnnounceVolume, DoNotDisturb: z.DoNotDisturb,
			},
		})
	}
	return out, nil
}

// Groups is the part for the saved groups. changed is called after a restore.
func Groups(s *store.Store, changed func()) Part { return groupsPart{s, changed} }

type groupsPart struct {
	store   *store.Store
	changed func()
}

type savedGroup struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Icon  string   `json:"icon"`
	Zones []string `json:"zones"`
}

func (groupsPart) Name() string { return "groups" }

func (p groupsPart) Export(ctx context.Context, out Out) error {
	groups, err := p.store.Groups(ctx)
	if err != nil {
		return err
	}
	list := make([]savedGroup, len(groups))
	for i, g := range groups {
		list[i] = savedGroup{g.ID, g.Name, g.Icon, g.ZoneIDs}
	}
	return out.JSON(list)
}

func (p groupsPart) Prepare(_ context.Context, in In) (Restore, error) {
	var list []savedGroup
	if err := in.JSON(&list); err != nil {
		return Restore{}, err
	}
	groups := make([]model.Group, len(list))
	seen := map[string]bool{}
	for i, g := range list {
		if err := CheckID(g.ID, seen); err != nil {
			return Restore{}, err
		}
		if err := checkIcon(g.Icon); err != nil {
			return Restore{}, err
		}
		groups[i] = model.Group{ID: g.ID, Name: store.CleanName(g.Name, longestName), Icon: g.Icon, ZoneIDs: g.Zones}
		if groups[i].Name == "" {
			return Restore{}, Damaged("a group without a name")
		}
	}
	return Restore{
		Apply: func(ctx context.Context, tx *store.Tx) error {
			dropped, err := p.store.ReplaceGroups(ctx, tx, groups)
			WarnZones(in, dropped)
			return err
		},
		Finish: then(p.changed),
	}, nil
}

// WarnZones says that groups, scenes, or schedules lost zones.
func WarnZones(in In, names []string) {
	for _, name := range names {
		in.Warn(model.Isolated(name) + " lost zones that yamusi doesn't know. Check it.")
	}
}

// WarnMusic says that the library doesn't have what a scene or schedule plays.
func WarnMusic(in In, name string) {
	in.Warn("The library doesn't have the music of " + model.Isolated(name) + ". Restore again after a scan, or choose something else.")
}

func count(n int, one, more string) string {
	if n == 1 {
		return one
	}
	return strings.Replace(more, "%d", fmt.Sprint(n), 1)
}
