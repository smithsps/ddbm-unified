-- Champion ID per League market subject, used to render a champion icon and
-- name on the market board. Existing rows default to 0 (unknown).
ALTER TABLE riot_market_subjects ADD COLUMN champion_id INTEGER NOT NULL DEFAULT 0;

-- Every participant in a watched game, not just tracked subjects, so the
-- board can show the full allies versus enemies champion lineup.
CREATE TABLE riot_market_participants (
 market_id TEXT NOT NULL REFERENCES markets(id),
 champion_id INTEGER NOT NULL,
 team_id INTEGER NOT NULL
);
CREATE INDEX riot_market_participants_market ON riot_market_participants(market_id);
