-- Match-v5 reports each player's real position once a game is over, so a
-- settled game's lineup no longer has to be guessed from champion data.
ALTER TABLE riot_market_participants ADD COLUMN position TEXT NOT NULL DEFAULT '';
