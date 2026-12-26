package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
)

// addressed is who an announcement a is for. News also ask whether u wants them by mail.
const (
	addressed = `u.disabled_at IS NULL AND (a.audience = 'all' OR a.audience = coalesce(
		(SELECT b.granted FROM billing_subscriptions b WHERE b.user_id = u.id AND b.status <> 'ended'), 'free'))`
	byMail = addressed + ` AND (a.kind = 'terms' OR coalesce((SELECT n.email_news FROM notify_preferences n WHERE n.user_id = u.id), true))`
)

// AddAnnouncement stores an announcement.
func (s *Store) AddAnnouncement(ctx context.Context, a operator.Announcement, by *uuid.UUID, e operator.Entry) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO announcements (id, kind, title, text, audience, banner, mail, from_at, until_at, effective_at, by_name, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, coalesce((SELECT coalesce(nullif(display_name, ''), email::text) FROM users WHERE id = $11), ''), $12)`,
			a.ID, a.Kind, a.Title, a.Text, a.Audience, a.Banner, a.Mail, a.From, some(a.Until), some(a.Effective), by, a.Created); err != nil {
			return err
		}
		return addEntry(ctx, tx, e)
	})
}

// some turns the zero time into no time.
func some(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// Announcements returns the latest ones.
func (s *Store) Announcements(ctx context.Context, limit int) (out []operator.Announcement, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.id, a.kind, a.title, a.text, a.audience, a.banner, a.mail, a.from_at, a.until_at, a.effective_at, a.by_name, a.created_at, a.stopped_at,
				CASE WHEN a.mail THEN (SELECT count(*) FROM users u WHERE `+byMail+`) ELSE 0 END, coalesce(p.sent, 0), coalesce(p.failed, 0)
			FROM announcements a LEFT JOIN (SELECT announcement_id, count(*) FILTER (WHERE mail = 'sent') AS sent, count(*) FILTER (WHERE mail = 'failed') AS failed
				FROM announcement_people GROUP BY 1) p ON p.announcement_id = a.id
			ORDER BY a.created_at DESC, a.id DESC LIMIT $1`, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (a operator.Announcement, err error) {
			var until, effective *time.Time
			err = r.Scan(&a.ID, &a.Kind, &a.Title, &a.Text, &a.Audience, &a.Banner, &a.Mail, &a.From, &until, &effective, &a.By, &a.Created, &a.Stopped, &a.People, &a.Mailed, &a.Failed)
			if until != nil {
				a.Until = *until
			}
			if effective != nil {
				a.Effective = *effective
			}
			return a, err
		})
		return err
	})
	return out, err
}

// StopAnnouncement ends an announcement.
func (s *Store) StopAnnouncement(ctx context.Context, id uuid.UUID, at time.Time, e operator.Entry) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		n, err := tx.Exec(ctx, "UPDATE announcements SET stopped_at = $2 WHERE id = $1 AND stopped_at IS NULL", id, at)
		if err != nil {
			return err
		}
		if n.RowsAffected() == 0 {
			return operator.ErrNotFound
		}
		return addEntry(ctx, tx, e)
	})
}

// Banners returns what a user sees now, the latest first.
func (s *Store) Banners(ctx context.Context, userID uuid.UUID, locale string, now time.Time) (out []operator.Banner, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT a.id, a.kind, coalesce(a.title ->> $2, a.title ->> 'en'), coalesce(a.text ->> $2, a.text ->> 'en')
			FROM announcements a JOIN users u ON u.id = $1
			WHERE a.banner AND a.stopped_at IS NULL AND a.from_at <= $3 AND (a.until_at IS NULL OR a.until_at > $3) AND `+addressed+`
			  AND NOT EXISTS (SELECT 1 FROM announcement_people p WHERE p.announcement_id = a.id AND p.user_id = u.id AND p.closed_at IS NOT NULL)
			ORDER BY a.from_at DESC LIMIT 3`, userID, locale, now)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (b operator.Banner, err error) {
			err = r.Scan(&b.ID, &b.Kind, &b.Title, &b.Text)
			return b, err
		})
		return err
	})
	return out, err
}

// CloseBanner remembers that a user closed a banner.
func (s *Store) CloseBanner(ctx context.Context, userID, id uuid.UUID, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO announcement_people (announcement_id, user_id, closed_at) SELECT id, $2, $3 FROM announcements WHERE id = $1
			ON CONFLICT (announcement_id, user_id) DO UPDATE SET closed_at = excluded.closed_at`, id, userID, now)
		return err
	})
}

// TakeMails marks the next people of the oldest announcement whose mail is due. One that has nobody left is done;
// who signs up later has read the current terms and needs no old news.
func (s *Store) TakeMails(ctx context.Context, now time.Time, limit int) (out []operator.AnnouncementMail, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM announcements WHERE mail AND stopped_at IS NULL AND mailed_at IS NULL AND from_at <= $1
			ORDER BY from_at, id LIMIT 1 FOR UPDATE SKIP LOCKED`, now).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		rows, err := tx.Query(ctx, `WITH next AS (SELECT u.id, u.email::text AS email, u.locale FROM announcements a CROSS JOIN users u
				WHERE a.id = $1 AND u.created_at <= a.from_at AND `+byMail+`
				  AND NOT EXISTS (SELECT 1 FROM announcement_people p WHERE p.announcement_id = a.id AND p.user_id = u.id AND p.mail <> '')
				ORDER BY u.id LIMIT $2),
			taken AS (INSERT INTO announcement_people (announcement_id, user_id, mail) SELECT $1, id, 'taken' FROM next
				ON CONFLICT (announcement_id, user_id) DO UPDATE SET mail = 'taken')
			SELECT a.id, n.id, n.email, n.locale, a.kind, coalesce(a.title ->> n.locale, a.title ->> 'en'), coalesce(a.text ->> n.locale, a.text ->> 'en'), a.effective_at
			FROM next n JOIN announcements a ON a.id = $1`, id, limit)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (m operator.AnnouncementMail, err error) {
			var effective *time.Time
			err = r.Scan(&m.ID, &m.UserID, &m.Email, &m.Locale, &m.Kind, &m.Title, &m.Text, &effective)
			if effective != nil {
				m.Effective = *effective
			}
			return m, err
		}); err != nil || len(out) > 0 {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE announcements SET mailed_at = $2 WHERE id = $1", id, now)
		return err
	})
	return out, err
}

// MailResult stores how a mail went.
func (s *Store) MailResult(ctx context.Context, id, userID uuid.UUID, result string) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE announcement_people SET mail = $3 WHERE announcement_id = $1 AND user_id = $2", id, userID, result)
		return err
	})
}
