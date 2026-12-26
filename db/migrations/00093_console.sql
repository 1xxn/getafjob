-- What the console shows of one source of jobs: how its reads went, day by day. Kept 60 days.

-- +goose Up
-- jobs is how many IT jobs the source had after the last read of the day, error the last code of the day.
CREATE TABLE board_days (
  board_id bigint NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
  day      date NOT NULL,
  reads    integer NOT NULL DEFAULT 0,
  failed   integer NOT NULL DEFAULT 0,
  jobs     integer NOT NULL DEFAULT 0,
  error    text NOT NULL DEFAULT '' CHECK (length(error) <= 200),
  PRIMARY KEY (board_id, day)
);
CREATE INDEX board_days_day ON board_days (day);
ALTER TABLE board_days ENABLE ROW LEVEL SECURITY;
ALTER TABLE board_days FORCE ROW LEVEL SECURITY;
CREATE POLICY board_days_system ON board_days USING (app_is_system()) WITH CHECK (app_is_system());

-- +goose Down
DROP TABLE board_days;
