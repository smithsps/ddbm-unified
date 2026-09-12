package riot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ChampionData resolves a League champion ID to its display assets.
type ChampionData interface {
	DisplayName(context.Context, int) string
	Tags(context.Context, int) []string
	IconURL(context.Context, int) string
	Slug(context.Context, int) string
	IconBytes(context.Context, int) ([]byte, error)
}

// Champions is a small, concurrent-safe Data Dragon client.
type Champions struct {
	HTTPClient                      *http.Client
	RefreshInterval, FailureBackoff time.Duration
	Clock                           func() time.Time
	BaseURL                         string
	Logger                          *slog.Logger

	mu        sync.Mutex
	version   string
	champions map[int]championInfo
	fetchedAt time.Time
	failedAt  time.Time
}

type championInfo struct {
	name, slug string
	tags       []string
}

func NewChampions(timeout time.Duration, logger *slog.Logger) *Champions {
	return &Champions{HTTPClient: &http.Client{Timeout: timeout}, RefreshInterval: 24 * time.Hour, FailureBackoff: 5 * time.Minute, Logger: logger}
}

func (c *Champions) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Champions) DisplayName(ctx context.Context, championID int) string {
	if championID <= 0 {
		return ""
	}
	_, champs := c.snapshot(ctx)
	if info, ok := champs[championID]; ok {
		return info.name
	}
	return fmt.Sprintf("Champion #%d", championID)
}

func (c *Champions) Tags(ctx context.Context, championID int) []string {
	if championID <= 0 {
		return nil
	}
	_, champs := c.snapshot(ctx)
	return append([]string(nil), champs[championID].tags...)
}

func (c *Champions) IconURL(ctx context.Context, championID int) string {
	if championID <= 0 {
		return ""
	}
	version, champs := c.snapshot(ctx)
	info, ok := champs[championID]
	if !ok || version == "" {
		return ""
	}
	return c.baseURL() + "/cdn/" + version + "/img/champion/" + info.slug + ".png"
}

func (c *Champions) Slug(ctx context.Context, championID int) string {
	if championID <= 0 {
		return ""
	}
	_, champs := c.snapshot(ctx)
	if info, ok := champs[championID]; ok {
		return info.slug
	}
	return ""
}

func (c *Champions) IconBytes(ctx context.Context, championID int) ([]byte, error) {
	url := c.IconURL(ctx, championID)
	if url == "" {
		return nil, fmt.Errorf("riot: no icon known for champion %d", championID)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client := c.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("riot: fetching champion icon: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("riot: champion icon returned status %d", response.StatusCode)
	}
	return io.ReadAll(response.Body)
}

func (c *Champions) snapshot(ctx context.Context) (string, map[int]championInfo) {
	c.ensureFresh(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version, c.champions
}

func (c *Champions) ensureFresh(ctx context.Context) {
	c.mu.Lock()
	stale := c.champions == nil || c.now().Sub(c.fetchedAt) > c.refreshInterval()
	backedOff := !c.failedAt.IsZero() && c.now().Sub(c.failedAt) < c.failureBackoff()
	c.mu.Unlock()
	if !stale || backedOff {
		return
	}
	version, champs, err := c.fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.failedAt = c.now()
		if c.Logger != nil {
			c.Logger.Warn("fetching champion data failed", "error", err)
		}
		return
	}
	c.version, c.champions, c.fetchedAt = version, champs, c.now()
	c.failedAt = time.Time{}
}

func (c *Champions) fetch(ctx context.Context) (string, map[int]championInfo, error) {
	var versions []string
	if err := c.getJSON(ctx, "/api/versions.json", &versions); err != nil {
		return "", nil, err
	}
	if len(versions) == 0 {
		return "", nil, fmt.Errorf("riot: data dragon returned no versions")
	}
	version := versions[0]
	var body struct {
		Data map[string]struct {
			Key  string   `json:"key"`
			Name string   `json:"name"`
			Tags []string `json:"tags"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, "/cdn/"+version+"/data/en_US/champion.json", &body); err != nil {
		return "", nil, err
	}
	champs := make(map[int]championInfo, len(body.Data))
	for slug, entry := range body.Data {
		id, err := strconv.Atoi(entry.Key)
		if err != nil {
			continue
		}
		champs[id] = championInfo{name: entry.Name, slug: slug, tags: entry.Tags}
	}
	return version, champs, nil
}

func (c *Champions) getJSON(ctx context.Context, path string, out any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+path, nil)
	if err != nil {
		return err
	}
	client := c.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("riot: data dragon: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("riot: data dragon returned status %d for %s", response.StatusCode, path)
	}
	if err := json.NewDecoder(response.Body).Decode(out); err != nil {
		return fmt.Errorf("riot: data dragon: decode %s: %w", path, err)
	}
	return nil
}

func (c *Champions) baseURL() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return "https://ddragon.leagueoflegends.com"
}
func (c *Champions) refreshInterval() time.Duration {
	if c.RefreshInterval <= 0 {
		return 24 * time.Hour
	}
	return c.RefreshInterval
}
func (c *Champions) failureBackoff() time.Duration {
	if c.FailureBackoff <= 0 {
		return 5 * time.Minute
	}
	return c.FailureBackoff
}
