package check

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// testLink links the first two receivers that can be linked.
func (c *checker) testLink(ctx context.Context, playing []*device) {
	leader, client := linkable(playing)
	if leader == nil {
		c.test(ctx, subject{label: "Linking"}, "Link two receivers", func(context.Context) (string, error) {
			return "", skipError("it needs two receivers that play music and can be linked")
		})
		return
	}
	both := subject{leader.label + " with " + client.label, []string{leader.info.DeviceID, client.info.DeviceID}}
	c.printf("Linking can take %.0f minutes.\n", c.pace.link.Minutes())
	linked := c.test(ctx, both, "Link them", func(ctx context.Context) (string, error) {
		return c.link(ctx, leader, client)
	})
	if linked {
		c.listen(ctx, both, "In sync", c.words.Together,
			"the receivers don't play together")
	}
	c.test(ctx, both, "Unlink them", func(ctx context.Context) (string, error) {
		for _, d := range []*device{leader, client} {
			if err := c.leaveGroup(ctx, d); err != nil {
				return "", err
			}
		}
		status, err := client.client.GetStatus(ctx, yxc.ZoneMain)
		if err != nil {
			return "", err
		}
		return "the client is on the input " + status.Input, nil
	})
	c.silence(ctx, leader)
}

func linkable(devices []*device) (leader, client *device) {
	for _, a := range devices {
		for _, b := range devices {
			zone, ok := b.features.Zone(yxc.ZoneMain)
			if a != b && ok && zone.HasInput(yxc.InputMCLink) && a.features.Distribution.CanServe(yxc.ZoneMain) &&
				a.features.Distribution.CanLead(&b.features.Distribution) {
				return a, b
			}
		}
	}
	return nil, nil
}

func (c *checker) link(ctx context.Context, leader, client *device) (string, error) {
	t, err := c.music.tone(ctx, leader.Host, lowPitch, 0, longTone)
	if err != nil {
		return "", err
	}
	if _, err := c.play(ctx, leader, yxc.ZoneMain, t); err != nil {
		return "", err
	}
	if err := c.prepare(ctx, client, yxc.ZoneMain, ""); err != nil {
		return "", err
	}
	group, began := yxc.NewGroupID(), time.Now()
	err = client.client.SetClientInfo(ctx, yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}, ServerIP: leader.Host})
	if err != nil {
		return "", during("prepare the client", err)
	}
	err = leader.client.SetServerInfo(ctx, yxc.ServerInfo{
		GroupID: group, Zone: yxc.ZoneMain, Change: yxc.AddClients, Clients: []string{client.Host},
	})
	if err != nil {
		return "", during("prepare the leader", err)
	}
	if err := leader.client.StartDistribution(ctx, 0); err != nil {
		return "", during("start", err)
	}
	if err := c.awaitLink(ctx, leader, client); err != nil {
		return "", err
	}
	took := time.Since(began)
	return c.inspectLink(ctx, leader, client, t, took)
}

func (c *checker) awaitLink(ctx context.Context, leader, client *device) error {
	var last string
	err := c.await(ctx, c.pace.link, func(ctx context.Context) (bool, error) {
		info, err := leader.client.GetDistributionInfo(ctx)
		if err != nil {
			return false, err
		}
		last = info.Status
		if !info.InGroup() {
			last = "not linked"
		}
		listed := false
		for _, l := range info.Clients {
			listed = listed || l.IPAddress == client.Host
		}
		return info.InGroup() && listed && info.Status == yxc.LinkWorking, nil
	})
	if errors.Is(err, errTooLong) {
		return problem{text: fmt.Sprintf("it wasn't ready after %.0f s. The last status is %q", c.pace.link.Seconds(), last)}
	}
	return err
}

// inspectLink checks the result from both sides, and describes it.
func (c *checker) inspectLink(ctx context.Context, leader, client *device, t track, took time.Duration) (string, error) {
	detail := "working after " + seconds(took)
	source, err := leader.client.GetStatus(ctx, yxc.ZoneMain)
	if err != nil {
		return "", err
	}
	if source.LinkControl != "" {
		detail += ", link control " + source.LinkControl
	}
	follower, err := client.client.GetStatus(ctx, yxc.ZoneMain)
	if err != nil {
		return "", err
	}
	if follower.Input != yxc.InputMCLink {
		if err := c.setInput(ctx, client, yxc.ZoneMain, yxc.InputMCLink); err != nil {
			return "", err
		}
		detail += ", but the client needed help to select mc_link"
	}
	if err := pause(ctx, c.pace.hold); err != nil {
		return "", err
	}
	theirs, err := client.client.GetDistributionInfo(ctx)
	if err != nil {
		return "", err
	}
	if !theirs.InGroup() || theirs.Role() != yxc.RoleClient {
		return "", problem{text: "the client left the group"}
	}
	now, err := leader.playing(ctx)
	if err != nil {
		return "", err
	}
	if !now.isOn(t) {
		return "", problem{text: "the music stopped"}
	}
	return detail, nil
}

// leaveGroup unlinks a receiver, if it is linked.
func (c *checker) leaveGroup(ctx context.Context, d *device) error {
	info, err := d.client.GetDistributionInfo(ctx)
	if err != nil || !info.InGroup() {
		return err
	}
	if info.Role() == yxc.RoleServer {
		err = c.endGroup(ctx, d)
	} else {
		err = d.client.ClearClientInfo(ctx)
	}
	if err != nil {
		return err
	}
	return c.await(ctx, c.pace.react, func(ctx context.Context) (bool, error) {
		info, err := d.client.GetDistributionInfo(ctx)
		return err == nil && !info.InGroup(), err
	})
}

// endGroup dissolves the group of a leader. While a leader still links, it refuses that.
func (c *checker) endGroup(ctx context.Context, d *device) error {
	var err error
	waited := c.await(ctx, c.pace.link, func(ctx context.Context) (bool, error) {
		// A group that never worked can't be stopped, but still has to be cleared.
		if err = d.client.StopDistribution(ctx); err == nil || yxc.ErrorCode(err) != 0 {
			err = d.client.ClearServerInfo(ctx)
		}
		code := yxc.ErrorCode(err)
		return code != yxc.CodeLinking && code != yxc.CodeUnlinking, nil
	})
	if waited != nil {
		return waited
	}
	return err
}
