package application

import "time"

// System is an application system many employers share. The server's runs over all users keep its limits, because they
// come from one address; runs on a user's own computer do not count.
type System struct {
	Key      string        `json:"key"` // also the first part of a job's source
	Hosts    []string      `json:"-"`   // domains of two parts, with everything below them
	Parallel int           `json:"parallel"`
	Gap      time.Duration `json:"gap"` // between two starts
}

// Systems are the systems with limits of their own: the large ones take an application every 30 seconds, others less. Any
// other site takes at most HostParallel at a time.
var Systems = []System{
	{"greenhouse", []string{"greenhouse.io"}, 4, 30 * time.Second},
	{"lever", []string{"lever.co"}, 4, 30 * time.Second},
	{"ashby", []string{"ashbyhq.com"}, 4, 30 * time.Second},
	{"workday", []string{"myworkdayjobs.com", "myworkdaysite.com"}, 4, 30 * time.Second},
	{"smartrecruiters", []string{"smartrecruiters.com"}, 4, 30 * time.Second},
	{"successfactors", []string{"successfactors.com", "successfactors.eu", "sapsf.com", "sapsf.eu"}, 4, 30 * time.Second},
	{"personio", []string{"personio.de", "personio.com"}, 3, 45 * time.Second},
	{"workable", []string{"workable.com"}, 3, 45 * time.Second},
	{"recruitee", []string{"recruitee.com"}, 3, 45 * time.Second},
	{"teamtailor", []string{"teamtailor.com"}, 3, 45 * time.Second},
	{"icims", []string{"icims.com"}, 3, 45 * time.Second},
	{"softgarden", []string{"softgarden.io", "softgarden.de"}, 2, time.Minute},
	{"join", []string{"join.com"}, 2, time.Minute},
	{"rexx", []string{"rexx-systems.com"}, 2, time.Minute},
	{"dvinci", []string{"dvinci-hr.com"}, 2, time.Minute},
	{"onlyfy", []string{"onlyfy.jobs", "prescreenapp.io", "prescreen.io"}, 2, time.Minute},
	{"umantis", []string{"umantis.com"}, 2, time.Minute},
	{"concludis", []string{"concludis.de", "concludis.com"}, 2, time.Minute},
	{"coveto", []string{"coveto.de"}, 2, time.Minute},
	{"heyrecruit", []string{"heyrecruit.de"}, 2, time.Minute},
}

// SystemIndex finds a system by the domain of a form, or by the source of the job when the form lies on the employer's own
// page.
func SystemIndex(list []System) map[string]System {
	out := map[string]System{}
	for _, s := range list {
		out[s.Key] = s
		for _, h := range s.Hosts {
			out[h] = s
		}
	}
	return out
}
