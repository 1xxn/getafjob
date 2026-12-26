-- What the operator needs to know that nothing kept so far: figures per day, errors, mails that went out, runners,
-- and announcements to the customers.

-- +goose Up
-- One row per figure and day. label splits a figure, such as by application system. No row: not measured.
CREATE TABLE metrics_daily (
  day    date NOT NULL,
  metric text NOT NULL CHECK (metric ~ '^[a-z][a-z0-9_]{1,39}$'),
  label  text NOT NULL DEFAULT '' CHECK (length(label) <= 80),
  value  bigint NOT NULL,
  PRIMARY KEY (day, metric, label)
);
ALTER TABLE metrics_daily ENABLE ROW LEVEL SECURITY;
ALTER TABLE metrics_daily FORCE ROW LEVEL SECURITY;
CREATE POLICY metrics_daily_system ON metrics_daily USING (app_is_system()) WITH CHECK (app_is_system());

-- An error once per place and cause. cause holds no numbers, addresses or names.
CREATE TABLE errors (
  id       bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  kind     text NOT NULL CHECK (kind IN ('page', 'job')),
  place    text NOT NULL CHECK (length(place) <= 200),
  cause    text NOT NULL CHECK (length(cause) <= 500),
  count    integer NOT NULL DEFAULT 1,
  first_at timestamptz NOT NULL,
  last_at  timestamptz NOT NULL,
  version  text NOT NULL DEFAULT '' CHECK (length(version) <= 100),
  done_at  timestamptz
);
CREATE UNIQUE INDEX errors_cause ON errors (kind, place, md5(cause));
CREATE INDEX errors_last ON errors (last_at DESC, id DESC);
ALTER TABLE errors ENABLE ROW LEVEL SECURITY;
ALTER TABLE errors FORCE ROW LEVEL SECURITY;
CREATE POLICY errors_system ON errors USING (app_is_system()) WITH CHECK (app_is_system());

-- The number the user saw on the page, to find the error behind a complaint. Kept 30 days.
CREATE TABLE error_hits (
  number   text PRIMARY KEY CHECK (length(number) BETWEEN 4 AND 20),
  error_id bigint NOT NULL REFERENCES errors (id) ON DELETE CASCADE,
  user_id  uuid REFERENCES users (id) ON DELETE SET NULL,
  at       timestamptz NOT NULL
);
CREATE INDEX error_hits_error ON error_hits (error_id, at DESC);
CREATE INDEX error_hits_user ON error_hits (user_id) WHERE user_id IS NOT NULL;
ALTER TABLE error_hits ENABLE ROW LEVEL SECURITY;
ALTER TABLE error_hits FORCE ROW LEVEL SECURITY;
CREATE POLICY error_hits_system ON error_hits USING (app_is_system()) WITH CHECK (app_is_system());

-- Every mail to a person: that it went out, never what it says. Kept 30 days.
CREATE TABLE mail_log (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id      uuid REFERENCES users (id) ON DELETE CASCADE, -- null: to somebody without an account
  kind         text NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_]{1,39}$'),
  at           timestamptz NOT NULL,
  result       text NOT NULL CHECK (result IN ('sent', 'failed', 'refused', 'bounced')),
  detail       text NOT NULL DEFAULT '' CHECK (length(detail) <= 100),
  message_hash bytea CHECK (length(message_hash) = 32) -- of the Message-ID, to recognize it when it comes back
);
CREATE INDEX mail_log_user ON mail_log (user_id, id DESC) WHERE user_id IS NOT NULL;
CREATE INDEX mail_log_at ON mail_log (at);
CREATE INDEX mail_log_message ON mail_log (message_hash) WHERE message_hash IS NOT NULL;
ALTER TABLE mail_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE mail_log FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_log_system ON mail_log USING (app_is_system()) WITH CHECK (app_is_system());

CREATE TABLE runners (
  id       text PRIMARY KEY CHECK (length(id) BETWEEN 1 AND 100),
  kind     text NOT NULL CHECK (kind IN ('server', 'home')),
  version  text NOT NULL DEFAULT '' CHECK (length(version) <= 100),
  places   integer NOT NULL DEFAULT 0, -- 0: it did not say
  first_at timestamptz NOT NULL,
  last_at  timestamptz NOT NULL
);
CREATE INDEX runners_last ON runners (last_at DESC);
ALTER TABLE runners ENABLE ROW LEVEL SECURITY;
ALTER TABLE runners FORCE ROW LEVEL SECURITY;
CREATE POLICY runners_system ON runners USING (app_is_system()) WITH CHECK (app_is_system());

-- Customers who need the operator, found every few minutes: the list and the overview ask for them all the time.
CREATE TABLE customer_help (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  reason  text NOT NULL CHECK (reason IN ('payment', 'unclear', 'stuck', 'failing', 'mail')),
  since   timestamptz NOT NULL
);
ALTER TABLE customer_help ENABLE ROW LEVEL SECURITY;
ALTER TABLE customer_help FORCE ROW LEVEL SECURITY;
CREATE POLICY customer_help_system ON customer_help USING (app_is_system()) WITH CHECK (app_is_system());

-- Alerts that went out by mail or push: one per cause and day.
CREATE TABLE alert_notices (
  day     date NOT NULL,
  code    text NOT NULL CHECK (length(code) <= 60),
  subject text NOT NULL DEFAULT '' CHECK (length(subject) <= 200),
  PRIMARY KEY (day, code, subject)
);
ALTER TABLE alert_notices ENABLE ROW LEVEL SECURITY;
ALTER TABLE alert_notices FORCE ROW LEVEL SECURITY;
CREATE POLICY alert_notices_system ON alert_notices USING (app_is_system()) WITH CHECK (app_is_system());

-- Messages of the operator to all customers or those of a plan. title and text by language.
CREATE TABLE announcements (
  id           uuid PRIMARY KEY,
  kind         text NOT NULL CHECK (kind IN ('news', 'terms')),
  title        jsonb NOT NULL CHECK (length(title::text) <= 1000),
  text         jsonb NOT NULL CHECK (length(text::text) <= 20000),
  audience     text NOT NULL CHECK (length(audience) <= 30),
  banner       boolean NOT NULL,
  mail         boolean NOT NULL,
  from_at      timestamptz NOT NULL,
  until_at     timestamptz,
  effective_at timestamptz,
  by_name      text NOT NULL DEFAULT '' CHECK (length(by_name) <= 254),
  created_at   timestamptz NOT NULL,
  stopped_at   timestamptz,
  mailed_at    timestamptz -- everybody has their mail
);
CREATE INDEX announcements_open ON announcements (from_at) WHERE stopped_at IS NULL;
ALTER TABLE announcements ENABLE ROW LEVEL SECURITY;
ALTER TABLE announcements FORCE ROW LEVEL SECURITY;
CREATE POLICY announcements_system ON announcements USING (app_is_system()) WITH CHECK (app_is_system());

-- What a person has of an announcement. A row is written before the mail goes out, so that nobody gets it twice.
CREATE TABLE announcement_people (
  announcement_id uuid NOT NULL REFERENCES announcements (id) ON DELETE CASCADE,
  user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  mail            text NOT NULL DEFAULT '' CHECK (mail IN ('', 'taken', 'sent', 'failed')),
  closed_at       timestamptz, -- they closed the banner
  PRIMARY KEY (announcement_id, user_id)
);
CREATE INDEX announcement_people_user ON announcement_people (user_id);
ALTER TABLE announcement_people ENABLE ROW LEVEL SECURITY;
ALTER TABLE announcement_people FORCE ROW LEVEL SECURITY;
CREATE POLICY announcement_people_system ON announcement_people USING (app_is_system()) WITH CHECK (app_is_system());

-- News of the operator by mail, until the customer switches them off. A change of the terms goes to everybody.
ALTER TABLE notify_preferences ADD COLUMN email_news boolean NOT NULL DEFAULT true;

-- The console reads across all accounts.
CREATE INDEX application_events_at ON application_events (at);
CREATE INDEX submit_attempts_sent ON submit_attempts (started_at, user_id) WHERE outcome = 'submitted';
CREATE INDEX runs_leased ON runs (leased_at);
CREATE INDEX runs_application_all ON runs (application_id, leased_at DESC);
CREATE INDEX applications_updated ON applications (updated_at DESC, id DESC);
CREATE INDEX applications_stopped ON applications (updated_at DESC, id DESC) WHERE state IN ('parked', 'failed', 'submit_unknown');
CREATE INDEX users_created ON users (created_at DESC, id DESC);
CREATE INDEX users_seen ON users ((coalesce(last_seen_at, created_at)) DESC, id DESC);

-- The same rule, but its two settings are read once for each query instead of once for each row: a third of the time
-- for what reads across all accounts.
ALTER POLICY users_tenant ON users USING (id = (SELECT app_user_id()) OR (SELECT app_is_system()));
ALTER POLICY autonomy_settings_tenant ON autonomy_settings USING (user_id = (SELECT app_user_id()) OR (SELECT app_is_system()));
ALTER POLICY applications_tenant ON applications USING (user_id = (SELECT app_user_id()) OR (SELECT app_is_system()));
ALTER POLICY application_events_tenant ON application_events USING (user_id = (SELECT app_user_id()) OR (SELECT app_is_system()));
ALTER POLICY runs_tenant ON runs USING (user_id = (SELECT app_user_id()) OR (SELECT app_is_system()));
ALTER POLICY submit_attempts_read ON submit_attempts USING (user_id = (SELECT app_user_id()) OR (SELECT app_is_system()));

-- +goose Down
ALTER POLICY users_tenant ON users USING (id = app_user_id() OR app_is_system());
ALTER POLICY autonomy_settings_tenant ON autonomy_settings USING (user_id = app_user_id() OR app_is_system());
ALTER POLICY applications_tenant ON applications USING (user_id = app_user_id() OR app_is_system());
ALTER POLICY application_events_tenant ON application_events USING (user_id = app_user_id() OR app_is_system());
ALTER POLICY runs_tenant ON runs USING (user_id = app_user_id() OR app_is_system());
ALTER POLICY submit_attempts_read ON submit_attempts USING (user_id = app_user_id() OR app_is_system());
DROP INDEX users_seen;
DROP INDEX users_created;
DROP INDEX applications_stopped;
DROP INDEX applications_updated;
DROP INDEX runs_application_all;
DROP INDEX runs_leased;
DROP INDEX submit_attempts_sent;
DROP INDEX application_events_at;
ALTER TABLE notify_preferences DROP COLUMN email_news;
DROP TABLE announcement_people;
DROP TABLE announcements;
DROP TABLE alert_notices;
DROP TABLE customer_help;
DROP TABLE runners;
DROP TABLE mail_log;
DROP TABLE error_hits;
DROP TABLE errors;
DROP TABLE metrics_daily;
