-- Forms read before a job is chosen. job_forms holds what a form asks: text the employer publishes, shared by all users.
-- form_checks holds per user what of it nobody can answer yet; the questions are the employer's text, never an answer.
-- agent_jobs is what the autopilot can choose from, with how far each form can be filled in alone.

-- +goose Up
CREATE TABLE job_forms (
  job_id       bigint PRIMARY KEY REFERENCES jobs (id) ON DELETE CASCADE,
  state        text NOT NULL CHECK (state IN ('read', 'none', 'blocked', 'account')),
  fields       jsonb NOT NULL DEFAULT '[]' CHECK (length(fields::text) <= 600000),
  hash         text NOT NULL DEFAULT '',
  seen         boolean NOT NULL DEFAULT false, -- a run reported it, no reader
  content_hash text NOT NULL,                  -- the posting it belongs to; another one is read again
  read_at      timestamptz NOT NULL,
  next_read    timestamptz NOT NULL
);

CREATE TABLE form_checks (
  user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  job_id     bigint NOT NULL REFERENCES jobs (id) ON DELETE CASCADE,
  form_hash  text NOT NULL,
  basis      text NOT NULL, -- what the answers rest on: another basis is checked again
  misfit     text NOT NULL DEFAULT '' CHECK (length(misfit) <= 40),
  open_count smallint NOT NULL,
  open       jsonb NOT NULL DEFAULT '[]' CHECK (length(open::text) <= 200000),
  checked_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, job_id)
);
CREATE INDEX form_checks_job ON form_checks (job_id);
ALTER TABLE form_checks ENABLE ROW LEVEL SECURITY;
ALTER TABLE form_checks FORCE ROW LEVEL SECURITY;
CREATE POLICY form_checks_tenant ON form_checks
  USING (user_id = app_user_id() OR app_is_system())
  WITH CHECK (user_id = app_user_id() OR app_is_system());

-- The title has to be one the user looks for or close to one: a posting that only reads like the profile is for them to
-- pick. Applications by mail are never run (#159). LinkedIn and Indeed take one only through Easy Apply. The hosts of job
-- boards that only show postings are known to the program, which leaves them out by host. planned: chosen by the autopilot,
-- not started yet.
CREATE VIEW agent_jobs WITH (security_invoker = true) AS
SELECT m.user_id, m.job_id, m.score, coalesce(s.min_score, 60)::smallint AS min_score, j.first_seen, h.host::text AS host,
  coalesce(f.state, '')::text AS form_state, coalesce(f.hash, '')::text AS form_hash,
  CASE
    WHEN f.state IN ('blocked', 'account') THEN f.state
    WHEN f.state = 'read' AND c.form_hash = f.hash THEN
      CASE WHEN c.misfit <> '' THEN 'misfit' WHEN c.open_count = 0 THEN 'ready' ELSE 'waiting' END
    ELSE 'unknown'
  END::text AS standing,
  coalesce(c.misfit, '')::text AS misfit, coalesce(c.open_count, 0)::smallint AS open_count,
  coalesce(a.state = 'queued', false)::boolean AS planned
FROM matches m
JOIN jobs j ON j.id = m.job_id
LEFT JOIN autonomy_settings s ON s.user_id = m.user_id
LEFT JOIN job_forms f ON f.job_id = m.job_id
LEFT JOIN form_checks c ON c.user_id = m.user_id AND c.job_id = m.job_id
LEFT JOIN applications a ON a.user_id = m.user_id AND a.job_id = m.job_id
-- OFFSET 0 keeps the host from being cut out of the address again for every condition.
CROSS JOIN LATERAL (SELECT lower(coalesce(substring(coalesce(nullif(j.apply_url, ''), j.url) from '^[a-zA-Z]+://([^/:?#]+)'), '')) AS host OFFSET 0) h
WHERE m.decision = 'match'
  AND NOT m.reasons @> '[{"code": "title.none"}]' AND NOT m.reasons @> '[{"code": "title.leads"}]'
  AND j.status = 'open'
  AND coalesce(j.apply_url, '') NOT ILIKE 'mailto:%'
  AND (coalesce(s.easy_apply_enabled, false) OR h.host !~ '(^|\.)(linkedin|indeed)\.com$')
  AND (a.id IS NULL OR a.state IN ('discovered', 'matched') OR a.state = 'queued' AND a.wanted_at IS NULL AND NOT a.urgent);

-- +goose Down
DROP VIEW agent_jobs;
DROP TABLE form_checks;
DROP TABLE job_forms;
