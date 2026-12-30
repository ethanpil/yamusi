package yxc

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
)

// Role is the part that a receiver plays in a linked group.
type Role string

// Roles.
const (
	RoleNone   Role = "none"
	RoleServer Role = "server"
	RoleClient Role = "client"
)

// Values of DistributionInfo.Status, which only the leader reports.
const (
	LinkBuilding = "building"
	LinkWorking  = "working"
	LinkDeleting = "deleting"
)

// ClientChange says what SetServerInfo does with the clients it names.
type ClientChange string

// Client changes.
const (
	AddClients    ClientChange = "add"
	RemoveClients ClientChange = "remove"
)

// maxGroupName is the longest group name in bytes.
const maxGroupName = 128

// DistributionInfo is how a receiver is linked.
type DistributionInfo struct {
	GroupID   string `json:"group_id"`
	GroupName string `json:"group_name"`
	// ReportedRole is sometimes wrong. Use Role.
	ReportedRole Role   `json:"role"`
	Status       string `json:"status"`
	// ServerZone is the zone whose music the leader sends.
	ServerZone string `json:"server_zone"`
	Clients    []struct {
		IPAddress string `json:"ip_address"`
		DataType  string `json:"data_type"`
	} `json:"client_list"`
	BuildDisabled []struct {
		Role    Role     `json:"role"`
		Reasons []string `json:"reasons"`
	} `json:"build_disable"`
	AudioDropout bool `json:"audio_dropout"`
}

// InGroup reports whether the receiver belongs to a group.
func (d *DistributionInfo) InGroup() bool { return strings.Trim(d.GroupID, "0") != "" }

// Role corrects the reported role. Receivers outside of a group say "client" when a zone is on
// mc_link, and leaders sometimes say "none".
func (d *DistributionInfo) Role() Role {
	switch {
	case !d.InGroup():
		return RoleNone
	case d.ReportedRole == RoleNone && len(d.Clients) > 0:
		return RoleServer
	default:
		return d.ReportedRole
	}
}

// ServerInfo makes a receiver the leader of a group, or changes its clients.
type ServerInfo struct {
	GroupID string `json:"group_id"`
	// Zone is the zone whose music goes to the clients. Empty keeps the current one.
	Zone   string       `json:"zone,omitzero"`
	Change ClientChange `json:"type,omitzero"`
	// Clients holds IP addresses, at most 9 at a time.
	Clients []string `json:"client_list,omitempty"`
}

// ClientInfo makes a receiver follow a leader. A receiver that leads must stop doing so first.
type ClientInfo struct {
	GroupID string `json:"group_id"`
	// Zones are the zones that will play the leader's music.
	Zones []string `json:"zone,omitempty"`
	// ServerIP is the leader's IP address.
	ServerIP string `json:"server_ip_address,omitzero"`
}

// NewGroupID returns a random ID for a new group: 32 hexadecimal digits.
func NewGroupID() string {
	var id [16]byte
	// Read never fails. It ends the program if the system has no randomness.
	_, _ = rand.Read(id[:])
	return fmt.Sprintf("%X", id)
}

// GetDistributionInfo returns how the receiver is linked.
func (c *Client) GetDistributionInfo(ctx context.Context) (*DistributionInfo, error) {
	var info DistributionInfo
	if err := c.get(ctx, "dist/getDistributionInfo", "", &info); err != nil {
		return nil, err
	}
	// The specification's own examples have spaces around the status.
	info.Status = strings.TrimSpace(info.Status)
	if info.ServerZone == "" {
		info.ServerZone = ZoneMain
	}
	return &info, nil
}

// SetServerInfo makes the receiver a leader or changes its clients. StartDistribution applies it.
func (c *Client) SetServerInfo(ctx context.Context, info ServerInfo) error {
	return c.post(ctx, "dist/setServerInfo", info)
}

// ClearServerInfo ends the receiver's role as a leader.
func (c *Client) ClearServerInfo(ctx context.Context) error {
	return c.SetServerInfo(ctx, ServerInfo{})
}

// SetClientInfo makes the receiver a client.
func (c *Client) SetClientInfo(ctx context.Context, info ClientInfo) error {
	return c.post(ctx, "dist/setClientInfo", info)
}

// ClearClientInfo ends the receiver's role as a client.
func (c *Client) ClearClientInfo(ctx context.Context) error {
	return c.SetClientInfo(ctx, ClientInfo{})
}

// StartDistribution makes the leader apply SetServerInfo. The answer comes before the group works.
//
// linked is how many clients there are in the whole house, in all groups together, counted before
// this change. The specification only calls it the "distribution number", but its examples count
// clients like this, and so does Home Assistant.
func (c *Client) StartDistribution(ctx context.Context, linked int) error {
	return c.call(ctx, request{
		endpoint: "dist/startDistribution",
		query:    number("num", linked),
		patience: slowFactor,
	}, nil)
}

// StopDistribution makes the leader stop sending its music.
func (c *Client) StopDistribution(ctx context.Context) error {
	return c.call(ctx, request{endpoint: "dist/stopDistribution", patience: slowFactor}, nil)
}

// SetGroupName names the group. Receivers forget it without power. An empty name restores the
// default.
func (c *Client) SetGroupName(ctx context.Context, name string) error {
	if len(name) > maxGroupName {
		// Cut whole characters only.
		name = strings.ToValidUTF8(name[:maxGroupName], "")
	}
	return c.post(ctx, "dist/setGroupName", map[string]string{"name": name})
}

func (c *Client) post(ctx context.Context, endpoint string, body any) error {
	return c.call(ctx, request{endpoint: endpoint, body: body, patience: slowFactor}, nil)
}
