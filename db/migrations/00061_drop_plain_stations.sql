-- Contract step of the sealed career stations (#559, #564): every position and degree is one record sealed with the
-- user's data key, so the plain columns go. The migration stops while a row is not sealed yet, so no entry is lost:
-- run a release with sealing (the worker seals old rows) until that is done.

-- +goose Up
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM work_experiences WHERE sealed IS NULL) OR EXISTS (SELECT 1 FROM educations WHERE sealed IS NULL) THEN
    RAISE EXCEPTION 'career stations are not all sealed yet: run the previous release until its worker seals them';
  END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE work_experiences
  DROP COLUMN company, DROP COLUMN title, DROP COLUMN location, DROP COLUMN workplace_type, DROP COLUMN start_date,
  DROP COLUMN end_date, DROP COLUMN is_current, DROP COLUMN sealed_bullets,
  ALTER COLUMN sealed SET NOT NULL;
ALTER TABLE educations
  DROP COLUMN institution, DROP COLUMN degree, DROP COLUMN field_of_study, DROP COLUMN start_date,
  DROP COLUMN end_date, DROP COLUMN is_current, DROP COLUMN grade,
  ALTER COLUMN sealed SET NOT NULL;

-- +goose Down
ALTER TABLE educations
  ALTER COLUMN sealed DROP NOT NULL,
  ADD COLUMN institution text NOT NULL DEFAULT '' CHECK (length(institution) <= 200),
  ADD COLUMN degree text NOT NULL DEFAULT '' CHECK (length(degree) <= 200),
  ADD COLUMN field_of_study text NOT NULL DEFAULT '' CHECK (length(field_of_study) <= 200),
  ADD COLUMN start_date text NOT NULL DEFAULT '' CHECK (length(start_date) <= 30),
  ADD COLUMN end_date text NOT NULL DEFAULT '' CHECK (length(end_date) <= 30),
  ADD COLUMN is_current boolean NOT NULL DEFAULT false,
  ADD COLUMN grade text NOT NULL DEFAULT '' CHECK (length(grade) <= 50);
ALTER TABLE work_experiences
  ALTER COLUMN sealed DROP NOT NULL,
  ADD COLUMN company text NOT NULL DEFAULT '' CHECK (length(company) <= 200),
  ADD COLUMN title text NOT NULL DEFAULT '' CHECK (length(title) <= 200),
  ADD COLUMN location text NOT NULL DEFAULT '' CHECK (length(location) <= 200),
  ADD COLUMN workplace_type text NOT NULL DEFAULT '' CHECK (workplace_type IN ('', 'remote', 'hybrid', 'onsite')),
  ADD COLUMN start_date text NOT NULL DEFAULT '' CHECK (length(start_date) <= 30),
  ADD COLUMN end_date text NOT NULL DEFAULT '' CHECK (length(end_date) <= 30),
  ADD COLUMN is_current boolean NOT NULL DEFAULT false,
  ADD COLUMN sealed_bullets bytea CHECK (sealed_bullets IS NULL OR length(sealed_bullets) <= 65536);
