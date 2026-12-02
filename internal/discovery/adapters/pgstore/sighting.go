package pgstore

import (
	"context"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore/q"
)

var _ discovery.CoverageStore = (*Store)(nil)

// maxReportURL bounds a stored link; longer ones are cut (tracking parameters).
const maxReportURL = 2000

// RecordSighting stores one job found elsewhere (#674).
func (s *Store) RecordSighting(ctx context.Context, r discovery.Sighting) error {
	var job *int64
	if r.JobID > 0 {
		job = &r.JobID
	}
	u := r.URL
	if len(u) > maxReportURL {
		u = u[:maxReportURL]
	}
	h := r.Host
	if len(h) > 255 {
		h = h[:255]
	}
	return s.system(ctx, func(qs *q.Queries) error {
		return qs.InsertCoverageReport(ctx, q.InsertCoverageReportParams{Url: u, Host: h, Channel: string(r.Channel),
			Outcome: string(r.Outcome), JobID: job, ReportedAt: r.At})
	})
}

// Coverage counts the reports since since, with up to hosts missed hosts per channel.
func (s *Store) Coverage(ctx context.Context, since time.Time, hosts int) (c discovery.Coverage, err error) {
	byChannel := map[discovery.Channel]*discovery.ChannelCoverage{}
	for _, ch := range discovery.Channels {
		byChannel[ch] = &discovery.ChannelCoverage{Channel: ch}
	}
	err = s.system(ctx, func(qs *q.Queries) error {
		counts, err := qs.CoverageCounts(ctx, since)
		if err != nil {
			return err
		}
		for _, r := range counts {
			n := int(r.N)
			c.Reports += n
			switch discovery.Outcome(r.Outcome) {
			case discovery.OutcomeKnown:
				c.Known += n
			case discovery.OutcomeHidden:
				c.Hidden += n
			case discovery.OutcomeNew:
				c.New += n
			case discovery.OutcomeUnreadable:
				c.Unreadable += n
			}
			ch, ok := byChannel[discovery.Channel(r.Channel)]
			if !ok {
				continue
			}
			ch.Reports += n
			if o := discovery.Outcome(r.Outcome); o == discovery.OutcomeNew || o == discovery.OutcomeUnreadable {
				ch.Missed += n
			}
		}
		missed, err := qs.CoverageMissedHosts(ctx, since)
		if err != nil {
			return err
		}
		for _, r := range missed {
			if ch, ok := byChannel[discovery.Channel(r.Channel)]; ok && len(ch.MissedHosts) < hosts {
				ch.MissedHosts = append(ch.MissedHosts, r.Host)
			}
		}
		return nil
	})
	for _, ch := range discovery.Channels {
		if byChannel[ch].Reports > 0 {
			c.Channels = append(c.Channels, *byChannel[ch])
		}
	}
	return c, err
}
