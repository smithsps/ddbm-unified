package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/smithsps/ddbm-unified/internal/discord"
	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/store/sqlite"
)

// CreateRoleMenu stores a new menu and returns its id. The id and nonce are
// generated here, once, because every button on the posted message carries
// them for the life of the menu.
func (s *Service) CreateRoleMenu(ctx context.Context, channelID, title, description string) (string, error) {
	id, err := discord.NewRoleMenuID()
	if err != nil {
		return "", err
	}
	nonce, err := discord.NewRoleMenuNonce()
	if err != nil {
		return "", err
	}
	menu := sqlite.RoleMenu{
		ID: id, GuildID: s.GuildID, ChannelID: channelID,
		Title: strings.TrimSpace(title), Description: strings.TrimSpace(description), Nonce: nonce,
	}
	if err := s.Store.CreateRoleMenu(ctx, menu, s.now()); err != nil {
		return "", err
	}
	return id, nil
}

// ProjectRoleMenu publishes a menu's current state to Discord, posting the
// message the first time and editing it afterwards.
func (s *Service) ProjectRoleMenu(ctx context.Context, menuID string) error {
	menu, err := s.Store.GetRoleMenu(ctx, menuID)
	if err != nil {
		return err
	}
	if menu.GuildID != s.GuildID {
		return sqlite.ErrNotFound
	}
	message := discord.RenderRoleMenuBoard(roleMenuBoard(menu, nil))
	now := s.now()
	updated := menu
	if menu.MessageID == "" {
		ref, createErr := s.Discord.CreateMessage(ctx, menu.ChannelID, message)
		if createErr != nil {
			return s.failRoleMenu(ctx, menu, createErr, now)
		}
		updated.MessageID = ref.MessageID
	} else {
		ref := ports.MessageRef{ChannelID: menu.ChannelID, MessageID: menu.MessageID}
		if editErr := s.Discord.EditMessage(ctx, ref, message); editErr != nil {
			// A message Discord no longer has is reposted next pass rather than
			// edited forever against a dead ID.
			if errors.Is(editErr, ports.ErrNotFound) {
				if resetErr := s.Store.ResetRoleMenuProjection(ctx, menuID, now); resetErr != nil {
					return resetErr
				}
				return editErr
			}
			return s.failRoleMenu(ctx, menu, editErr, now)
		}
	}
	updated.Status = "ok"
	updated.LastError = ""
	updated.Attempt = 0
	updated.AppliedRevision = menu.Revision
	updated.NextRetryAt = time.Time{}
	return s.Store.UpdateRoleMenuProjection(ctx, updated, now)
}

func (s *Service) failRoleMenu(ctx context.Context, menu sqlite.RoleMenu, cause error, at time.Time) error {
	menu.Attempt++
	menu.Status = "error"
	menu.LastError = cause.Error()
	menu.NextRetryAt = at.Add(projectionBackoff(menu.Attempt))
	if err := s.Store.UpdateRoleMenuProjection(ctx, menu, at); err != nil {
		return err
	}
	return cause
}

// DeleteRoleMenu removes the menu and best-effort deletes its message. The row
// goes first: a menu whose message could not be deleted is still gone, and its
// orphaned buttons are inert because the nonce no longer resolves.
func (s *Service) DeleteRoleMenu(ctx context.Context, menuID string) error {
	menu, err := s.Store.GetRoleMenu(ctx, menuID)
	if err != nil {
		return err
	}
	if menu.GuildID != s.GuildID {
		return sqlite.ErrNotFound
	}
	if err := s.Store.DeleteRoleMenu(ctx, s.GuildID, menuID); err != nil {
		return err
	}
	if menu.MessageID != "" {
		ref := ports.MessageRef{ChannelID: menu.ChannelID, MessageID: menu.MessageID}
		if err := s.Discord.DeleteMessage(ctx, ref); err != nil && !errors.Is(err, ports.ErrNotFound) {
			s.log("role menu %s deleted but its message remains: %v", menuID, err)
		}
	}
	return nil
}

// reconcileRoleMenus publishes every menu whose message is missing or behind.
func (s *Service) reconcileRoleMenus(ctx context.Context) error {
	menus, err := s.Store.PendingRoleMenus(ctx, s.GuildID, s.now(), 25)
	if err != nil {
		return fmt.Errorf("list pending role menus: %w", err)
	}
	var failures error
	for _, menu := range menus {
		if err := s.ProjectRoleMenu(ctx, menu.ID); err != nil {
			failures = errors.Join(failures, fmt.Errorf("project role menu %s: %w", menu.ID, err))
		}
	}
	return failures
}

// roleMenuComponent answers a click on a menu's launcher or on one of the
// role buttons in a member's private panel.
func (s *Service) roleMenuComponent(ctx context.Context, in ports.Interaction, action discord.RoleMenuAction) error {
	menu, err := s.Store.GetRoleMenu(ctx, action.Identity.MenuID)
	if err != nil || menu.GuildID != s.GuildID {
		return s.reply(ctx, in, "That role menu no longer exists.")
	}
	if menu.Nonce != action.Identity.Nonce {
		return s.reply(ctx, in, "That menu has been replaced — use the current one.")
	}
	member, err := s.Discord.GetGuildMember(ctx, s.GuildID, in.User.ID)
	if err != nil {
		return s.fail(ctx, in, "read your roles", err)
	}
	switch action.Action {
	case "open":
		return s.showRolePanel(ctx, in, menu, member.Roles)
	case "toggle":
		return s.toggleRole(ctx, in, menu, member.Roles, action.Value)
	}
	return s.reply(ctx, in, "That button is no longer valid.")
}

// toggleRole adds or removes one role. The requested role must be an option on
// the menu: a custom ID is user-supplied data, so without this check a crafted
// button would grant any role the bot can hand out.
func (s *Service) toggleRole(ctx context.Context, in ports.Interaction, menu sqlite.RoleMenu, held []string, roleID string) error {
	option, ok := roleMenuOption(menu, roleID)
	if !ok {
		return s.reply(ctx, in, "That role is not on this menu.")
	}
	hasRole := containsString(held, roleID)
	var err error
	if hasRole {
		err = s.Discord.RemoveGuildMemberRole(ctx, s.GuildID, in.User.ID, roleID)
	} else {
		err = s.Discord.AddGuildMemberRole(ctx, s.GuildID, in.User.ID, roleID)
	}
	if err != nil {
		return s.fail(ctx, in, "change your roles", err)
	}
	updated := make([]string, 0, len(held)+1)
	for _, role := range held {
		if role != roleID {
			updated = append(updated, role)
		}
	}
	if !hasRole {
		updated = append(updated, roleID)
	}
	verb := "Added"
	if hasRole {
		verb = "Removed"
	}
	s.log("%s %s role %s for %s", verb, menu.ID, option.Label, in.User.ID)
	return s.showRolePanel(ctx, in, menu, updated)
}

func (s *Service) showRolePanel(ctx context.Context, in ports.Interaction, menu sqlite.RoleMenu, held []string) error {
	message := discord.RenderRolePanel(roleMenuBoard(menu, held))
	return s.Discord.EditOriginalResponse(ctx, in, message)
}

// roleMenuBoard converts a stored menu into the render model. A non-nil held
// list marks which roles the viewing member already has.
func roleMenuBoard(menu sqlite.RoleMenu, held []string) discord.RoleMenuBoard {
	board := discord.RoleMenuBoard{
		Identity:    discord.RoleMenuIdentity{MenuID: menu.ID, Nonce: menu.Nonce},
		Title:       menu.Title,
		Description: menu.Description,
	}
	for _, option := range menu.Options {
		board.Options = append(board.Options, discord.RoleMenuEntry{
			RoleID: option.RoleID, Label: option.Label, Emoji: option.Emoji,
			Held: containsString(held, option.RoleID),
		})
	}
	return board
}

func roleMenuOption(menu sqlite.RoleMenu, roleID string) (sqlite.RoleMenuOption, bool) {
	for _, option := range menu.Options {
		if option.RoleID == roleID {
			return option, true
		}
	}
	return sqlite.RoleMenuOption{}, false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
