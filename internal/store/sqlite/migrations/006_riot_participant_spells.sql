-- Summoner spells let the market board identify a jungler reliably before
-- assigning the other four lanes from champion roles.
ALTER TABLE riot_market_participants ADD COLUMN spell1_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE riot_market_participants ADD COLUMN spell2_id INTEGER NOT NULL DEFAULT 0;
