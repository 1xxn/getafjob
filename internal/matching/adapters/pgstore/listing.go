package pgstore

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// The list is put together here instead of in db/queries: it has so many optional filters that one fixed query would
// check all of them for every job. Only the conditions a filter asks for are in the statement; values are always
// parameters, never text.

// Expressions on the tables of from().
const (
	// A job appeared on its posting date when that is older than the day it was found, else when it was found
	// (matching.Item.Appeared).
	appearedSQL = `CASE WHEN j.posted < (j.first_seen AT TIME ZONE 'UTC')::date THEN j.posted::timestamp AT TIME ZONE 'UTC' ELSE j.first_seen END`
	// The salary about in EUR, so that amounts in other currencies can be put in order. Rough on purpose.
	salarySQL = `(coalesce(j.salary_max, j.salary_min, 0) * CASE j.salary_currency WHEN 'USD' THEN 0.87 WHEN 'GBP' THEN 1.15 WHEN 'CHF' THEN 1.05 ELSE 1 END)`
	levelSQL  = `coalesce(jsonb_path_query_first(m.reasons, '$[*].params.job') #>> '{}', '')`
	// The technologies of the posting that its rating names, the user's own and the missing ones.
	techSQL = `(SELECT string_to_array(concat_ws(', ', nullif(x ->> 'have', ''), nullif(x ->> 'missing', '')), ', ')
		FROM jsonb_path_query_first(m.reasons, '$[*].params ? (exists(@.have))') x)`
	// The host of the page an application starts from, its name without what is before the first and the second dot. No
	// pattern matching: that alone would take longer than the rest of the list.
	hostSQL = `(SELECT ARRAY[h, substr(h, strpos(h, '.') + 1), substr(h, strpos(h, '.') + 1 + strpos(substr(h, strpos(h, '.') + 1), '.'))] FROM (
		SELECT rtrim(split_part(substr(u, strpos(u, '@') + 1), ':', 1), '.') AS h FROM (
		SELECT split_part(split_part(translate(lower(coalesce(nullif(trim(j.apply_url), ''), j.url)), '?#', '//'), '//', 2), '/', 1) AS u OFFSET 0) y OFFSET 0) x)`
)

// statement collects the parameters of a query.
type statement struct{ args []any }

func (s *statement) arg(v any) string {
	s.args = append(s.args, v)
	return "$" + strconv.Itoa(len(s.args))
}

// under is true when hosts has one of the domains: the host itself or what it is below.
func (s *statement) under(domains []string) string { return "hosts && " + s.arg(domains) + "::text[]" }

// how is the way an application goes out (matching.HowAuto and the others).
func (s *statement) how(browser []matching.Origin) string {
	var keys, hosts []string
	for _, b := range browser {
		keys, hosts = append(keys, b.Key), append(hosts, b.Hosts...)
	}
	sql := "(SELECT CASE WHEN j.apply_url ILIKE 'mailto:%' OR " + s.under(applymode.Portals()) + " THEN 'hand'"
	if len(keys) > 0 {
		sql += " WHEN split_part(j.source, ':', 1) = ANY (" + s.arg(keys) + "::text[]) OR " + s.under(hosts) + " THEN 'browser'"
	}
	return sql + " ELSE 'auto' END FROM (SELECT " + hostSQL + " AS hosts OFFSET 0) h)"
}

// found returns, as an array the database reads again, the jobs, closed ones too, whose search index has the words. It is asked on its own and through the index: the planner
// takes reading every posting for as cheap as reading its title, which is off by a factor of twenty.
func found(ctx context.Context, tx pgx.Tx, query string, args ...any) (ids string, err error) {
	if _, err = tx.Exec(ctx, "SELECT set_config('enable_seqscan', 'off', true), set_config('enable_indexscan', 'off', true)"); err != nil {
		return "", err
	}
	if err = tx.QueryRow(ctx, "SELECT coalesce(array_agg(id), '{}')::text FROM jobs WHERE search @@ "+query, args...).Scan(&ids); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, "SELECT set_config('enable_seqscan', 'on', true), set_config('enable_indexscan', 'on', true)")
	return ids, err
}

const (
	searchSQL = `(websearch_to_tsquery('simple', $1) || websearch_to_tsquery('english', $1) || websearch_to_tsquery('german', $1))`
	// The index finds the postings a word can be in; word_starts reads those, by the rule of GetMatch.
	wordSQL = `(to_tsquery('simple', $1) || plainto_tsquery('english', $2) || plainto_tsquery('german', $2)) AND word_starts(description, $2)`
)

// ahead is what a list needs to know before it is put together: the hits of the search, and what the user excludes.
type ahead struct {
	hits      string
	companies []string
	words     []string
	mentions  []string // jobs with one of the words in their text
}

func readAhead(ctx context.Context, tx pgx.Tx, userID uuid.UUID, f matching.Filter) (a ahead, err error) {
	if f.Query != "" {
		if a.hits, err = found(ctx, tx, searchSQL, f.Query); err != nil {
			return a, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT coalesce(array_agg(pattern) FILTER (WHERE kind = 'company'), '{}'), coalesce(array_agg(pattern) FILTER (WHERE kind = 'keyword'), '{}')
		FROM user_blocklist WHERE user_id = $1`, userID).Scan(&a.companies, &a.words); err != nil {
		return a, err
	}
	for _, w := range a.words {
		var parts []string
		for _, p := range strings.FieldsFunc(strings.ToLower(w), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if len(p) > 1 {
				p += ":*"
			}
			parts = append(parts, p)
		}
		if len(parts) == 0 {
			continue
		}
		ids, err := found(ctx, tx, wordSQL, strings.Join(parts, " & "), w)
		if err != nil {
			return a, err
		}
		a.mentions = append(a.mentions, ids)
	}
	return a, nil
}

// blocked is true for the companies and words the user excludes.
func (s *statement) blocked(a ahead) string {
	or := []string{"false"}
	for _, c := range a.companies {
		or = append(or, "j.company ILIKE '%' || like_literal("+s.arg(c)+") || '%'")
	}
	for _, w := range a.words {
		n := s.arg(w)
		or = append(or, "j.company ILIKE '%' || like_literal("+n+") || '%'", "j.title ILIKE '%' || like_literal("+n+") || '%'")
	}
	for _, m := range a.mentions {
		or = append(or, "j.id IN (SELECT unnest("+s.arg(m)+"::text::bigint[]))")
	}
	return "(" + strings.Join(or, " OR ") + ")"
}

const from = ` FROM matches m JOIN jobs j ON j.id = m.job_id LEFT JOIN applications a ON a.user_id = m.user_id AND a.job_id = m.job_id`

// always are the conditions that no facet stands for.
func (s *statement) always(userID uuid.UUID, f matching.Filter, a ahead) []string {
	and := []string{"m.user_id = " + s.arg(userID), "j.status = 'open'"}
	if f.ItemsOnly && !f.LeftOut && len(f.Decisions) > 0 {
		and = append(and, "m.decision = ANY ("+s.arg(f.Decisions)+"::text[])")
	}
	if f.Source != "" {
		and = append(and, "j.source = "+s.arg(f.Source))
	}
	if f.SavedOnly {
		and = append(and, "a.state = 'matched'")
	}
	if f.AfterJob > 0 {
		and = append(and, "j.id > "+s.arg(f.AfterJob))
	}
	if f.MinScore > 0 {
		and = append(and, "m.score >= "+s.arg(f.MinScore))
	}
	if !f.SeenAfter.IsZero() {
		and = append(and, "j.first_seen > "+s.arg(f.SeenAfter))
	}
	if !f.SeenBefore.IsZero() {
		and = append(and, "j.first_seen <= "+s.arg(f.SeenBefore))
	}
	if list, ok := f.Locations(); ok {
		and = append(and, "j.location = ANY ("+s.arg(list)+"::text[])")
	}
	if f.Query != "" {
		and = append(and, "j.id IN (SELECT unnest("+s.arg(a.hits)+"::text::bigint[]))")
	}
	return and
}

// picks are the conditions of the filters with counts, by facet.
func (s *statement) picks(f matching.Filter) map[matching.Facet]string {
	out := map[matching.Facet]string{}
	if len(f.Workplaces) > 0 {
		out[matching.FacetWorkplace] = "j.workplace = ANY (" + s.arg(f.Workplaces) + "::text[])"
	}
	if f.WithSalary || f.MinSalary > 0 {
		out[matching.FacetSalary] = salarySQL + " >= " + s.arg(max(f.MinSalary, 1))
	}
	if f.FreshnessDays > 0 {
		out[matching.FacetAge] = appearedSQL + " >= now() - make_interval(days => " + s.arg(f.FreshnessDays) + ")"
	}
	if len(f.Levels) > 0 {
		out[matching.FacetLevel] = levelSQL + " = ANY (" + s.arg(f.Levels) + "::text[])"
	}
	if len(f.Techs) > 0 {
		out[matching.FacetTech] = "coalesce(" + techSQL + " && " + s.arg(f.Techs) + "::text[], false)"
	}
	if f.Company != "" {
		out[matching.FacetCompany] = "j.company ILIKE '%' || like_literal(" + s.arg(f.Company) + ") || '%'"
	}
	if len(f.How) > 0 {
		out[matching.FacetHow] = s.how(f.Browser) + " = ANY (" + s.arg(f.How) + "::text[])"
	}
	return out
}

// view is the condition for what the user looks at, on the columns decision and left_out.
func (s *statement) view(f matching.Filter) string {
	if f.LeftOut {
		return "left_out"
	}
	if len(f.Decisions) == 0 {
		return "NOT left_out"
	}
	return "NOT left_out AND decision = ANY (" + s.arg(f.Decisions) + "::text[])"
}

// orders are the ways to sort: the best fit and then the newest job decide between equals.
var orders = map[string]struct{ key, by string }{
	"newest":  {appearedSQL, "sort DESC NULLS LAST, "},
	"salary":  {"nullif(" + salarySQL + ", 0)", "sort DESC NULLS LAST, "},
	"company": {"lower(j.company)", "sort, "},
}

// ListMatches returns one page of the user's open jobs with the hits in every view.
func (s *Store) ListMatches(ctx context.Context, userID uuid.UUID, f matching.Filter, offset, limit int) (out matching.List, err error) {
	out.Counts = map[matching.Decision]int{}
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		a, err := readAhead(ctx, tx, userID, f)
		if err != nil {
			return err
		}
		st := &statement{}
		and := st.always(userID, f, a)
		for _, c := range st.picks(f) {
			and = append(and, c)
		}
		blocked, order := st.blocked(a), orders[f.Sort]
		if order.key == "" {
			order.key = "NULL::integer"
		}
		sql := `WITH hit AS MATERIALIZED (SELECT id, score, decision, blocked, skipped, blocked OR skipped AS left_out, sort FROM (
			SELECT j.id, m.score, m.decision, ` + blocked + ` AS blocked, coalesce(a.state = 'skipped', false) AS skipped, ` + order.key + ` AS sort` + from + `
			WHERE ` + strings.Join(and, " AND ") + ` OFFSET 0) x),
		n AS (SELECT count(*) FILTER (WHERE NOT left_out AND decision = 'match') AS fits, count(*) FILTER (WHERE NOT left_out AND decision = 'maybe') AS maybe,
			count(*) FILTER (WHERE NOT left_out AND decision = 'skip') AS poor, count(*) FILTER (WHERE left_out) AS left_out, count(*) FILTER (WHERE ` + st.view(f) + `) AS total FROM hit),
		page AS (SELECT *, row_number() OVER (ORDER BY ` + order.by + `score DESC, id DESC) AS place FROM hit WHERE ` + st.view(f) + `
			ORDER BY place LIMIT ` + st.arg(min(max(limit, 0), 1000)) + ` OFFSET ` + st.arg(max(offset, 0)) + `)
		SELECT n.fits, n.maybe, n.poor, n.left_out, n.total, p.id, coalesce(j.title, ''), coalesce(j.company, ''), coalesce(j.location, ''), coalesce(j.workplace, ''), j.posted,
			coalesce(j.first_seen, now()), coalesce(j.salary_min, 0), coalesce(j.salary_max, 0), coalesce(j.salary_currency, ''), coalesce(j.source, ''), coalesce(j.url, ''),
			coalesce(j.apply_url, ''), coalesce(p.score, 0), coalesce(p.decision, ''), coalesce(p.blocked, false), coalesce(p.skipped, false), m.reasons
		FROM n LEFT JOIN page p ON true LEFT JOIN jobs j ON j.id = p.id LEFT JOIN matches m ON m.job_id = p.id AND m.user_id = ` + st.arg(userID) + ` ORDER BY p.place`
		rows, err := tx.Query(ctx, sql, st.args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it matching.Item
			var id *int64
			var fits, maybe, poor int
			var posted pgtype.Date
			var reasons []byte
			if err := rows.Scan(&fits, &maybe, &poor, &out.LeftOut, &out.Total, &id, &it.Title, &it.Company, &it.Location, &it.Workplace, &posted, &it.FirstSeen, &it.SalaryMin,
				&it.SalaryMax, &it.SalaryCurrency, &it.Source, &it.URL, &it.ApplyURL, &it.Score, &it.Decision, &it.Blocked, &it.Skipped, &reasons); err != nil {
				return err
			}
			for d, n := range map[matching.Decision]int{matching.Match: fits, matching.Maybe: maybe, matching.Skip: poor} {
				if n > 0 {
					out.Counts[d] = n
				}
			}
			if id == nil {
				continue // an empty page: the row is only there for the counts
			}
			if err := json.Unmarshal(reasons, &it.Reasons); err != nil {
				return fmt.Errorf("reasons of job %d: %w", *id, err)
			}
			it.JobID, it.Posted = *id, date(posted)
			out.Items = append(out.Items, it)
		}
		return rows.Err()
	})
	return out, err
}

// Most values a facet names.
const (
	maxTechs     = 14
	maxCompanies = 60
)

// Facets counts the values of the filters. Each facet leaves its own filter out, so its numbers say what another choice
// would bring.
func (s *Store) Facets(ctx context.Context, userID uuid.UUID, f matching.Filter) (matching.Facets, error) {
	out := matching.Facets{}
	err := db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		a, err := readAhead(ctx, tx, userID, f)
		if err != nil {
			return err
		}
		st := &statement{}
		and, picks := st.always(userID, f, a), st.picks(f)
		facets := []matching.Facet{matching.FacetWorkplace, matching.FacetSalary, matching.FacetAge, matching.FacetLevel, matching.FacetTech, matching.FacetCompany, matching.FacetHow}
		var cols []string
		others := map[matching.Facet]string{}
		for _, y := range facets {
			cond := []string{"true"}
			for _, o := range facets {
				if picks[o] == "" {
					continue
				}
				if o == y {
					cols = append(cols, picks[o]+" AS by_"+string(o))
				} else {
					cond = append(cond, "by_"+string(o))
				}
			}
			others[y] = strings.Join(cond, " AND ")
		}
		cols = append(cols, "j.workplace", salarySQL+" > 0 AS paid", appearedSQL+" AS appeared", "j.company", levelSQL+" AS level", techSQL+" AS techs", st.how(f.Browser)+" AS how",
			"m.decision", st.blocked(a)+" OR coalesce(a.state = 'skipped', false) AS left_out")
		count := func(x matching.Facet, value, in, limit string) string {
			return `(SELECT '` + string(x) + `' AS facet, ` + value + ` AS value, count(*) AS n FROM ` + in + ` WHERE ` + others[x] + ` GROUP BY 2 ORDER BY n DESC, value` + limit + `)`
		}
		sql := `WITH hit AS MATERIALIZED (SELECT * FROM (SELECT ` + strings.Join(cols, ", ") + from + ` WHERE ` + strings.Join(and, " AND ") + `) x WHERE ` + st.view(f) + `) ` +
			strings.Join([]string{
				count(matching.FacetWorkplace, "workplace", "hit", ""),
				count(matching.FacetSalary, "CASE WHEN paid THEN '1' ELSE '' END", "hit", ""),
				count(matching.FacetAge, "d::text", "hit JOIN unnest("+st.arg(matching.Freshness)+"::integer[]) d ON appeared >= now() - make_interval(days => d)", ""),
				count(matching.FacetLevel, "level", "hit", ""),
				count(matching.FacetTech, "tech", "hit, unnest(techs) tech", " LIMIT "+strconv.Itoa(maxTechs)),
				count(matching.FacetCompany, "company", "hit", " LIMIT "+strconv.Itoa(maxCompanies)),
				count(matching.FacetHow, "how", "hit", ""),
			}, " UNION ALL ")
		rows, err := tx.Query(ctx, sql, st.args...)
		if err != nil {
			return err
		}
		var facet matching.Facet
		var c matching.Count
		_, err = pgx.ForEachRow(rows, []any{&facet, &c.Value, &c.N}, func() error {
			if c.Value != "" {
				out[facet] = append(out[facet], c)
			}
			return nil
		})
		return err
	})
	for _, list := range out {
		slices.SortStableFunc(list, func(a, b matching.Count) int { return b.N - a.N })
	}
	return out, err
}

// Market counts all open jobs, their companies and what came within a day.
func (s *Store) Market(ctx context.Context) (m matching.Market, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*), count(DISTINCT lower(company)), count(*) FILTER (WHERE first_seen >= $1) FROM jobs WHERE status = 'open'`,
		time.Now().Add(-24*time.Hour)).Scan(&m.Jobs, &m.Companies, &m.New)
	return m, err
}

// OpenLocations returns the places of all open jobs, as written.
func (s *Store) OpenLocations(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT location FROM jobs WHERE status = 'open' AND location <> ''`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
