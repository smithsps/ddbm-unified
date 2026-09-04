package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// RoleMenu is a self-service role picker: one posted Discord message with a
// launcher button, plus the roles a member may toggle. The projection fields
// mirror MarketProjection because the publish problem is the same one.
type RoleMenu struct {
	ID          string
	GuildID     string
	ChannelID   string
	Title       string
	Description string
	Nonce       string
	// Published records that an admin has asked for this menu to go out. The
	// reconciliation pass only repairs published menus.
	Published       bool
	MessageID       string
	Revision        int
	AppliedRevision int
	Status          string
	LastError       string
	Attempt         int
	NextRetryAt     time.Time
	Options         []RoleMenuOption
}

type RoleMenuOption struct {
	ID       int64
	MenuID   string
	RoleID   string
	Label    string
	Emoji    string
	Position int
}

const roleMenuColumns = `id,guild_id,channel_id,title,description,nonce,published,coalesce(message_id,''),
revision,applied_revision,status,last_error,attempt,coalesce(next_retry_at,'')`

func scanRoleMenu(scan func(...any) error) (RoleMenu, error) {
	var m RoleMenu
	var retry string
	var published int
	err := scan(&m.ID, &m.GuildID, &m.ChannelID, &m.Title, &m.Description, &m.Nonce, &published, &m.MessageID,
		&m.Revision, &m.AppliedRevision, &m.Status, &m.LastError, &m.Attempt, &retry)
	m.Published = published == 1
	if retry != "" {
		m.NextRetryAt = parseTime(retry)
	}
	return m, err
}

// CreateRoleMenu stores a menu with no options yet. The caller supplies the ID
// and nonce so both are stable for the life of the menu's Discord message.
func (s *Store) CreateRoleMenu(ctx context.Context, m RoleMenu, at time.Time) error {
	if m.ID == "" || m.GuildID == "" || m.ChannelID == "" || m.Nonce == "" {
		return errors.New("a role menu needs an id, guild, channel, and nonce")
	}
	if strings.TrimSpace(m.Title) == "" {
		return errors.New("a role menu needs a title")
	}
	stamp := now(at)
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, `
INSERT INTO role_menus(id,guild_id,channel_id,title,description,nonce,revision,created_at,updated_at)
VALUES(?,?,?,?,?,?,1,?,?)`, m.ID, m.GuildID, m.ChannelID, strings.TrimSpace(m.Title), m.Description, m.Nonce, stamp, stamp)
		return err
	})
}

// UpdateRoleMenu changes the presentation of a menu and bumps its revision so
// the reconciliation pass edits the posted message.
func (s *Store) UpdateRoleMenu(ctx context.Context, guildID, id, title, description string, at time.Time) error {
	if strings.TrimSpace(title) == "" {
		return errors.New("a role menu needs a title")
	}
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `
UPDATE role_menus SET title=?,description=?,revision=revision+1,status='pending',updated_at=?
WHERE guild_id=? AND id=?`, strings.TrimSpace(title), description, now(at), guildID, id)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

// DeleteRoleMenu removes the menu and its options. The caller is responsible
// for deleting the Discord message; the row is gone either way so a failed
// delete cannot resurrect the menu.
func (s *Store) DeleteRoleMenu(ctx context.Context, guildID, id string) error {
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, "DELETE FROM role_menus WHERE guild_id=? AND id=?", guildID, id)
		if err != nil {
			return err
		}
		return requireRow(res)
	})
}

// AddRoleMenuOption appends a role to a menu. An empty Position takes the next
// free slot so the admin UI does not have to compute one.
func (s *Store) AddRoleMenuOption(ctx context.Context, guildID string, o RoleMenuOption, at time.Time) error {
	if o.MenuID == "" || o.RoleID == "" || strings.TrimSpace(o.Label) == "" {
		return errors.New("a role option needs a menu, role, and label")
	}
	stamp := now(at)
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		var owned int
		if err := c.QueryRowContext(ctx, "SELECT count(*) FROM role_menus WHERE guild_id=? AND id=?", guildID, o.MenuID).Scan(&owned); err != nil {
			return err
		}
		if owned == 0 {
			return ErrNotFound
		}
		position := o.Position
		if position == 0 {
			var next sql.NullInt64
			if err := c.QueryRowContext(ctx, "SELECT max(position) FROM role_menu_options WHERE menu_id=?", o.MenuID).Scan(&next); err != nil {
				return err
			}
			position = int(next.Int64) + 1
		}
		_, err := c.ExecContext(ctx, `
INSERT INTO role_menu_options(menu_id,role_id,label,emoji,position,created_at) VALUES(?,?,?,?,?,?)`,
			o.MenuID, o.RoleID, strings.TrimSpace(o.Label), strings.TrimSpace(o.Emoji), position, stamp)
		if err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		_, err = c.ExecContext(ctx, "UPDATE role_menus SET revision=revision+1,status='pending',updated_at=? WHERE id=?", stamp, o.MenuID)
		return err
	})
}

func (s *Store) DeleteRoleMenuOption(ctx context.Context, guildID, menuID string, optionID int64, at time.Time) error {
	stamp := now(at)
	return s.WithImmediateTx(ctx, func(c *sql.Conn) error {
		res, err := c.ExecContext(ctx, `
DELETE FROM role_menu_options WHERE id=? AND menu_id IN (SELECT id FROM role_menus WHERE guild_id=? AND id=?)`,
			optionID, guildID, menuID)
		if err != nil {
			return err
		}
		if err := requireRow(res); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, "UPDATE role_menus SET revision=revision+1,status='pending',updated_at=? WHERE id=?", stamp, menuID)
		return err
	})
}

// GetRoleMenu loads one menu with its options in display order.
func (s *Store) GetRoleMenu(ctx context.Context, id string) (RoleMenu, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+roleMenuColumns+" FROM role_menus WHERE id=?", id)
	m, err := scanRoleMenu(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return RoleMenu{}, ErrNotFound
	}
	if err != nil {
		return RoleMenu{}, err
	}
	m.Options, err = s.roleMenuOptions(ctx, id)
	return m, err
}

func (s *Store) ListRoleMenus(ctx context.Context, guildID string) ([]RoleMenu, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+roleMenuColumns+" FROM role_menus WHERE guild_id=? ORDER BY created_at DESC", guildID)
	if err != nil {
		return nil, err
	}
	menus, err := collectRoleMenus(rows)
	if err != nil {
		return nil, err
	}
	for i := range menus {
		if menus[i].Options, err = s.roleMenuOptions(ctx, menus[i].ID); err != nil {
			return nil, err
		}
	}
	return menus, nil
}

// PendingRoleMenus returns published menus whose Discord message is missing or
// behind, skipping any still inside their retry backoff. An unpublished menu
// is never returned: posting it for the first time is an explicit admin action.
func (s *Store) PendingRoleMenus(ctx context.Context, guildID string, at time.Time, limit int) ([]RoleMenu, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+roleMenuColumns+` FROM role_menus
WHERE guild_id=? AND published=1 AND (message_id IS NULL OR applied_revision<revision OR status IN ('pending','error'))
  AND (next_retry_at IS NULL OR next_retry_at<=?)
ORDER BY updated_at LIMIT ?`, guildID, now(at), limit)
	if err != nil {
		return nil, err
	}
	menus, err := collectRoleMenus(rows)
	if err != nil {
		return nil, err
	}
	for i := range menus {
		if menus[i].Options, err = s.roleMenuOptions(ctx, menus[i].ID); err != nil {
			return nil, err
		}
	}
	return menus, nil
}

// UpdateRoleMenuProjection records the outcome of a publish attempt. It never
// touches presentation columns, so it cannot clobber a concurrent edit.
func (s *Store) UpdateRoleMenuProjection(ctx context.Context, m RoleMenu, at time.Time) error {
	var retry any
	if !m.NextRetryAt.IsZero() {
		retry = now(m.NextRetryAt)
	}
	var messageID any
	if m.MessageID != "" {
		messageID = m.MessageID
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE role_menus SET published=1,message_id=?,applied_revision=?,status=?,last_error=?,attempt=?,next_retry_at=?,updated_at=?
WHERE id=?`, messageID, m.AppliedRevision, m.Status, m.LastError, m.Attempt, retry, now(at), m.ID)
	return err
}

// ResetRoleMenuProjection forgets the posted message so the next pass reposts.
func (s *Store) ResetRoleMenuProjection(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE role_menus SET message_id=NULL,applied_revision=0,status='pending',attempt=0,next_retry_at=NULL,updated_at=?
WHERE id=?`, now(at), id)
	return err
}

func (s *Store) roleMenuOptions(ctx context.Context, menuID string) ([]RoleMenuOption, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT id,menu_id,role_id,label,emoji,position FROM role_menu_options WHERE menu_id=? ORDER BY position,id", menuID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleMenuOption{}
	for rows.Next() {
		var o RoleMenuOption
		if err := rows.Scan(&o.ID, &o.MenuID, &o.RoleID, &o.Label, &o.Emoji, &o.Position); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func collectRoleMenus(rows *sql.Rows) ([]RoleMenu, error) {
	defer rows.Close()
	out := []RoleMenu{}
	for rows.Next() {
		m, err := scanRoleMenu(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func requireRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
