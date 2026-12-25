package application

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAutonomySettings(t *testing.T) {
	if err := DefaultSettings.Validate(); err != nil {
		t.Fatalf("DefaultSettings invalid: %v", err)
	}
	// Nothing is queued before the user turns automation on (ADR 0028).
	if DefaultSettings.AutoQueue() {
		t.Fatalf("DefaultSettings.AutoQueue() = true, want false")
	}

	suggest := Settings{Level: LevelSuggest, MinScore: 50, DailyLimit: 10}
	if err := suggest.Validate(); err != nil {
		t.Fatalf("suggest settings invalid: %v", err)
	}
	if suggest.AutoQueue() {
		t.Fatalf("suggest.AutoQueue() = true, want false")
	}

	bad := []Settings{
		{Level: "unknown", MinScore: 80, DailyLimit: 5},
		{Level: LevelAutonomous, MinScore: -1, DailyLimit: 5},
		{Level: LevelAutonomous, MinScore: 101, DailyLimit: 5},
		{Level: LevelAutonomous, MinScore: 80, DailyLimit: -1},
		{Level: LevelAutonomous, MinScore: 80, DailyLimit: 501},
		{Level: LevelAutonomous, MinScore: 80, DailyLimit: 5, RunnerChoice: "invalid"},
	}
	for _, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("validate(%+v) = nil, want error", b)
		}
	}

	for _, c := range []RunnerChoice{RunnerServer, RunnerHomeRunner, RunnerExtension} {
		s := Settings{Level: LevelApprove, MinScore: 80, DailyLimit: 5, RunnerChoice: c}
		if err := s.Validate(); err != nil {
			t.Errorf("validate(%+v) = %v, want nil", s, err)
		}
	}

	plain, hash, err := NewHomeRunnerToken()
	if err != nil || plain == "" || len(hash) != 32 {
		t.Fatalf("NewHomeRunnerToken() = (%q, %v, %v)", plain, hash, err)
	}
	if !slices.Equal(HashHomeRunnerToken(plain), hash) {
		t.Fatalf("HashHomeRunnerToken mismatch")
	}
}

func TestGreenRule(t *testing.T) {
	now := time.Now()
	validID := uuid.New().String()

	greenInput := func() RuleInput {
		return RuleInput{
			Settings: Settings{
				Level:      LevelAutonomous,
				MinScore:   80,
				DailyLimit: 5,
			},
			Score:   85,
			Matched: true,
			Candidate: Candidate{
				Excluded: false,
			},
			Filled: []SubmitField{
				{Kind: "text", Source: "profile.first_name"},
				{Kind: "textarea", Source: "textblock#" + validID},
				{Kind: "richtext", Source: "answer#" + validID},
				{Kind: "textarea", Source: "input"},
			},
			OpenFields:     0,
			FormErrors:     0,
			Submits:        2,
			Adapter:        "greenhouse",
			AdapterSubmits: 10,
			AdapterFailed:  1,
		}
	}

	t.Run("all green", func(t *testing.T) {
		in := greenInput()
		reasons := Rule(in, now)
		if len(reasons) > 0 {
			t.Fatalf("Rule() = %v, want empty (green)", reasons)
		}
	})

	t.Run("level not autonomous", func(t *testing.T) {
		in := greenInput()
		in.Settings.Level = LevelApprove
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonLevel) {
			t.Fatalf("Rule() = %v, missing ReasonLevel", reasons)
		}
	})

	t.Run("score below threshold", func(t *testing.T) {
		in := greenInput()
		in.Score = 75
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonScore) {
			t.Fatalf("Rule() = %v, missing ReasonScore", reasons)
		}
	})

	t.Run("not matched", func(t *testing.T) {
		in := greenInput()
		in.Matched = false
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonScore) {
			t.Fatalf("Rule() = %v, missing ReasonScore", reasons)
		}
	})

	t.Run("guard excluded", func(t *testing.T) {
		in := greenInput()
		in.Candidate.Excluded = true
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonExcluded) {
			t.Fatalf("Rule() = %v, missing ReasonExcluded", reasons)
		}
	})

	t.Run("guard duplicate", func(t *testing.T) {
		in := greenInput()
		in.Candidate.SameJob = []State{Submitted}
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonDuplicate) {
			t.Fatalf("Rule() = %v, missing ReasonDuplicate", reasons)
		}
	})

	t.Run("guard company limit", func(t *testing.T) {
		in := greenInput()
		in.Candidate.CompanyApplied = []time.Time{now.Add(-2 * time.Hour), now.Add(-3 * time.Hour)}
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonCompanyLimit) {
			t.Fatalf("Rule() = %v, missing ReasonCompanyLimit", reasons)
		}
	})

	t.Run("invalid provenance", func(t *testing.T) {
		in := greenInput()
		in.Filled = append(in.Filled, SubmitField{Kind: "text", Source: "untrusted_guess"})
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonProvenance) {
			t.Fatalf("Rule() = %v, missing ReasonProvenance", reasons)
		}
	})

	t.Run("free text without approved user source", func(t *testing.T) {
		in := greenInput()
		in.Filled = append(in.Filled, SubmitField{Kind: "textarea", Source: "profile.summary"})
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonFreeText) {
			t.Fatalf("Rule() = %v, missing ReasonFreeText", reasons)
		}
	})

	t.Run("open required fields", func(t *testing.T) {
		in := greenInput()
		in.OpenFields = 1
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonOpenQuestion) {
			t.Fatalf("Rule() = %v, missing ReasonOpenQuestion", reasons)
		}
	})

	t.Run("form errors", func(t *testing.T) {
		in := greenInput()
		in.FormErrors = 2
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonFormErrors) {
			t.Fatalf("Rule() = %v, missing ReasonFormErrors", reasons)
		}
	})

	t.Run("quota used up", func(t *testing.T) {
		in := greenInput()
		in.Submits = 5
		reasons := Rule(in, now)
		if !slices.Contains(reasons, ReasonQuota) {
			t.Fatalf("Rule() = %v, missing ReasonQuota", reasons)
		}
	})

	t.Run("submits through the application system keep failing", func(t *testing.T) {
		for _, c := range []struct {
			submits, failed int
			trouble         bool
		}{{0, 0, false}, {2, 2, false}, {3, 3, true}, {5, 3, true}, {6, 3, false}, {40, 5, false}} {
			in := greenInput()
			in.AdapterSubmits, in.AdapterFailed = c.submits, c.failed
			if got := slices.Contains(Rule(in, now), ReasonTrouble); got != c.trouble {
				t.Errorf("%d of %d failed: trouble %v, want %v", c.failed, c.submits, got, c.trouble)
			}
		}
	})

	t.Run("a value the server found counts only when it is stored for the application", func(t *testing.T) {
		in := greenInput()
		in.Filled = append(in.Filled, SubmitField{Kind: "textarea", Source: ResolvedSource + validID})
		if !slices.Contains(Rule(in, now), ReasonProvenance) {
			t.Fatal("an unknown resolution passed")
		}
		in.Resolved = map[string]bool{validID: true}
		if reasons := Rule(in, now); len(reasons) > 0 {
			t.Fatalf("Rule() = %v, want green", reasons)
		}
	})

	// Starting the application was the user's yes: fit, quota and an autopilot that is off do not matter. What the
	// form shows still does.
	t.Run("a job the user chose", func(t *testing.T) {
		in := greenInput()
		in.Wanted, in.Matched, in.Score, in.Submits, in.Settings.Level = true, false, 0, 99, LevelSuggest
		if reasons := Rule(in, now); len(reasons) > 0 {
			t.Fatalf("Rule() = %v, want green", reasons)
		}
		in.OpenFields = 1
		if !slices.Contains(Rule(in, now), ReasonOpenQuestion) {
			t.Fatal("an open field passed")
		}
		in.Settings.Level = LevelApprove
		if !slices.Contains(Rule(in, now), ReasonLevel) {
			t.Fatal("a user who checks every application was not asked")
		}
	})
}

func TestRuleAsksForForeignOrigins(t *testing.T) {
	now := time.Now()
	in := RuleInput{FormOrigins: []string{"https://b.example.org"}}
	if slices.Contains(Rule(in, now), ReasonOrigin) {
		t.Fatal("vetted origins alone must not ask")
	}
	in.ForeignOrigins = []string{"https://partner.example.net"}
	if !slices.Contains(Rule(in, now), ReasonOrigin) {
		t.Fatal("a foreign origin must ask")
	}
}

// The first applications wait for a look, also those the user chose; then sending goes on alone.
func TestRuleWaitsForTheFirstLooks(t *testing.T) {
	in := RuleInput{Settings: Settings{Level: LevelAutonomous, FirstLook: 2}, Wanted: true}
	if !slices.Contains(Rule(in, time.Now()), ReasonFirstLook) {
		t.Fatal("one of the first applications goes out unseen")
	}
	in.Settings.FirstLook = 0
	if got := Rule(in, time.Now()); len(got) > 0 {
		t.Fatalf("after the last look: %v", got)
	}
}
