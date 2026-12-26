-- Whose turn it is. picked: the user chose or resumed this run and waits for it. system: the application system (or the
-- site) it goes to, because many employers share one. home: it ran on the user's own computer, so with their own address,
-- and does not count for the limits of the server's.

-- +goose Up
ALTER TABLE runs
  ADD COLUMN picked boolean NOT NULL DEFAULT false,
  ADD COLUMN home   boolean NOT NULL DEFAULT false,
  ADD COLUMN system text NOT NULL DEFAULT '' CHECK (length(system) <= 253);
CREATE INDEX runs_system ON runs (system, leased_at DESC) WHERE NOT home;

-- +goose Down
DROP INDEX runs_system;
ALTER TABLE runs DROP COLUMN system, DROP COLUMN home, DROP COLUMN picked;
