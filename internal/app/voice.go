package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/smithsps/ddbm-unified/internal/domain"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

func validVoiceAccess(mode ports.VoiceAccess) bool {
	return mode == ports.VoiceOpen || mode == ports.VoiceLocked || mode == ports.VoiceHidden
}

func (s *Service) room(ctx context.Context, in ports.Interaction) error {
	if in.Subcommand == "create" {
		return s.createRoom(ctx, in)
	}
	r, err := s.Store.VoiceRoomByOwner(ctx, s.GuildID, in.User.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return s.reply(ctx, in, "You don't have a room right now.")
	}
	if err != nil {
		return s.fail(ctx, in, "find your room", err)
	}
	switch in.Subcommand {
	case "visibility":
		mode := ports.VoiceAccess(in.Options["mode"])
		if !validVoiceAccess(mode) {
			return s.reply(ctx, in, "Choose open, locked, or hidden.")
		}
		if err := s.Discord.SetVoiceRoomAccess(ctx, s.GuildID, r.ChannelID, mode); err != nil {
			return s.fail(ctx, in, "change your room's visibility", err)
		}
		return s.reply(ctx, in, "<#%s> is now %s.", r.ChannelID, mode)
	case "invite":
		user := in.Options["user"]
		if user == in.User.ID {
			return s.reply(ctx, in, "That's you.")
		}
		if user == s.BotUserID {
			return s.reply(ctx, in, "The bot already has access to your room.")
		}
		if user == "" {
			return s.reply(ctx, in, "Pick a member to invite.")
		}
		if err := s.Discord.AllowVoiceRoomMember(ctx, r.ChannelID, user); err != nil {
			return s.fail(ctx, in, "invite that member", err)
		}
		return s.reply(ctx, in, "<@%s> can now see and join <#%s>.", user, r.ChannelID)
	}
	return s.reply(ctx, in, "Unknown room command.")
}

func (s *Service) createRoom(ctx context.Context, in ports.Interaction) error {
	if s.Voice == nil || s.BotUserID == "" {
		return s.reply(ctx, in, "Voice rooms aren't available right now.")
	}
	settings, err := s.Store.VoiceSettings(ctx, s.GuildID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && settings.CategoryID == "") {
		return s.reply(ctx, in, "Voice rooms aren't set up.")
	}
	if err != nil {
		return s.fail(ctx, in, "find the voice category", err)
	}
	name := strings.TrimSpace(in.Options["name"])
	if name == "" {
		displayName := in.User.DisplayName
		if displayName == "" {
			displayName = in.User.Username
		}
		name = s.generatedRoomName(settings, displayName)
	}
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return s.reply(ctx, in, "Use a room name between 1 and 100 characters.")
	}
	limit := 0
	if raw, ok := in.Options["limit"]; ok {
		n, err := parseAmount(raw)
		if err != nil || n < 1 || n > 99 {
			return s.reply(ctx, in, "Use a limit between 1 and 99.")
		}
		limit = int(n)
	}
	mode := ports.VoiceAccess(in.Options["visibility"])
	if mode == "" {
		mode = ports.VoiceOpen
	}
	if !validVoiceAccess(mode) {
		return s.reply(ctx, in, "Choose open, locked, or hidden.")
	}
	id, existing, operation, err := s.openRoom(ctx, settings, in.User.ID, name, limit)
	if err != nil {
		return s.fail(ctx, in, operation, err)
	}
	if existing {
		return s.reply(ctx, in, "You already have a room: <#%s>.", id)
	}
	if mode != ports.VoiceOpen {
		if err := s.Discord.SetVoiceRoomAccess(ctx, s.GuildID, id, mode); err != nil {
			return s.reply(ctx, in, "Created <#%s>, but couldn't make it %s. Try /room visibility.", id, mode)
		}
	}
	if channel, known := s.Voice.MemberChannel(s.GuildID, in.User.ID); known && channel != "" {
		if err := s.Discord.MoveGuildMember(ctx, s.GuildID, in.User.ID, id); err == nil {
			return s.reply(ctx, in, "Created <#%s> and moved you in.", id)
		} else {
			s.log("could not move %s into voice room %s: %v", in.User.ID, id, err)
		}
	}
	return s.reply(ctx, in, "Created <#%s>. Empty rooms are cleaned up after a few minutes.", id)
}

func (s *Service) adminVoice(ctx context.Context, in ports.Interaction) error {
	switch in.Subcommand {
	case "category":
		id := in.Options["channel"]
		if id == "" {
			return s.reply(ctx, in, "Pick a category.")
		}
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			if err := s.Store.SetVoiceCategory(ctx, s.GuildID, id, s.now()); err != nil {
				return "", err
			}
			return fmt.Sprintf("New voice rooms will be created in <#%s>.", id), nil
		})
	case "hub", "names":
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			var err error
			var reply string
			if in.Subcommand == "hub" {
				id := in.Options["channel"]
				if id == "" {
					return "Pick a voice channel.", nil
				}
				err = s.Store.SetVoiceHub(ctx, s.GuildID, id, s.now())
				reply = fmt.Sprintf("Joining <#%s> now creates a room.", id)
			} else {
				enabled := in.Options["enabled"] == "true"
				err = s.Store.SetVoiceChampionNames(ctx, s.GuildID, enabled, s.now())
				reply = "Generated rooms will be named after their owner."
				if enabled {
					reply = "Generated rooms will get champion names."
				}
			}
			if errors.Is(err, domain.ErrNotFound) {
				return "Set a category with /admin voice category first.", nil
			}
			return reply, err
		})
	case "disable":
		return s.runAdmin(ctx, in, func(ctx context.Context) (string, error) {
			if err := s.Store.ClearVoiceCategory(ctx, s.GuildID); err != nil {
				return "", err
			}
			return "Voice rooms and the hub are disabled. Existing rooms will still be cleaned up.", nil
		})
	}
	return s.reply(ctx, in, "Unknown voice admin command.")
}

func (s *Service) SweepVoiceRooms(ctx context.Context) error {
	if s.Voice == nil {
		return nil
	}
	rooms, err := s.Store.ListVoiceRooms(ctx, s.GuildID)
	if err != nil {
		return fmt.Errorf("list voice rooms: %w", err)
	}
	var failures error
	for _, r := range rooms {
		count, known := s.Voice.ChannelMemberCount(s.GuildID, r.ChannelID)
		if !known {
			continue
		}
		var err error
		switch {
		case count > 0:
			if r.EmptySweeps != 0 {
				err = s.Store.SetVoiceRoomEmptySweeps(ctx, r.ChannelID, 0)
			}
		case r.EmptySweeps+1 >= domain.VoiceRoomEmptySweepsToDelete:
			err = s.Discord.DeleteChannel(ctx, r.ChannelID)
			if err == nil || errors.Is(err, ports.ErrNotFound) {
				err = s.Store.DeleteVoiceRoom(ctx, r.ChannelID)
			}
		default:
			err = s.Store.SetVoiceRoomEmptySweeps(ctx, r.ChannelID, r.EmptySweeps+1)
		}
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("sweep voice room %s: %w", r.ChannelID, err))
		}
	}
	return failures
}

func (s *Service) openRoom(ctx context.Context, settings domain.VoiceSettings, ownerID, name string, limit int) (string, bool, string, error) {
	existing, err := s.Store.VoiceRoomByOwner(ctx, s.GuildID, ownerID)
	if err == nil {
		return existing.ChannelID, true, "", nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return "", false, "find your room", err
	}
	id, err := s.Discord.CreateVoiceRoom(ctx, ports.VoiceRoomSpec{GuildID: s.GuildID, ParentID: settings.CategoryID, Name: name, OwnerID: ownerID, BotUserID: s.BotUserID, UserLimit: limit})
	if err != nil {
		return "", false, "create your room", err
	}
	err = s.Store.CreateVoiceRoom(ctx, domain.VoiceRoom{ChannelID: id, GuildID: s.GuildID, OwnerID: ownerID}, s.now())
	if err != nil {
		// The failed insert may have exhausted or cancelled the request context.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		deleteErr := s.Discord.DeleteChannel(cleanupCtx, id)
		cancel()
		if deleteErr != nil {
			s.log("orphan voice channel %s after failed insert: %v", id, deleteErr)
		}
		if errors.Is(err, domain.ErrConflict) {
			winner, lookupErr := s.Store.VoiceRoomByOwner(ctx, s.GuildID, ownerID)
			if lookupErr != nil {
				return "", false, "find your room", lookupErr
			}
			return winner.ChannelID, true, "", nil
		}
		return "", false, "save your room", err
	}
	return id, false, "", nil
}

func (s *Service) pick(n int) int {
	if s.Pick != nil {
		return s.Pick(n)
	}
	return rand.IntN(n)
}

func (s *Service) generatedRoomName(settings domain.VoiceSettings, displayName string) string {
	if settings.ChampionNames {
		return domain.RoomName(s.pick)
	}
	return domain.OwnerRoomName(displayName)
}

func (s *Service) HandleVoiceJoin(ctx context.Context, join ports.VoiceJoin) error {
	if s.Voice == nil || s.BotUserID == "" || join.GuildID != s.GuildID {
		return nil
	}
	settings, err := s.Store.VoiceSettings(ctx, join.GuildID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find voice settings: %w", err)
	}
	if settings.CategoryID == "" || settings.HubChannelID == "" || join.ChannelID != settings.HubChannelID {
		return nil
	}
	id, _, operation, err := s.openRoom(ctx, settings, join.UserID, s.generatedRoomName(settings, join.DisplayName), 0)
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if err := s.Discord.MoveGuildMember(ctx, join.GuildID, join.UserID, id); err != nil {
		return fmt.Errorf("move member into room: %w", err)
	}
	return nil
}
