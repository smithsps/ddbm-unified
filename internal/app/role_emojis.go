package app

import (
	"context"
	_ "embed"
	"fmt"
	"sync"
	"time"

	"github.com/smithsps/ddbm-unified/internal/ports"
)

const (
	roleTop     = "ddbm_role_top"
	roleJungle  = "ddbm_role_jungle"
	roleMid     = "ddbm_role_mid"
	roleBot     = "ddbm_role_bot"
	roleSupport = "ddbm_role_support"
)

var roleOrder = []string{roleTop, roleJungle, roleMid, roleBot, roleSupport}

//go:embed assets/role_top.png
var roleTopImage []byte

//go:embed assets/role_jungle.png
var roleJungleImage []byte

//go:embed assets/role_mid.png
var roleMidImage []byte

//go:embed assets/role_bot.png
var roleBotImage []byte

//go:embed assets/role_support.png
var roleSupportImage []byte

var roleImages = map[string][]byte{
	roleTop: roleTopImage, roleJungle: roleJungleImage, roleMid: roleMidImage, roleBot: roleBotImage, roleSupport: roleSupportImage,
}

// RoleEmojis resolves the five role headers to application emoji mentions.
// Its images are Riot's official ranked-position assets (Gold variants).
type RoleEmojis struct {
	Discord ports.Discord
	Clock   ports.Clock

	mu       sync.Mutex
	seeded   bool
	byName   map[string]string
	failedAt map[string]time.Time
}

func (e *RoleEmojis) Mentions(ctx context.Context) []string {
	mentions := make([]string, 0, len(roleOrder))
	for _, name := range roleOrder {
		mentions = append(mentions, e.mention(ctx, name))
	}
	return mentions
}

func (e *RoleEmojis) mention(ctx context.Context, name string) string {
	if e == nil || e.Discord == nil || len(roleImages[name]) == 0 {
		return ""
	}
	e.mu.Lock()
	if err := e.ensureSeededLocked(ctx); err != nil {
		e.mu.Unlock()
		return ""
	}
	if id, ok := e.byName[name]; ok {
		e.mu.Unlock()
		return fmt.Sprintf("<:%s:%s>", name, id)
	}
	clock := e.clock()
	if until, failed := e.failedAt[name]; failed && clock.Now().Before(until) {
		e.mu.Unlock()
		return ""
	}
	e.mu.Unlock()

	emoji, err := e.Discord.CreateApplicationEmoji(ctx, name, roleImages[name])
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.failedAt[name] = clock.Now().Add(championEmojiBackoff)
		return ""
	}
	e.byName[name] = emoji.ID
	return fmt.Sprintf("<:%s:%s>", name, emoji.ID)
}

func (e *RoleEmojis) ensureSeededLocked(ctx context.Context) error {
	if e.seeded {
		return nil
	}
	existing, err := e.Discord.ListApplicationEmojis(ctx)
	if err != nil {
		return err
	}
	e.byName = map[string]string{}
	e.failedAt = map[string]time.Time{}
	for _, emoji := range existing {
		e.byName[emoji.Name] = emoji.ID
	}
	e.seeded = true
	return nil
}

func (e *RoleEmojis) clock() ports.Clock {
	if e.Clock != nil {
		return e.Clock
	}
	return ports.SystemClock{}
}
