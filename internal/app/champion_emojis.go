package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/smithsps/ddbm-unified/internal/ports"
	"github.com/smithsps/ddbm-unified/internal/riot"
)

const championEmojiBackoff = 5 * time.Minute

// ChampionEmojis resolves a champion to an application emoji mention.
type ChampionEmojis struct {
	Discord   ports.Discord
	Champions riot.ChampionData
	Clock     ports.Clock
	mu        sync.Mutex
	seeded    bool
	byName    map[string]string
	failedAt  map[string]time.Time
}

func (e *ChampionEmojis) Mention(ctx context.Context, championID int) string {
	if e == nil || e.Discord == nil || e.Champions == nil || championID <= 0 {
		return ""
	}
	slug := e.Champions.Slug(ctx, championID)
	if slug == "" {
		return ""
	}
	id, ok := e.resolve(ctx, slug, championID)
	if !ok {
		return ""
	}
	return fmt.Sprintf("<:%s:%s>", slug, id)
}

func (e *ChampionEmojis) resolve(ctx context.Context, slug string, championID int) (string, bool) {
	e.mu.Lock()
	if err := e.ensureSeededLocked(ctx); err != nil {
		e.mu.Unlock()
		return "", false
	}
	if id, ok := e.byName[slug]; ok {
		e.mu.Unlock()
		return id, true
	}
	if until, failed := e.failedAt[slug]; failed && e.Clock.Now().Before(until) {
		e.mu.Unlock()
		return "", false
	}
	e.mu.Unlock()
	id, err := e.upload(ctx, slug, championID)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.failedAt[slug] = e.Clock.Now().Add(championEmojiBackoff)
		return "", false
	}
	e.byName[slug] = id
	return id, true
}

func (e *ChampionEmojis) ensureSeededLocked(ctx context.Context) error {
	if e.seeded {
		return nil
	}
	existing, err := e.Discord.ListApplicationEmojis(ctx)
	if err != nil {
		return err
	}
	if e.byName == nil {
		e.byName = map[string]string{}
	}
	if e.failedAt == nil {
		e.failedAt = map[string]time.Time{}
	}
	for _, emoji := range existing {
		e.byName[emoji.Name] = emoji.ID
	}
	e.seeded = true
	return nil
}

func (e *ChampionEmojis) upload(ctx context.Context, slug string, championID int) (string, error) {
	image, err := e.Champions.IconBytes(ctx, championID)
	if err != nil {
		return "", err
	}
	emoji, err := e.Discord.CreateApplicationEmoji(ctx, slug, image)
	if err != nil {
		return "", err
	}
	return emoji.ID, nil
}
