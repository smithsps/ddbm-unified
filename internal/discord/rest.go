package discord

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/smithsps/ddbm-unified/internal/ports"
)

// REST is the production ports.Discord implementation. discordgo's REST
// methods do not take contexts, so every call runs behind a hard caller-side
// deadline. A timed-out HTTP request can still complete remotely; stable
// nonces make board creation safe to retry in that case.
type REST struct {
	Session       *discordgo.Session
	ApplicationID string
	Timeout       time.Duration
}

func NewREST(session *discordgo.Session, applicationID string) *REST {
	return &REST{Session: session, ApplicationID: applicationID, Timeout: 15 * time.Second}
}

func (r *REST) RegisterGuildCommands(ctx context.Context, guildID string, commands []ports.Command) error {
	_, err := bounded(ctx, r.timeout(), func() ([]*discordgo.ApplicationCommand, error) {
		return r.Session.ApplicationCommandBulkOverwrite(r.ApplicationID, guildID, discordCommands(commands))
	})
	return discordError(err)
}

func (r *REST) Acknowledge(ctx context.Context, interaction ports.Interaction, response ports.Response) error {
	_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
		return struct{}{}, r.Session.InteractionRespond(discordInteraction(interaction), discordResponse(response))
	})
	return discordError(err)
}

func (r *REST) EditOriginalResponse(ctx context.Context, interaction ports.Interaction, message ports.Message) error {
	_, err := bounded(ctx, r.timeout(), func() (*discordgo.Message, error) {
		return r.Session.InteractionResponseEdit(discordInteraction(interaction), discordWebhookEdit(message))
	})
	return discordError(err)
}

func (r *REST) CreateMessage(ctx context.Context, channelID string, message ports.Message) (ports.MessageRef, error) {
	created, err := bounded(ctx, r.timeout(), func() (*discordgo.Message, error) {
		return r.createMessage(channelID, message)
	})
	if err != nil {
		return ports.MessageRef{}, discordError(err)
	}
	return ports.MessageRef{ChannelID: channelID, MessageID: created.ID}, nil
}

func (r *REST) EditMessage(ctx context.Context, ref ports.MessageRef, message ports.Message) error {
	edit := &discordgo.MessageEdit{ID: ref.MessageID, Channel: ref.ChannelID}
	if message.V2 != nil {
		edit.Flags = discordgo.MessageFlagsIsComponentsV2
		edit.Content = stringPtr("")
		edit.Embeds = embedPtr([]*discordgo.MessageEmbed{})
		edit.Components = componentPtr(discordComponentsV2(message.V2, message.Components))
	} else {
		edit.Content = stringPtr(message.Content)
		edit.Embeds = embedPtr(discordEmbeds(message.Embeds))
		edit.Components = componentPtr(discordComponents(message.Components))
	}
	_, err := bounded(ctx, r.timeout(), func() (*discordgo.Message, error) {
		return r.Session.ChannelMessageEditComplex(edit)
	})
	return discordError(err)
}

func (r *REST) GetMessage(ctx context.Context, ref ports.MessageRef) (ports.Message, error) {
	message, err := bounded(ctx, r.timeout(), func() (*discordgo.Message, error) {
		return r.Session.ChannelMessage(ref.ChannelID, ref.MessageID)
	})
	if err != nil {
		return ports.Message{}, discordError(err)
	}
	return portMessage(message), nil
}

func (r *REST) DeleteMessage(ctx context.Context, ref ports.MessageRef) error {
	_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
		return struct{}{}, r.Session.ChannelMessageDelete(ref.ChannelID, ref.MessageID)
	})
	return discordError(err)
}

func (r *REST) GetGuildMember(ctx context.Context, guildID, userID string) (ports.GuildMember, error) {
	member, err := bounded(ctx, r.timeout(), func() (*discordgo.Member, error) {
		return r.Session.GuildMember(guildID, userID)
	})
	if err != nil {
		return ports.GuildMember{}, discordError(err)
	}
	result := ports.GuildMember{GuildID: guildID, Nick: member.Nick, Roles: append([]string(nil), member.Roles...)}
	if member.User != nil {
		result.User = ports.User{ID: member.User.ID, Username: member.User.Username, DisplayName: member.Nick}
	}
	return result, nil
}

// ListGuildRoles returns the guild's roles, highest first, so an admin picking
// a role from a list sees them in the same order Discord shows them.
func (r *REST) ListGuildRoles(ctx context.Context, guildID string) ([]ports.Role, error) {
	roles, err := bounded(ctx, r.timeout(), func() ([]*discordgo.Role, error) {
		return r.Session.GuildRoles(guildID)
	})
	if err != nil {
		return nil, discordError(err)
	}
	out := make([]ports.Role, 0, len(roles))
	for _, role := range roles {
		if role == nil {
			continue
		}
		out = append(out, ports.Role{ID: role.ID, Name: role.Name, Position: role.Position, Managed: role.Managed})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Position > out[j].Position })
	return out, nil
}

func (r *REST) AddGuildMemberRole(ctx context.Context, guildID, userID, roleID string) error {
	_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
		return struct{}{}, r.Session.GuildMemberRoleAdd(guildID, userID, roleID)
	})
	return discordError(err)
}

func (r *REST) RemoveGuildMemberRole(ctx context.Context, guildID, userID, roleID string) error {
	_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
		return struct{}{}, r.Session.GuildMemberRoleRemove(guildID, userID, roleID)
	})
	return discordError(err)
}

func (r *REST) ListApplicationEmojis(ctx context.Context) ([]ports.Emoji, error) {
	emojis, err := bounded(ctx, r.timeout(), func() ([]*discordgo.Emoji, error) {
		return r.Session.ApplicationEmojis(r.ApplicationID)
	})
	if err != nil {
		return nil, discordError(err)
	}
	out := make([]ports.Emoji, 0, len(emojis))
	for _, emoji := range emojis {
		out = append(out, ports.Emoji{ID: emoji.ID, Name: emoji.Name})
	}
	return out, nil
}

func (r *REST) CreateApplicationEmoji(ctx context.Context, name string, imagePNG []byte) (ports.Emoji, error) {
	image := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imagePNG)
	created, err := bounded(ctx, r.timeout(), func() (*discordgo.Emoji, error) {
		return r.Session.ApplicationEmojiCreate(r.ApplicationID, &discordgo.EmojiParams{Name: name, Image: image})
	})
	if err != nil {
		return ports.Emoji{}, discordError(err)
	}
	return ports.Emoji{ID: created.ID, Name: created.Name}, nil
}

func (r *REST) ListRecentMessages(ctx context.Context, channelID string, limit int) ([]ports.MessageWithRef, error) {
	if limit <= 0 {
		return []ports.MessageWithRef{}, nil
	}
	if limit > 100 {
		limit = 100 // Discord's per-request maximum.
	}
	messages, err := bounded(ctx, r.timeout(), func() ([]*discordgo.Message, error) {
		return r.Session.ChannelMessages(channelID, limit, "", "", "")
	})
	if err != nil {
		return nil, discordError(err)
	}
	result := make([]ports.MessageWithRef, 0, len(messages))
	for _, message := range messages {
		result = append(result, ports.MessageWithRef{
			Ref:     ports.MessageRef{ChannelID: channelID, MessageID: message.ID},
			Message: portMessage(message),
		})
	}
	return result, nil
}

func (r *REST) timeout() time.Duration {
	if r.Timeout <= 0 {
		return 15 * time.Second
	}
	return r.Timeout
}

type result[T any] struct {
	value T
	err   error
}

func bounded[T any](ctx context.Context, timeout time.Duration, call func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resultCh := make(chan result[T], 1)
	go func() {
		value, err := call()
		resultCh <- result[T]{value: value, err: err}
	}()
	select {
	case result := <-resultCh:
		return result.value, result.err
	case <-callCtx.Done():
		return zero, callCtx.Err()
	}
}

func discordError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	var restError *discordgo.RESTError
	if errors.As(err, &restError) && restError.Response != nil {
		switch restError.Response.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("%w: %v", ports.ErrNotFound, err)
		case http.StatusTooManyRequests:
			return ports.RateLimitError{RetryAfter: retryAfter(restError.Response)}
		}
	}
	return fmt.Errorf("discord REST: %w", err)
}

func retryAfter(response *http.Response) time.Duration {
	seconds, err := strconv.ParseFloat(response.Header.Get("Retry-After"), 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}

func discordInteraction(interaction ports.Interaction) *discordgo.Interaction {
	return &discordgo.Interaction{
		ID: interaction.ID, AppID: interaction.ApplicationID, Token: interaction.Token,
		GuildID: interaction.GuildID, ChannelID: interaction.ChannelID,
	}
}

func discordResponse(response ports.Response) *discordgo.InteractionResponse {
	data := &discordgo.InteractionResponseData{}
	switch response.Kind {
	case ports.ResponseMessage:
		data.Content = response.Message.Content
		data.Embeds = discordEmbeds(response.Message.Embeds)
		data.Components = discordComponents(response.Message.Components)
		if response.Ephemeral {
			data.Flags = discordgo.MessageFlagsEphemeral
		}
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseChannelMessageWithSource, Data: data}
	case ports.ResponseModal:
		if response.Modal != nil {
			data.CustomID, data.Title = response.Modal.CustomID, response.Modal.Title
			data.Components = modalComponents(response.Modal.Inputs)
		}
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseModal, Data: data}
	case ports.ResponseDeferUpdate:
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredMessageUpdate}
	default:
		if response.Ephemeral {
			data.Flags = discordgo.MessageFlagsEphemeral
		}
		return &discordgo.InteractionResponse{Type: discordgo.InteractionResponseDeferredChannelMessageWithSource, Data: data}
	}
}

func discordCommands(commands []ports.Command) []*discordgo.ApplicationCommand {
	result := make([]*discordgo.ApplicationCommand, 0, len(commands))
	for _, command := range commands {
		result = append(result, &discordgo.ApplicationCommand{
			Name: command.Name, Description: command.Description,
			DefaultMemberPermissions: command.DefaultMemberPermissions,
			Options:                  discordCommandOptions(command.Options),
		})
	}
	return result
}

func discordCommandOptions(options []ports.CommandOption) []*discordgo.ApplicationCommandOption {
	result := make([]*discordgo.ApplicationCommandOption, 0, len(options))
	for _, option := range options {
		choices := make([]*discordgo.ApplicationCommandOptionChoice, 0, len(option.Choices))
		for _, choice := range option.Choices {
			choices = append(choices, &discordgo.ApplicationCommandOptionChoice{Name: choice.Name, Value: choice.Value})
		}
		var channelTypes []discordgo.ChannelType
		for _, kind := range option.ChannelKinds {
			switch kind {
			case ports.ChannelCategory:
				channelTypes = append(channelTypes, discordgo.ChannelTypeGuildCategory)
			case ports.ChannelVoice:
				channelTypes = append(channelTypes, discordgo.ChannelTypeGuildVoice)
			}
		}
		result = append(result, &discordgo.ApplicationCommandOption{
			ChannelTypes: channelTypes,
			Type:         discordOptionKind(option.Kind), Name: option.Name, Description: option.Description,
			Required: option.Required, Choices: choices, Options: discordCommandOptions(option.Options),
		})
	}
	return result
}

func discordOptionKind(kind ports.OptionKind) discordgo.ApplicationCommandOptionType {
	switch kind {
	case ports.OptionSubcommandGroup:
		return discordgo.ApplicationCommandOptionSubCommandGroup
	case ports.OptionSubcommand:
		return discordgo.ApplicationCommandOptionSubCommand
	case ports.OptionInteger:
		return discordgo.ApplicationCommandOptionInteger
	case ports.OptionUser:
		return discordgo.ApplicationCommandOptionUser
	case ports.OptionChannel:
		return discordgo.ApplicationCommandOptionChannel
	case ports.OptionRole:
		return discordgo.ApplicationCommandOptionRole
	case ports.OptionBoolean:
		return discordgo.ApplicationCommandOptionBoolean
	default:
		return discordgo.ApplicationCommandOptionString
	}
}

// discordgo v0.29 does not expose nonce/enforce_nonce on MessageSend. Send
// this small, API-compatible payload through its public rate-limit-aware REST
// request method instead of silently dropping our deduplication key.
type messageSendWithNonce struct {
	Content      string                       `json:"content,omitempty"`
	Embeds       []*discordgo.MessageEmbed    `json:"embeds,omitempty"`
	Components   []discordgo.MessageComponent `json:"components,omitempty"`
	Nonce        string                       `json:"nonce,omitempty"`
	EnforceNonce bool                         `json:"enforce_nonce,omitempty"`
	Flags        discordgo.MessageFlags       `json:"flags,omitempty"`
}

func (r *REST) createMessage(channelID string, message ports.Message) (*discordgo.Message, error) {
	endpoint := discordgo.EndpointChannelMessages(channelID)
	payload := messageSendWithNonce{Nonce: message.Nonce, EnforceNonce: message.Nonce != ""}
	if message.V2 != nil {
		payload.Flags = discordgo.MessageFlagsIsComponentsV2
		payload.Components = discordComponentsV2(message.V2, message.Components)
	} else {
		payload.Content = message.Content
		payload.Embeds = discordEmbeds(message.Embeds)
		payload.Components = discordComponents(message.Components)
	}
	body, err := r.Session.RequestWithBucketID("POST", endpoint, payload, endpoint)
	if err != nil {
		return nil, err
	}
	created := new(discordgo.Message)
	if err := json.Unmarshal(body, created); err != nil {
		return nil, fmt.Errorf("decode Discord create message response: %w", err)
	}
	return created, nil
}

func discordWebhookEdit(message ports.Message) *discordgo.WebhookEdit {
	return &discordgo.WebhookEdit{Content: stringPtr(message.Content), Embeds: embedPtr(discordEmbeds(message.Embeds)), Components: componentPtr(discordComponents(message.Components))}
}

func discordEmbeds(embeds []ports.Embed) []*discordgo.MessageEmbed {
	result := make([]*discordgo.MessageEmbed, 0, len(embeds))
	for _, embed := range embeds {
		fields := make([]*discordgo.MessageEmbedField, 0, len(embed.Fields))
		for _, field := range embed.Fields {
			fields = append(fields, &discordgo.MessageEmbedField{Name: field.Name, Value: field.Value, Inline: field.Inline})
		}
		discordEmbed := &discordgo.MessageEmbed{Title: embed.Title, Description: embed.Description, Color: embed.Color, Fields: fields}
		if embed.Footer != "" {
			discordEmbed.Footer = &discordgo.MessageEmbedFooter{Text: embed.Footer}
		}
		result = append(result, discordEmbed)
	}
	return result
}

// discordComponents packs buttons into action rows. Discord allows five
// buttons per row and five rows per message; a role panel can legitimately
// reach that, so anything beyond the last slot is dropped rather than sent as
// a payload Discord will reject.
func discordComponents(components []ports.Component) []discordgo.MessageComponent {
	if len(components) == 0 {
		return []discordgo.MessageComponent{}
	}
	if len(components) > maxButtonsPerRow*maxActionRows {
		components = components[:maxButtonsPerRow*maxActionRows]
	}
	rows := []discordgo.MessageComponent{}
	for start := 0; start < len(components); start += maxButtonsPerRow {
		end := min(start+maxButtonsPerRow, len(components))
		buttons := make([]discordgo.MessageComponent, 0, end-start)
		for _, component := range components[start:end] {
			button := discordgo.Button{Label: component.Label, CustomID: component.CustomID, Style: discordButtonStyle(component.Style), Disabled: component.Disabled}
			if component.Emoji != "" {
				button.Emoji = &discordgo.ComponentEmoji{Name: component.Emoji}
			}
			if button.Label == "" {
				buttons = append(buttons, emojiOnlyButton{button})
			} else {
				buttons = append(buttons, button)
			}
		}
		rows = append(rows, discordgo.ActionsRow{Components: buttons})
	}
	return rows
}

// discordgo serializes an empty button label; Discord expects it omitted for emoji-only buttons.
type emojiOnlyButton struct{ discordgo.Button }

func (b emojiOnlyButton) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal(b.Button)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	delete(fields, "label")
	return json.Marshal(fields)
}

func discordComponentsV2(v2 *ports.ComponentsV2, buttons []ports.Component) []discordgo.MessageComponent {
	blocks := []discordgo.MessageComponent{}
	if v2.ThumbnailURL != "" {
		blocks = append(blocks, discordgo.Section{Components: []discordgo.MessageComponent{discordgo.TextDisplay{Content: v2.Header}}, Accessory: discordgo.Thumbnail{Media: discordgo.UnfurledMediaItem{URL: v2.ThumbnailURL}}})
	} else {
		blocks = append(blocks, discordgo.TextDisplay{Content: v2.Header})
	}
	for _, line := range v2.Lines {
		blocks = append(blocks, discordgo.TextDisplay{Content: line})
	}
	blocks = append(blocks, discordComponents(buttons)...)
	container := discordgo.Container{Components: blocks}
	if v2.AccentColor != nil {
		container.AccentColor = v2.AccentColor
	}
	return []discordgo.MessageComponent{container}
}

const (
	maxButtonsPerRow = 5
	maxActionRows    = 5
)

func modalComponents(inputs []ports.TextInput) []discordgo.MessageComponent {
	result := make([]discordgo.MessageComponent, 0, len(inputs))
	for _, input := range inputs {
		style := discordgo.TextInputShort
		if input.Paragraph {
			style = discordgo.TextInputParagraph
		}
		result = append(result, discordgo.ActionsRow{Components: []discordgo.MessageComponent{discordgo.TextInput{
			CustomID: input.ID, Label: input.Label, Placeholder: input.Placeholder, Required: input.Required, Style: style, Value: input.Value,
		}}})
	}
	return result
}

func discordButtonStyle(style ports.ButtonStyle) discordgo.ButtonStyle {
	switch style {
	case ports.ButtonSuccess:
		return discordgo.SuccessButton
	case ports.ButtonDanger:
		return discordgo.DangerButton
	case ports.ButtonSecondary:
		return discordgo.SecondaryButton
	default:
		return discordgo.PrimaryButton
	}
}

func portMessage(message *discordgo.Message) ports.Message {
	result := ports.Message{Content: message.Content, Components: nil}
	for _, embed := range message.Embeds {
		portEmbed := ports.Embed{Title: embed.Title, Description: embed.Description, Color: embed.Color}
		if embed.Footer != nil {
			portEmbed.Footer = embed.Footer.Text
		}
		for _, field := range embed.Fields {
			portEmbed.Fields = append(portEmbed.Fields, ports.EmbedField{Name: field.Name, Value: field.Value, Inline: field.Inline})
		}
		result.Embeds = append(result.Embeds, portEmbed)
	}
	return result
}

func stringPtr(value string) *string { return &value }

func embedPtr(value []*discordgo.MessageEmbed) *[]*discordgo.MessageEmbed { return &value }

func componentPtr(value []discordgo.MessageComponent) *[]discordgo.MessageComponent { return &value }

// discordgo v0.29 predates Discord's Set Voice Channel Status permission.
const permissionSetVoiceChannelStatus int64 = 1 << 48

func (r *REST) CreateVoiceRoom(ctx context.Context, spec ports.VoiceRoomSpec) (string, error) {
	channel, err := bounded(ctx, r.timeout(), func() (*discordgo.Channel, error) {
		return r.Session.GuildChannelCreateComplex(spec.GuildID, discordgo.GuildChannelCreateData{Type: discordgo.ChannelTypeGuildVoice, ParentID: spec.ParentID, Name: spec.Name, UserLimit: spec.UserLimit}, discordgo.WithContext(ctx))
	})
	if err != nil {
		return "", discordError(err)
	}
	botAllow := int64(discordgo.PermissionViewChannel | discordgo.PermissionVoiceConnect | discordgo.PermissionManageChannels | discordgo.PermissionManageRoles)
	ownerAllow := int64(discordgo.PermissionViewChannel|discordgo.PermissionVoiceConnect|discordgo.PermissionManageChannels|discordgo.PermissionVoiceMoveMembers|discordgo.PermissionVoiceMuteMembers) | permissionSetVoiceChannelStatus
	for _, target := range []struct {
		id    string
		allow int64
	}{{spec.BotUserID, botAllow}, {spec.OwnerID, ownerAllow}} {
		_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
			return struct{}{}, r.Session.ChannelPermissionSet(channel.ID, target.id, discordgo.PermissionOverwriteTypeMember, target.allow, 0, discordgo.WithContext(ctx))
		})
		if err != nil {
			// A request cancellation must not prevent cleanup of a partially configured room.
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = r.DeleteChannel(cleanupCtx, channel.ID)
			cancel()
			return "", discordError(err)
		}
	}
	return channel.ID, nil
}

func everyoneOverwrite(allow, deny int64, access ports.VoiceAccess) (int64, int64) {
	const view = int64(discordgo.PermissionViewChannel)
	const connect = int64(discordgo.PermissionVoiceConnect)
	switch access {
	case ports.VoiceOpen:
		deny &^= view | connect
	case ports.VoiceLocked:
		deny = (deny | connect) &^ view
	case ports.VoiceHidden:
		deny |= view | connect
	}
	return allow &^ deny, deny
}

func (r *REST) SetVoiceRoomAccess(ctx context.Context, guildID, channelID string, access ports.VoiceAccess) error {
	if access != ports.VoiceOpen && access != ports.VoiceLocked && access != ports.VoiceHidden {
		return fmt.Errorf("invalid voice access %q", access)
	}
	channel, err := bounded(ctx, r.timeout(), func() (*discordgo.Channel, error) { return r.Session.Channel(channelID, discordgo.WithContext(ctx)) })
	if err != nil {
		return discordError(err)
	}
	var allow, deny int64
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.ID == guildID && overwrite.Type == discordgo.PermissionOverwriteTypeRole {
			allow, deny = overwrite.Allow, overwrite.Deny
			break
		}
	}
	allow, deny = everyoneOverwrite(allow, deny, access)
	_, err = bounded(ctx, r.timeout(), func() (struct{}, error) {
		if allow == 0 && deny == 0 {
			return struct{}{}, r.Session.ChannelPermissionDelete(channelID, guildID, discordgo.WithContext(ctx))
		}
		return struct{}{}, r.Session.ChannelPermissionSet(channelID, guildID, discordgo.PermissionOverwriteTypeRole, allow, deny, discordgo.WithContext(ctx))
	})
	err = discordError(err)
	if allow == 0 && deny == 0 && errors.Is(err, ports.ErrNotFound) {
		return nil
	}
	return err
}

func (r *REST) AllowVoiceRoomMember(ctx context.Context, channelID, userID string) error {
	_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
		return struct{}{}, r.Session.ChannelPermissionSet(channelID, userID, discordgo.PermissionOverwriteTypeMember, discordgo.PermissionViewChannel|discordgo.PermissionVoiceConnect, 0, discordgo.WithContext(ctx))
	})
	return discordError(err)
}

func (r *REST) MoveGuildMember(ctx context.Context, guildID, userID, channelID string) error {
	_, err := bounded(ctx, r.timeout(), func() (struct{}, error) {
		return struct{}{}, r.Session.GuildMemberMove(guildID, userID, &channelID, discordgo.WithContext(ctx))
	})
	return discordError(err)
}

func (r *REST) DeleteChannel(ctx context.Context, channelID string) error {
	_, err := bounded(ctx, r.timeout(), func() (*discordgo.Channel, error) {
		return r.Session.ChannelDelete(channelID, discordgo.WithContext(ctx))
	})
	return discordError(err)
}
