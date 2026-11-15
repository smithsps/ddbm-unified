package discord

import (
	"context"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

type memoryDiscord struct {
	message ports.Message
}

func (m *memoryDiscord) RegisterGuildCommands(context.Context, string, []ports.Command) error {
	return nil
}

func (m *memoryDiscord) Acknowledge(context.Context, ports.Interaction, ports.Response) error {
	return nil
}

func (m *memoryDiscord) EditOriginalResponse(context.Context, ports.Interaction, ports.Message) error {
	return nil
}

func (m *memoryDiscord) CreateMessage(_ context.Context, channelID string, message ports.Message) (ports.MessageRef, error) {
	m.message = message
	return ports.MessageRef{ChannelID: channelID, MessageID: "created"}, nil
}

func (m *memoryDiscord) EditMessage(context.Context, ports.MessageRef, ports.Message) error {
	return nil
}

func (m *memoryDiscord) GetMessage(context.Context, ports.MessageRef) (ports.Message, error) {
	return m.message, nil
}

func (m *memoryDiscord) DeleteMessage(context.Context, ports.MessageRef) error { return nil }

func (m *memoryDiscord) GetGuildMember(context.Context, string, string) (ports.GuildMember, error) {
	return ports.GuildMember{}, nil
}

func (m *memoryDiscord) ListRecentMessages(context.Context, string, int) ([]ports.MessageWithRef, error) {
	return nil, nil
}

func (*memoryDiscord) ListGuildRoles(context.Context, string) ([]ports.Role, error) { return nil, nil }

func (*memoryDiscord) AddGuildMemberRole(context.Context, string, string, string) error { return nil }

func (*memoryDiscord) RemoveGuildMemberRole(context.Context, string, string, string) error {
	return nil
}

func (*memoryDiscord) ListApplicationEmojis(context.Context) ([]ports.Emoji, error) { return nil, nil }

func (*memoryDiscord) CreateApplicationEmoji(context.Context, string, []byte) (ports.Emoji, error) {
	return ports.Emoji{}, nil
}

func (*memoryDiscord) CreateVoiceRoom(context.Context, ports.VoiceRoomSpec) (string, error) {
	return "voice", nil
}

func (*memoryDiscord) SetVoiceRoomAccess(context.Context, string, string, ports.VoiceAccess) error {
	return nil
}

func (*memoryDiscord) AllowVoiceRoomMember(context.Context, string, string) error { return nil }

func (*memoryDiscord) MoveGuildMember(context.Context, string, string, string) error { return nil }

func (*memoryDiscord) DeleteChannel(context.Context, string) error { return nil }
