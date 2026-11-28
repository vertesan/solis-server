package invite

import (
	"context"
	"github.com/vertesan/solis-server/internal/db/store/opmaster"
	"github.com/vertesan/solis-server/internal/db/store/opuser"
	"github.com/vertesan/solis-server/internal/proto/papi"
	"github.com/vertesan/solis-server/internal/proto/penum"
	"github.com/vertesan/solis-server/internal/server/rpc/servers/internal/viber"
	"time"
)

type InviteServer struct{ papi.UnimplementedInviteServer }

type guest struct {
	link    *opuser.InviteLink
	profile *opuser.SocialProfile
	clears  int64
}

func guests(ctx context.Context, host string, now int64) ([]guest, error) {
	rows, err := opuser.InvitedGuests(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.Guest)
	}
	profiles, err := opuser.SocialProfiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	areas, err := opmaster.FindAllAreas(ctx)
	if err != nil {
		return nil, err
	}
	main := map[string]int{}
	for _, a := range areas {
		if a.Type == penum.AreaType_AreaType_Main {
			main[a.Id] = len(a.QuestIds)
		}
	}
	counts, err := opuser.InviteAreaCounts(ctx, ids, main)
	if err != nil {
		return nil, err
	}
	var result []guest
	var expired []string
	for _, r := range rows {
		p := profiles[r.Guest]
		if p == nil || now-p.User.LastLoginTime >= 30*24*time.Hour.Milliseconds() {
			expired = append(expired, r.Guest)
			continue
		}
		result = append(result, guest{r, p, counts[r.Guest]})
	}
	return result, opuser.DetachInvites(ctx, host, expired)
}
func forbidCycle(ctx context.Context, host, guest string) error {
	seen := map[string]bool{guest: true}
	for id := host; id != ""; {
		if seen[id] {
			return viber.FailedPreconditionf("invitation cycle")
		}
		seen[id] = true
		// Ancestors are locked as well as endpoints so concurrent links cannot
		// jointly close a cycle across two existing chains.
		if err := opuser.LockSocialAccounts(ctx, id); err != nil {
			return err
		}
		parent, err := opuser.InvitedBy(ctx, id)
		if err != nil {
			return err
		}
		if parent == nil {
			return nil
		}
		id = parent.Host
	}
	return nil
}
