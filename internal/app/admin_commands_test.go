package app

import (
	"context"
	"strings"
	"testing"

	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

func adminCommand(user, group, sub string, options map[string]string) ports.Interaction {
	in := command(user, "admin", sub, options)
	in.SubcommandGroup = group
	return in
}

func TestAdminConfirmationCancellationAndReplayAreInert(t *testing.T) {
	svc, fake, _, _ := newService(t, "admin")
	handle(t, svc, adminCommand("admin", "economy", "adjust", map[string]string{
		"user": "member", "amount": "-10", "reason": "correction",
	}))
	confirmation := fake.lastMessage(t)
	handle(t, svc, ports.Interaction{GuildID: testGuild, Kind: ports.InteractionComponent, User: ports.User{ID: "admin"}, CustomID: confirmation.Components[1].CustomID})
	if reply := fake.lastReply(t); reply != "Admin action cancelled." {
		t.Fatalf("cancel reply = %q", reply)
	}
	handle(t, svc, ports.Interaction{GuildID: testGuild, Kind: ports.InteractionComponent, User: ports.User{ID: "admin"}, CustomID: confirmation.Components[0].CustomID})
	if reply := fake.lastReply(t); !strings.Contains(reply, "no longer valid") {
		t.Fatalf("replay reply = %q", reply)
	}
}

func TestAdminConfirmationIsBoundToItsInitiator(t *testing.T) {
	svc, fake, store, _ := newService(t, "admin", "other-admin")
	api := newFakeRiot()
	api.account = riot.Account{PUUID: "puuid-new", GameName: "NewName", TagLine: "NA1"}
	svc.RiotAPI = api
	handle(t, svc, adminCommand("admin", "riot", "link", map[string]string{
		"user": "member", "riot_id": "NewName#NA1", "platform": "NA1",
	}))
	confirmation := fake.lastMessage(t)
	handle(t, svc, ports.Interaction{GuildID: testGuild, Kind: ports.InteractionComponent, User: ports.User{ID: "other-admin"}, CustomID: confirmation.Components[0].CustomID})
	if accounts, err := store.ListRiotAccounts(context.Background(), testGuild); err != nil || len(accounts) != 0 {
		t.Fatalf("accounts after wrong user confirmation = %+v (err=%v)", accounts, err)
	}
	handle(t, svc, ports.Interaction{GuildID: testGuild, Kind: ports.InteractionComponent, User: ports.User{ID: "admin"}, CustomID: confirmation.Components[0].CustomID})
	if accounts, err := store.ListRiotAccounts(context.Background(), testGuild); err != nil || len(accounts) != 1 {
		t.Fatalf("accounts after owner confirmation = %+v (err=%v)", accounts, err)
	}
}
