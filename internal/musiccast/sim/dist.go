package sim

import (
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// noGroup is the group ID of a receiver that isn't linked.
const noGroup = "00000000000000000000000000000000"

// maxClientChanges is how many clients setServerInfo takes at a time.
const maxClientChanges = 9

var groupIDPattern = regexp.MustCompile(`^[0-9A-Fa-f]{32}$`)

// link is how a receiver takes part in a group. The zero value means that it doesn't.
type link struct {
	role  yxc.Role
	group string
	name  string

	// What a leader knows: the zone it sends, and the addresses of its clients.
	zone    string
	clients []string
	status  string
	build   alarm
	// started is true from the first startDistribution on. Before that, nothing is linked yet that a
	// change of the input could end.
	started bool

	// What a client knows. server is the address that the controller sent, if any. leader is nil until the
	// leader has finished linking, and after it ended the group.
	server string
	leader *Receiver
}

// linkedClients returns the receivers that play this one's music.
func (r *Receiver) linkedClients() []*Receiver {
	if r.link.role != yxc.RoleServer {
		return nil
	}
	var clients []*Receiver
	for _, other := range lan.receivers {
		if other.link.leader == r {
			clients = append(clients, other)
		}
	}
	return clients
}

func (r *Receiver) linkChanged() { r.changed("dist", "dist_info_updated", true) }

func (r *Receiver) getDistributionInfo(arguments) (answer, yxc.Code) {
	info := answer{
		"group_id": noGroup, "group_name": r.groupName(), "role": yxc.RoleNone, "status": yxc.LinkWorking,
		"server_zone": yxc.ZoneMain, "client_list": []answer{}, "build_disable": []answer{}, "audio_dropout": false,
	}
	switch r.link.role {
	case yxc.RoleServer:
		clients := []answer{}
		for _, address := range r.link.clients {
			clients = append(clients, answer{"ip_address": address, "data_type": "base"})
		}
		info["client_list"], info["server_zone"], info["status"] = clients, r.link.zone, r.link.status
		info["group_id"], info["role"] = r.link.group, r.link.role
		if take(&r.quirks.HideLeader) {
			info["role"] = yxc.RoleNone
		}
	case yxc.RoleClient:
		info["group_id"], info["role"] = r.link.group, r.link.role
	default:
		// Yamaha documents this trap: a zone on mc_link makes an unlinked receiver say "client".
		if slices.ContainsFunc(r.zones, func(z *zone) bool { return z.input == yxc.InputMCLink }) {
			info["role"] = yxc.RoleClient
		}
	}
	return info, codeOK
}

func (r *Receiver) groupName() string {
	if r.link.name != "" {
		return r.link.name
	}
	return "[Link] " + r.options.Name
}

func (r *Receiver) setGroupName(args arguments) yxc.Code {
	var request struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args.body, &request); err != nil {
		return yxc.CodeInvalidRequest
	}
	r.link.name = request.Name
	r.linkChanged()
	return codeOK
}

type serverRequest struct {
	Group   string   `json:"group_id"`
	Zone    string   `json:"zone"`
	Type    string   `json:"type"`
	Clients []string `json:"client_list"`
}

func (r *Receiver) setServerInfo(args arguments) yxc.Code {
	var request serverRequest
	if err := json.Unmarshal(args.body, &request); err != nil {
		return yxc.CodeInvalidRequest
	}
	if r.link.build.active {
		return yxc.CodeLinking
	}
	if request.Group == "" {
		if r.link.role == yxc.RoleServer {
			r.disband()
		}
		return codeOK
	}
	if request.Zone == "" {
		request.Zone = yxc.ZoneMain
		if r.link.role == yxc.RoleServer {
			request.Zone = r.link.zone
		}
	}
	if !groupIDPattern.MatchString(request.Group) || !r.features.Distribution.CanServe(request.Zone) {
		return yxc.CodeInvalidParameter
	}
	if r.link.role == yxc.RoleClient || (r.link.role == yxc.RoleServer && r.link.group != request.Group) {
		return yxc.CodeGuarded
	}
	return r.changeClients(request)
}

func (r *Receiver) changeClients(request serverRequest) yxc.Code {
	clients := slices.Clone(r.link.clients)
	switch request.Type {
	case string(yxc.AddClients):
		for _, address := range request.Clients {
			if !slices.Contains(clients, address) {
				clients = append(clients, address)
			}
		}
	case string(yxc.RemoveClients):
		clients = slices.DeleteFunc(clients, func(address string) bool {
			return slices.Contains(request.Clients, address)
		})
	default:
		return yxc.CodeInvalidParameter
	}
	if len(request.Clients) > maxClientChanges || len(clients) > r.features.Distribution.MaxClients() {
		return yxc.CodeInvalidParameter
	}
	if r.link.role != yxc.RoleServer {
		r.link.role, r.link.status = yxc.RoleServer, yxc.LinkBuilding
	}
	r.link.group, r.link.zone, r.link.clients = request.Group, request.Zone, clients
	for _, client := range r.linkedClients() {
		if !slices.ContainsFunc(clients, client.isAt) {
			client.loseLeader()
		}
	}
	r.linkChanged()
	return codeOK
}

// startDistribution links the clients after a while. Real receivers accept the request long before the
// group works, too.
func (r *Receiver) startDistribution(args arguments) (answer, yxc.Code) {
	if num, ok := args.number("num"); !ok || num < 0 {
		return nil, yxc.CodeInvalidParameter
	}
	if r.link.role != yxc.RoleServer {
		return nil, yxc.CodeGuarded
	}
	if r.link.build.active {
		return nil, yxc.CodeLinking
	}
	leader := r.zone(r.link.zone)
	if !leader.on || !r.linkable(r.reportedInput(leader)) {
		return nil, yxc.CodeGuarded
	}
	r.link.status, r.link.started = yxc.LinkBuilding, true
	r.linkChanged()
	r.link.build.start(r, r.options.BuildDelay, r.finishLink)
	return nil, codeOK
}

func (r *Receiver) finishLink() {
	if take(&r.quirks.FailLinks) {
		r.disband()
		return
	}
	r.link.clients = slices.DeleteFunc(r.link.clients, func(address string) bool {
		waiting := lan.find(address)
		waiting = slices.DeleteFunc(waiting, func(c *Receiver) bool { return !r.isFollowedBy(c) })
		for _, client := range waiting {
			client.link.leader = r
			client.linkChanged()
			client.playInfoChanged()
		}
		return len(waiting) == 0
	})
	if len(r.link.clients) == 0 {
		r.disband()
		return
	}
	r.link.status = yxc.LinkWorking
	r.linkChanged()
}

// isFollowedBy reports whether setClientInfo prepared a receiver for this one's group.
func (r *Receiver) isFollowedBy(client *Receiver) bool {
	return client != r && client.link.role == yxc.RoleClient && strings.EqualFold(client.link.group, r.link.group) &&
		(client.link.server == "" || r.isAt(client.link.server))
}

// sends reports whether clients can hear the zone that this receiver leads with. Some inputs can't be
// sent.
func (r *Receiver) sends() bool { return r.linkable(r.source(r.zone(r.link.zone))) }

func (r *Receiver) zonesOnLink() []string {
	var ids []string
	for _, z := range r.zones {
		if z.input == yxc.InputMCLink {
			ids = append(ids, z.id)
		}
	}
	return ids
}

// stopDistribution fails while the group is being built. Yamaha says that this can't be canceled.
func (r *Receiver) stopDistribution(arguments) (answer, yxc.Code) {
	switch {
	case r.link.role != yxc.RoleServer:
		return nil, yxc.CodeGuarded
	case r.link.build.active:
		return nil, yxc.CodeLinking
	}
	r.disband()
	return nil, codeOK
}

type clientRequest struct {
	Group  string   `json:"group_id"`
	Zones  []string `json:"zone"`
	Server string   `json:"server_ip_address"`
}

func (r *Receiver) setClientInfo(args arguments) yxc.Code {
	var request clientRequest
	if err := json.Unmarshal(args.body, &request); err != nil {
		return yxc.CodeInvalidRequest
	}
	if r.link.role == yxc.RoleServer {
		return yxc.CodeGuarded
	}
	if request.Group == "" {
		// The leader isn't told, so it still lists this client. Yamaha's steps remove it there next.
		r.forgetGroup()
		return codeOK
	}
	if !groupIDPattern.MatchString(request.Group) || len(request.Zones) == 0 {
		return yxc.CodeInvalidParameter
	}
	for _, id := range request.Zones {
		if z := r.zone(id); z == nil || !z.features.HasInput(yxc.InputMCLink) {
			return yxc.CodeInvalidParameter
		}
	}
	r.forgetGroup()
	r.link.role, r.link.group, r.link.server = yxc.RoleClient, request.Group, request.Server
	for _, id := range request.Zones {
		r.selectInput(r.zone(id), yxc.InputMCLink, false)
	}
	r.linkChanged()
	return codeOK
}

// disband ends the group that this receiver leads.
func (r *Receiver) disband() {
	for _, client := range r.linkedClients() {
		client.loseLeader()
	}
	r.forgetGroup()
}

// loseLeader silences a client. Its zones stay on mc_link, and it still says that it belongs to the
// group, until the controller clears that, too. Whether real clients forget the group by themselves is
// unknown.
func (r *Receiver) loseLeader() {
	r.link.leader = nil
	r.linkChanged()
	r.playInfoChanged()
}

// dropOut is what happens to a group when one of its receivers loses the network.
func (r *Receiver) dropOut() {
	if r.link.role == yxc.RoleServer {
		r.disband()
		return
	}
	leader := r.link.leader
	r.forgetGroup()
	if leader == nil {
		return
	}
	leader.link.clients = slices.DeleteFunc(leader.link.clients, func(address string) bool {
		return r.isAt(address) && !slices.ContainsFunc(leader.linkedClients(), func(c *Receiver) bool { return c.isAt(address) })
	})
	leader.linkChanged()
	if len(leader.link.clients) == 0 {
		leader.disband()
	}
}

func (r *Receiver) forgetGroup() {
	if r.link.role == "" {
		return
	}
	r.link.build.stop()
	wasPlaying := r.link.leader != nil
	r.link = link{name: r.link.name, build: r.link.build}
	r.linkChanged()
	if wasPlaying {
		r.playInfoChanged()
	}
}

// linkedPlayInfo is getPlayInfo on the input mc_link: what the leader plays.
func (r *Receiver) linkedPlayInfo() answer {
	info := r.playInfo()
	leader := r.link.leader
	if leader == nil {
		return info
	}
	source := leader.source(leader.zone(leader.link.zone))
	if !leader.sends() {
		return info
	}
	if source == leader.player.input {
		theirs := leader.ownPlayInfo()
		for _, name := range []string{"playback", "play_time", "total_time", "artist", "album", "track",
			"albumart_url", "albumart_id"} {
			info[name] = theirs[name]
		}
		return info
	}
	info["playback"] = "play"
	info["artist"], info["album"] = leader.zoneName(leader.link.zone), inputName(source)
	return info
}
