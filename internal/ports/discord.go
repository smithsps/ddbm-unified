// Package ports contains the boundaries between the application and delivery
// mechanisms.  The Discord boundary intentionally contains no discordgo types:
// application code can be tested without opening a gateway connection.
package ports

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrNotFound and ErrRateLimited are intentionally usable with errors.Is.
	// Adapters should wrap remote HTTP failures with these sentinel errors.
	ErrNotFound    = errors.New("discord: not found")
	ErrRateLimited = errors.New("discord: rate limited")
)

// RateLimitError retains a Discord retry delay while still classifying as
// ErrRateLimited via errors.Is.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e RateLimitError) Error() string {
	if e.RetryAfter <= 0 {
		return ErrRateLimited.Error()
	}
	return fmt.Sprintf("%s; retry after %s", ErrRateLimited, e.RetryAfter)
}

func (e RateLimitError) Is(target error) bool { return target == ErrRateLimited }

// Handler is implemented by the application. The Discord dispatcher has
// already acknowledged an interaction before invoking it, so implementations
// may perform work which would otherwise exceed Discord's three-second
// interaction deadline.
//
// A Handler must use the injected Discord port to publish its eventual result.
// It must not use discordgo or rely on a gateway event remaining alive.
type Handler interface {
	HandleDiscordInteraction(context.Context, Interaction) error
}

// Discord is the small outbound surface needed by the application. Responses
// are modelled separately from regular channel messages because Discord treats
// an interaction's original response as a webhook message.
type Discord interface {
	CreateVoiceRoom(ctx context.Context, spec VoiceRoomSpec) (string, error)
	SetVoiceRoomAccess(ctx context.Context, guildID, channelID string, access VoiceAccess) error
	AllowVoiceRoomMember(ctx context.Context, channelID, userID string) error
	MoveGuildMember(ctx context.Context, guildID, userID, channelID string) error
	DeleteChannel(ctx context.Context, channelID string) error
	RegisterGuildCommands(context.Context, string, []Command) error
	Acknowledge(context.Context, Interaction, Response) error
	EditOriginalResponse(context.Context, Interaction, Message) error
	CreateMessage(context.Context, string, Message) (MessageRef, error)
	EditMessage(context.Context, MessageRef, Message) error
	GetMessage(context.Context, MessageRef) (Message, error)
	DeleteMessage(context.Context, MessageRef) error
	GetGuildMember(context.Context, string, string) (GuildMember, error)
	ListRecentMessages(context.Context, string, int) ([]MessageWithRef, error)
	ListGuildRoles(context.Context, string) ([]Role, error)
	AddGuildMemberRole(ctx context.Context, guildID, userID, roleID string) error
	RemoveGuildMemberRole(ctx context.Context, guildID, userID, roleID string) error
	ListApplicationEmojis(ctx context.Context) ([]Emoji, error)
	CreateApplicationEmoji(ctx context.Context, name string, imagePNG []byte) (Emoji, error)
}

// Emoji is an application-owned emoji usable in messages sent by this bot.
type Emoji struct{ ID, Name string }

// Role is a Discord guild role. Managed roles belong to an integration or a
// bot and cannot be granted, so the admin UI filters them out.
type Role struct {
	ID       string
	Name     string
	Position int
	Managed  bool
}

type InteractionKind string

const (
	InteractionCommand   InteractionKind = "command"
	InteractionComponent InteractionKind = "component"
	InteractionModal     InteractionKind = "modal"
)

// Interaction is a normalized gateway payload. Options and Values contain
// strings deliberately: slash-command numbers, choices, and text inputs can
// all be validated by application code in one place.
type Interaction struct {
	ID              string
	ApplicationID   string
	Token           string
	GuildID         string
	ChannelID       string
	Kind            InteractionKind
	User            User
	Command         string
	SubcommandGroup string
	Subcommand      string
	Options         map[string]string
	CustomID        string
	Values          map[string]string
}

type User struct {
	ID          string
	Username    string
	DisplayName string
}

type MessageRef struct {
	ChannelID string
	MessageID string
}

type GuildMember struct {
	GuildID string
	User    User
	Nick    string
	Roles   []string
}

type MessageWithRef struct {
	Ref     MessageRef
	Message Message
}

type Command struct {
	Name                     string
	Description              string
	DefaultMemberPermissions *int64
	Options                  []CommandOption
}

type CommandOption struct {
	ChannelKinds []ChannelKind
	Name         string
	Description  string
	Kind         OptionKind
	Required     bool
	Choices      []Choice
	Options      []CommandOption
}

type OptionKind string

const (
	OptionSubcommand      OptionKind = "subcommand"
	OptionSubcommandGroup OptionKind = "subcommand_group"
	OptionString          OptionKind = "string"
	OptionInteger         OptionKind = "integer"
	OptionUser            OptionKind = "user"
	OptionChannel         OptionKind = "channel"
	OptionRole            OptionKind = "role"
	OptionBoolean         OptionKind = "boolean"
)

type Choice struct {
	Name  string
	Value string
}

type ResponseKind string

const (
	ResponseDefer ResponseKind = "defer"
	// ResponseDeferUpdate acknowledges a component interaction without creating
	// a new message: the eventual edit lands on the message the component is
	// attached to, in place, instead of spawning a follow-up.
	ResponseDeferUpdate ResponseKind = "defer_update"
	ResponseMessage     ResponseKind = "message"
	ResponseModal       ResponseKind = "modal"
)

type Response struct {
	Kind      ResponseKind
	Ephemeral bool
	Message   Message
	Modal     *Modal
}

type Modal struct {
	CustomID string
	Title    string
	Inputs   []TextInput
}

type TextInput struct {
	ID          string
	Label       string
	Placeholder string
	Required    bool
	Paragraph   bool
	Value       string
}

type Message struct {
	Content    string
	Embeds     []Embed
	Components []Component
	// V2 replaces Content and Embeds for Components V2 messages.
	V2 *ComponentsV2
	// Nonce is passed to Discord with enforce_nonce enabled. A board uses its
	// persisted market nonce so a retried create cannot produce a second board.
	Nonce string
}

// ComponentsV2 is the market board's grouped Components V2 layout.
type ComponentsV2 struct {
	AccentColor  *int
	Header       string
	ThumbnailURL string
	Lines        []string
}

type Embed struct {
	Title       string
	Description string
	Color       int
	Fields      []EmbedField
	Footer      string
}

type EmbedField struct {
	Name   string
	Value  string
	Inline bool
}

type Component struct {
	Label    string
	CustomID string
	Style    ButtonStyle
	Disabled bool
	// Emoji is a unicode emoji shown before the label. Custom guild emoji are
	// deliberately unsupported: they would tie stored menu data to one guild.
	Emoji string
}

type ButtonStyle string

const (
	ButtonPrimary   ButtonStyle = "primary"
	ButtonSecondary ButtonStyle = "secondary"
	ButtonSuccess   ButtonStyle = "success"
	ButtonDanger    ButtonStyle = "danger"
)

type ChannelKind string

const (
	ChannelCategory ChannelKind = "category"
	ChannelVoice    ChannelKind = "voice"
)

type VoiceJoin struct {
	GuildID, UserID, DisplayName, ChannelID string
}

type VoiceAccess string

const (
	VoiceOpen   VoiceAccess = "open"
	VoiceLocked VoiceAccess = "locked"
	VoiceHidden VoiceAccess = "hidden"
)

type VoiceRoomSpec struct {
	GuildID, ParentID, Name, OwnerID, BotUserID string
	UserLimit                                   int
}

// VoiceStates reads the gateway's voice-state cache. known is false until the
// guild's snapshot has arrived; callers must not treat unknown as empty.
type VoiceStates interface {
	ChannelMemberCount(guildID, channelID string) (count int, known bool)
	MemberChannel(guildID, userID string) (channelID string, known bool)
}
