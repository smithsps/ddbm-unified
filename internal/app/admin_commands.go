package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

const adminConfirmationPrefix = "ddbm.admin-confirm"

type pendingAdminAction struct {
	actorID string
	expires time.Time
	run     func(context.Context) (string, error)
}

var adminConfirmations = struct {
	sync.Mutex
	actions map[string]pendingAdminAction
}{actions: map[string]pendingAdminAction{}}

func (s *Service) adminEconomy(ctx context.Context, in ports.Interaction) error {
	if in.Subcommand != "adjust" {
		return s.reply(ctx, in, "Unknown economy command.")
	}
	amount, err := strconv.ParseInt(in.Options["amount"], 10, 64)
	if err != nil || amount == 0 || in.Options["user"] == "" || strings.TrimSpace(in.Options["reason"]) == "" || len(in.Options["reason"]) > 240 {
		return s.reply(ctx, in, "Provide a member, a non-zero whole amount, and a reason of at most 240 characters.")
	}
	run := func(ctx context.Context) (string, error) {
		err := (AdminEconomy{Service: s}).AdjustBalance(ctx, in.Options["user"], amount, in.Options["reason"], in.User.ID)
		return fmt.Sprintf("Adjusted <@%s>'s balance by **%d** coins.", in.Options["user"], amount), err
	}
	if amount < 0 {
		return s.confirmAdmin(ctx, in, fmt.Sprintf("Decrease <@%s>'s balance by **%d** coins?", in.Options["user"], -amount), run)
	}
	return s.runAdmin(ctx, in, run)
}

func (s *Service) adminMarkets(ctx context.Context, in ports.Interaction) error {
	admin := AdminMarkets{Service: s}
	switch in.Subcommand {
	case "list":
		markets, err := admin.ListMarkets(ctx)
		if err != nil {
			return s.fail(ctx, in, "list markets", err)
		}
		lines := []string{"**Recent markets**"}
		for i, market := range markets {
			if i == 20 {
				lines = append(lines, "_More markets are available on the website._")
				break
			}
			lines = append(lines, fmt.Sprintf("`%s` — %s", market.ID, market.Status))
		}
		if len(markets) == 0 {
			lines = append(lines, "_No markets found._")
		}
		return s.reply(ctx, in, "%s", compactAdminList(lines))
	case "recover":
		market, reason := strings.TrimSpace(in.Options["market"]), strings.TrimSpace(in.Options["reason"])
		if market == "" || reason == "" || len(reason) > 240 {
			return s.reply(ctx, in, "Provide a market ID and a reason of at most 240 characters.")
		}
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			err := admin.RecoverMarket(ctx, market, reason, in.User.ID)
			return fmt.Sprintf("Recovery requested for market `%s`.", market), err
		})
	}
	return s.reply(ctx, in, "Unknown markets command.")
}

func (s *Service) adminRiot(ctx context.Context, in ports.Interaction) error {
	admin := AdminRiot{Service: s, API: s.RiotAPI}
	switch in.Subcommand {
	case "list":
		accounts, err := admin.ListAccounts(ctx)
		if err != nil {
			return s.fail(ctx, in, "list Riot accounts", err)
		}
		lines := []string{"**Tracked Riot accounts**"}
		for i, account := range accounts {
			if i == 15 {
				lines = append(lines, "_More accounts are available on the website._")
				break
			}
			watch := "watching"
			if !account.AutoWatch {
				watch = "paused"
			}
			lines = append(lines, fmt.Sprintf("<@%s> — **%s** (%s, %s)\n`%s`", account.DiscordUserID, account.RiotID, account.Platform, watch, account.PUUID))
		}
		if len(accounts) == 0 {
			lines = append(lines, "_No accounts linked._")
		}
		return s.reply(ctx, in, "%s", compactAdminList(lines))
	case "link":
		user, riotID, platform := in.Options["user"], in.Options["riot_id"], in.Options["platform"]
		if user == "" || strings.TrimSpace(riotID) == "" || strings.TrimSpace(platform) == "" {
			return s.reply(ctx, in, "Provide a member, Riot ID, and platform.")
		}
		return s.confirmAdmin(ctx, in, fmt.Sprintf("Link **%s** on **%s** to <@%s>?", riotID, platform, user), func(ctx context.Context) (string, error) {
			err := admin.LinkAccount(ctx, user, riotID, platform, in.User.ID)
			return fmt.Sprintf("Linked <@%s> to **%s** on **%s**.", user, riotID, platform), err
		})
	case "watch":
		puuid := strings.TrimSpace(in.Options["puuid"])
		enabled, err := strconv.ParseBool(in.Options["enabled"])
		if puuid == "" || err != nil {
			return s.reply(ctx, in, "Provide an account PUUID and whether watching is enabled.")
		}
		return s.confirmAdmin(ctx, in, fmt.Sprintf("Set auto-watch for `%s` to **%t**?", puuid, enabled), func(ctx context.Context) (string, error) {
			err := admin.SetAutoWatch(ctx, puuid, enabled, in.User.ID)
			return fmt.Sprintf("Auto-watch for `%s` is now **%t**.", puuid, enabled), err
		})
	case "unlink":
		puuid := strings.TrimSpace(in.Options["puuid"])
		if puuid == "" {
			return s.reply(ctx, in, "Provide an account PUUID.")
		}
		return s.confirmAdmin(ctx, in, fmt.Sprintf("Unlink Riot account `%s`?", puuid), func(ctx context.Context) (string, error) {
			err := admin.UnlinkAccount(ctx, puuid, in.User.ID)
			return fmt.Sprintf("Unlinked Riot account `%s`.", puuid), err
		})
	}
	return s.reply(ctx, in, "Unknown Riot command.")
}

func (s *Service) adminRoles(ctx context.Context, in ports.Interaction) error {
	admin := AdminRoleMenus{Service: s}
	switch in.Subcommand {
	case "list":
		menus, err := admin.ListMenus(ctx)
		if err != nil {
			return s.fail(ctx, in, "list role menus", err)
		}
		menuID := strings.TrimSpace(in.Options["menu"])
		lines := []string{"**Role menus**"}
		for _, menu := range menus {
			if menuID != "" && menu.ID != menuID {
				continue
			}
			lines = append(lines, fmt.Sprintf("`%s` — **%s** in <#%s> (%s)", menu.ID, menu.Title, menu.ChannelID, map[bool]string{true: "posted", false: "draft"}[menu.Published]))
			if menuID != "" {
				for _, option := range menu.Options {
					lines = append(lines, fmt.Sprintf("  `%d` — %s <@&%s>", option.ID, option.Label, option.RoleID))
				}
			}
		}
		if len(lines) == 1 {
			lines = append(lines, "_No matching role menus._")
		}
		return s.reply(ctx, in, "%s", compactAdminList(lines))
	case "create":
		channel, title := strings.TrimSpace(in.Options["channel"]), strings.TrimSpace(in.Options["title"])
		if channel == "" || title == "" {
			return s.reply(ctx, in, "Provide a channel and title.")
		}
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			id, err := admin.CreateMenu(ctx, channel, title, in.Options["description"], in.User.ID)
			return fmt.Sprintf("Created role menu `%s`. Add options, then publish it.", id), err
		})
	case "add":
		menu, role, label := strings.TrimSpace(in.Options["menu"]), strings.TrimSpace(in.Options["role"]), strings.TrimSpace(in.Options["label"])
		if menu == "" || role == "" || label == "" {
			return s.reply(ctx, in, "Provide a menu, role, and label.")
		}
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			return fmt.Sprintf("Added <@&%s> to menu `%s`.", role, menu), admin.AddOption(ctx, menu, role, label, in.Options["emoji"], in.User.ID)
		})
	case "remove":
		menu := strings.TrimSpace(in.Options["menu"])
		option, err := strconv.ParseInt(in.Options["option"], 10, 64)
		if menu == "" || err != nil {
			return s.reply(ctx, in, "Provide a menu and numeric option ID.")
		}
		return s.confirmAdmin(ctx, in, fmt.Sprintf("Remove option `%d` from menu `%s`?", option, menu), func(ctx context.Context) (string, error) {
			return fmt.Sprintf("Removed option `%d` from menu `%s`.", option, menu), admin.RemoveOption(ctx, menu, option, in.User.ID)
		})
	case "publish":
		menu := strings.TrimSpace(in.Options["menu"])
		if menu == "" {
			return s.reply(ctx, in, "Provide a menu ID.")
		}
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			return fmt.Sprintf("Posted or refreshed menu `%s`.", menu), admin.PublishMenu(ctx, menu, in.User.ID)
		})
	case "delete":
		menu := strings.TrimSpace(in.Options["menu"])
		if menu == "" {
			return s.reply(ctx, in, "Provide a menu ID.")
		}
		return s.confirmAdmin(ctx, in, fmt.Sprintf("Delete role menu `%s` and its message?", menu), func(ctx context.Context) (string, error) {
			return fmt.Sprintf("Deleted role menu `%s`.", menu), admin.DeleteMenu(ctx, menu, in.User.ID)
		})
	}
	return s.reply(ctx, in, "Unknown roles command.")
}

func (s *Service) runAdmin(ctx context.Context, in ports.Interaction, run func(context.Context) (string, error)) error {
	message, err := run(ctx)
	if err != nil {
		return s.fail(ctx, in, "complete that admin action", err)
	}
	return s.reply(ctx, in, "%s", message)
}

func (s *Service) confirmAdmin(ctx context.Context, in ports.Interaction, summary string, run func(context.Context) (string, error)) error {
	token, err := newAdminConfirmationToken()
	if err != nil {
		return s.fail(ctx, in, "prepare that admin action", err)
	}
	now := s.now()
	adminConfirmations.Lock()
	for key, action := range adminConfirmations.actions {
		if !action.expires.After(now) {
			delete(adminConfirmations.actions, key)
		}
	}
	adminConfirmations.actions[token] = pendingAdminAction{actorID: in.User.ID, expires: now.Add(5 * time.Minute), run: run}
	adminConfirmations.Unlock()
	return s.Discord.EditOriginalResponse(ctx, in, ports.Message{Content: summary + "\n_This confirmation expires in five minutes._", Components: []ports.Component{
		{Label: "Confirm", CustomID: adminConfirmationPrefix + "|confirm|" + token, Style: ports.ButtonDanger},
		{Label: "Cancel", CustomID: adminConfirmationPrefix + "|cancel|" + token, Style: ports.ButtonSecondary},
	}})
}

func (s *Service) adminConfirmation(ctx context.Context, in ports.Interaction) (bool, error) {
	parts := strings.Split(in.CustomID, "|")
	if len(parts) != 3 || parts[0] != adminConfirmationPrefix || (parts[1] != "confirm" && parts[1] != "cancel") || parts[2] == "" {
		return false, nil
	}
	adminConfirmations.Lock()
	action, ok := adminConfirmations.actions[parts[2]]
	if ok && (!action.expires.After(s.now()) || action.actorID != in.User.ID || !s.IsAdmin(in.User.ID)) {
		if !action.expires.After(s.now()) {
			delete(adminConfirmations.actions, parts[2])
		}
		ok = false
	}
	if ok {
		delete(adminConfirmations.actions, parts[2])
	}
	adminConfirmations.Unlock()
	if !ok {
		return true, s.reply(ctx, in, "That admin confirmation is no longer valid.")
	}
	if parts[1] == "cancel" {
		return true, s.reply(ctx, in, "Admin action cancelled.")
	}
	return true, s.runAdmin(ctx, in, action.run)
}

func newAdminConfirmationToken() (string, error) {
	bytes := make([]byte, 18)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

// compactAdminList keeps an ephemeral command reply below Discord's content
// limit while preserving complete lines and making the website the escape
// hatch for a longer listing.
func compactAdminList(lines []string) string {
	const max = 1800
	var out strings.Builder
	for _, line := range lines {
		separator := 0
		if out.Len() > 0 {
			separator = 1
		}
		if out.Len()+separator+len(line) > max {
			if out.Len() > 0 {
				out.WriteString("\n")
			}
			out.WriteString("_More results are available on the website._")
			break
		}
		if separator > 0 {
			out.WriteString("\n")
		}
		out.WriteString(line)
	}
	return out.String()
}
