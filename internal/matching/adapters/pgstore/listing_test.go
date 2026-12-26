package pgstore_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// Every filter finds its jobs, the views are counted with the filter, and the facets say what another choice brings.
func TestListFilters(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, now := t.Context(), time.Now()
	u := user(t, pool, "filters@example.com")
	st := pgstore.New(pool)
	ls := matching.NewListings(st)
	jobs := []struct {
		company, location, workplace, currency string
		salary                                 int
		decision                               matching.Decision
		level, have, missing                   string
	}{
		{"Alpha", "Berlin", "hybrid", "EUR", 90000, matching.Match, "senior", "Go, Kubernetes", ""},
		{"Beta", "Potsdam, Germany", "onsite", "EUR", 0, matching.Match, "junior", "Go", "Java"},
		{"Gamma", "München", "remote", "USD", 95000, matching.Match, "senior", "", "Java"},
		{"Delta", "Wien", "remote", "EUR", 70000, matching.Maybe, "", "Go", ""},
		{"Epsilon", "Hessen", "onsite", "EUR", 0, matching.Skip, "", "", ""},
		{"Zeta", "Berlin", "remote", "EUR", 0, matching.Match, "", "Go", ""},
	}
	ids := map[int64]string{}
	var results []matching.Result
	for i, j := range jobs {
		var id int64
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, workplace, url, content_hash, first_seen, last_seen, salary_max, salary_currency)
				VALUES ($1, $1, 'test', $1, $1, 'Engineer', $2, $3, 'https://example.org', 'h', $4, $4, nullif($5, 0), $6) RETURNING id`,
				j.company, j.location, j.workplace, now, j.salary, j.currency).Scan(&id)
		}); err != nil {
			t.Fatal(err)
		}
		r := matching.Result{JobID: id, Score: 90 - i, Decision: j.decision, Reasons: []matching.Reason{{Code: "skills.fit", Params: map[string]string{"have": j.have, "missing": j.missing}}}}
		if j.level != "" {
			r.Reasons = append(r.Reasons, matching.Reason{Code: "level.fit", Params: map[string]string{"job": j.level, "user": "senior"}})
		}
		ids[id], results = j.company, append(results, r)
	}
	if err := st.SaveMatches(ctx, u, results, now); err != nil {
		t.Fatal(err)
	}
	if err := db.InUserTx(ctx, pool, u, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO applications (user_id, job_id, state, created_at, updated_at) SELECT $1, id, 'skipped', now(), now() FROM jobs WHERE company = 'Zeta'`, u)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	fits := []matching.Decision{matching.Match}
	for name, c := range map[string]struct {
		f    matching.Filter
		want string
	}{
		"fits":                {matching.Filter{Decisions: fits}, "Alpha Beta Gamma"},
		"all":                 {matching.Filter{}, "Alpha Beta Gamma Delta Epsilon"},
		"left out":            {matching.Filter{LeftOut: true}, "Zeta"},
		"workplaces":          {matching.Filter{Workplaces: []string{"remote", "hybrid"}}, "Alpha Gamma Delta"},
		"city only":           {matching.Filter{Location: "Berlin"}, "Alpha"},
		"around a city":       {matching.Filter{Location: "Berlin", Km: 50}, "Alpha Beta"},
		"city by other name":  {matching.Filter{Location: "Munich"}, "Gamma"},
		"country":             {matching.Filter{Location: "Österreich"}, "Delta"},
		"no part of a word":   {matching.Filter{Location: "Essen"}, ""},
		"with salary":         {matching.Filter{WithSalary: true}, "Alpha Gamma Delta"},
		"least salary":        {matching.Filter{MinSalary: 80000}, "Alpha Gamma"},
		"level":               {matching.Filter{Levels: []string{"senior"}}, "Alpha Gamma"},
		"technology":          {matching.Filter{Techs: []string{"Java", "Kubernetes"}}, "Alpha Beta Gamma"},
		"company":             {matching.Filter{Company: "amm"}, "Gamma"},
		"company is no LIKE":  {matching.Filter{Company: "%"}, ""},
		"highest salary":      {matching.Filter{Sort: "salary"}, "Alpha Gamma Delta Beta Epsilon"},
		"company Z is hidden": {matching.Filter{Sort: "company"}, "Alpha Beta Delta Epsilon Gamma"},
	} {
		l, err := ls.List(ctx, u, c.f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var got []string
		for _, it := range l.Items {
			got = append(got, ids[it.JobID])
		}
		if s := strings.Join(got, " "); s != c.want || l.Total != len(got) {
			t.Errorf("%s = %q (%d), want %q", name, s, l.Total, c.want)
		}
	}
	l, err := ls.List(ctx, u, matching.Filter{Decisions: fits, Workplaces: []string{"remote"}, Page: 9})
	if err != nil || len(l.Items) != 0 || l.Total != 1 || l.Counts[matching.Maybe] != 1 || l.LeftOut != 1 || l.All() != 2 {
		t.Errorf("an empty page keeps the counts: %+v, %v", l, err)
	}
	n, err := ls.Facets(ctx, u, matching.Filter{Decisions: fits, Workplaces: []string{"remote"}})
	if err != nil || n.N(matching.FacetWorkplace, "hybrid") != 1 || n.N(matching.FacetWorkplace, "remote") != 1 || n.N(matching.FacetTech, "Java") != 1 || n.N(matching.FacetTech, "Go") != 0 ||
		n.N(matching.FacetLevel, "senior") != 1 || n.N(matching.FacetSalary, "1") != 1 || n.N(matching.FacetAge, "7") != 1 || n.N(matching.FacetCompany, "Gamma") != 1 {
		t.Errorf("facets: %+v, %v", n, err)
	}
	if m, err := ls.Market(ctx); err != nil || m != (matching.Market{Jobs: 6, Companies: 6, New: 6}) {
		t.Errorf("market: %+v, %v", m, err)
	}
}

// How long the lists take with 20,000 rated jobs of realistic size; to look at when a query changes (GETAFJOB_SIZE=1).
func TestListAtSize(t *testing.T) {
	if os.Getenv("GETAFJOB_SIZE") == "" {
		t.Skip("set GETAFJOB_SIZE")
	}
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	u := user(t, pool, "size@example.com")
	reasons, _ := json.Marshal([]matching.Reason{{Code: "title.synonym", Points: 30, Max: 40, Params: map[string]string{"term": "Backend Engineer"}}, {Code: "similarity.high", Points: 20, Max: 25},
		{Code: "skills.fit", Points: 18, Params: map[string]string{"have": "Go, Kubernetes, PostgreSQL, Docker", "missing": "Java, Kafka, Terraform"}},
		{Code: "level.fit", Points: 10, Params: map[string]string{"job": "senior", "user": "senior"}}, {Code: "location.near", Points: 15, Params: map[string]string{"city": "Berlin", "place": "Potsdam", "km": "27"}},
		{Code: "language.fit", Points: 5, Params: map[string]string{"lang": "en"}}, {Code: "recency.recent", Points: 3, Params: map[string]string{"days": "8"}}})
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, workplace, url, description, content_hash, first_seen, last_seen, posted, salary_max)
			SELECT 'f' || i, 'f' || i, (ARRAY['greenhouse:a', 'lever:b', 'personio:c', 'stepstone'])[1 + i % 4], i::text, 'Company ' || i % 5120, 'Engineer ' || i, (ARRAY['Berlin', 'Potsdam', 'München', 'Remote (Germany)', 'Town ' || i % 3000])[1 + i % 5],
			  (ARRAY['remote', 'hybrid', 'onsite', ''])[1 + i % 4], 'https://jobs.example.org/' || i, (SELECT string_agg(md5((i * 1000 + k)::text) || ' kubernetes asap', ' ') || CASE WHEN i % 50 = 0 THEN ' SAP' ELSE '' END FROM generate_series(1, 100) k), 'h',
			  now() - make_interval(hours => i % 2000), now(), (now() - make_interval(hours => i % 2000))::date, CASE WHEN i % 3 = 0 THEN 60000 + i END
			FROM generate_series(1, 20000) i`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at)
			SELECT $1, id, id % 100, CASE WHEN id % 100 > 98 THEN 'match' WHEN id % 100 > 90 THEN 'maybe' ELSE 'skip' END, $2, 1, now() FROM jobs`, u, reasons); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO user_blocklist (user_id, kind, pattern) VALUES ($1, 'company', 'Company 77'), ($1, 'keyword', 'SAP')`, u)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, dbtest.Owner(t, pool))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	if _, err := owner.Exec(ctx, `VACUUM ANALYZE jobs, matches`); err != nil {
		t.Fatal(err)
	}
	ls := matching.NewListings(pgstore.New(pool))
	fits := []matching.Decision{matching.Match}
	measure := func(name string, fn func() error) {
		var took []time.Duration
		for range 15 {
			start := time.Now()
			if err := fn(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			took = append(took, time.Since(start))
		}
		slices.Sort(took)
		t.Logf("%-24s p50 %v p95 %v", name, took[7].Round(time.Millisecond), took[13].Round(time.Millisecond))
	}
	for name, f := range map[string]matching.Filter{"fits": {Decisions: fits}, "all": {}, "all newest": {Sort: "newest", Page: 300}, "query, in every posting": {Query: "kubernetes"}, "query": {Query: "sap"}, "place": {Location: "Berlin", Km: 50},
		"tech and level": {Techs: []string{"Go"}, Levels: []string{"senior"}}, "how": {How: []string{matching.HowAuto}}} {
		measure(name, func() error { _, err := ls.List(ctx, u, f); return err })
	}
	measure("facets fits", func() error { _, err := ls.Facets(ctx, u, matching.Filter{Decisions: fits}); return err })
	measure("facets all", func() error { _, err := ls.Facets(ctx, u, matching.Filter{}); return err })
	measure("market", func() error { _, err := pgstore.New(pool).Market(ctx); return err })
}
