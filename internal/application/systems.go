package application

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// System is an application system many employers share. The server's runs over all users keep its limits, because they
// come from one address; runs on a user's own computer do not count.
type System struct {
	Key      string        `json:"key"` // also the first part of a job's source
	Name     string        `json:"-"`
	Hosts    []string      `json:"-"` // domains of two parts, with everything below them
	Parallel int           `json:"parallel"`
	Gap      time.Duration `json:"gap"`              // between two starts
	Device   DeviceRule    `json:"device,omitempty"` // empty: DeviceAny
	// Extension: the browser extension can fill in its forms (optional_host_permissions of extension/manifest.json).
	Extension bool `json:"extension,omitempty"`
}

// Systems are the systems with limits of their own: the large ones take an application every 30 seconds, others less. Any
// other site takes at most HostParallel at a time.
var Systems = []System{
	{Key: "greenhouse", Name: "Greenhouse", Hosts: []string{"greenhouse.io"}, Parallel: 4, Gap: 30 * time.Second, Extension: true},
	{Key: "lever", Name: "Lever", Hosts: []string{"lever.co"}, Parallel: 4, Gap: 30 * time.Second},
	{Key: "ashby", Name: "Ashby", Hosts: []string{"ashbyhq.com"}, Parallel: 4, Gap: 30 * time.Second, Extension: true},
	{Key: "workday", Name: "Workday", Hosts: []string{"myworkdayjobs.com", "myworkdaysite.com"}, Parallel: 4, Gap: 30 * time.Second},
	{Key: "smartrecruiters", Name: "SmartRecruiters", Hosts: []string{"smartrecruiters.com"}, Parallel: 4, Gap: 30 * time.Second},
	{Key: "successfactors", Name: "SAP SuccessFactors", Hosts: []string{"successfactors.com", "successfactors.eu", "sapsf.com", "sapsf.eu"}, Parallel: 4, Gap: 30 * time.Second},
	{Key: "personio", Name: "Personio", Hosts: []string{"personio.de", "personio.com"}, Parallel: 3, Gap: 45 * time.Second},
	{Key: "workable", Name: "Workable", Hosts: []string{"workable.com"}, Parallel: 3, Gap: 45 * time.Second},
	{Key: "recruitee", Name: "Recruitee", Hosts: []string{"recruitee.com"}, Parallel: 3, Gap: 45 * time.Second},
	{Key: "teamtailor", Name: "Teamtailor", Hosts: []string{"teamtailor.com"}, Parallel: 3, Gap: 45 * time.Second},
	{Key: "icims", Name: "iCIMS", Hosts: []string{"icims.com"}, Parallel: 3, Gap: 45 * time.Second},
	{Key: "softgarden", Name: "softgarden", Hosts: []string{"softgarden.io", "softgarden.de"}, Parallel: 2, Gap: time.Minute},
	{Key: "join", Name: "JOIN", Hosts: []string{"join.com"}, Parallel: 2, Gap: time.Minute},
	{Key: "rexx", Name: "rexx systems", Hosts: []string{"rexx-systems.com"}, Parallel: 2, Gap: time.Minute},
	{Key: "dvinci", Name: "dvinci", Hosts: []string{"dvinci-hr.com"}, Parallel: 2, Gap: time.Minute},
	{Key: "onlyfy", Name: "onlyfy", Hosts: []string{"onlyfy.jobs", "prescreenapp.io", "prescreen.io"}, Parallel: 2, Gap: time.Minute},
	{Key: "umantis", Name: "Umantis", Hosts: []string{"umantis.com"}, Parallel: 2, Gap: time.Minute},
	{Key: "concludis", Name: "concludis", Hosts: []string{"concludis.de", "concludis.com"}, Parallel: 2, Gap: time.Minute},
	{Key: "coveto", Name: "coveto", Hosts: []string{"coveto.de"}, Parallel: 2, Gap: time.Minute},
	{Key: "heyrecruit", Name: "heyrecruit", Hosts: []string{"heyrecruit.de"}, Parallel: 2, Gap: time.Minute},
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

// systemOf returns the system a form lies on, by the domain of its page or the source of the job; the zero System for others.
func systemOf(index map[string]System, form, source string) System {
	if u, err := url.Parse(form); err == nil {
		if parts := strings.Split(strings.ToLower(u.Hostname()), "."); len(parts) >= 2 {
			if s, ok := index[strings.Join(parts[len(parts)-2:], ".")]; ok {
				return s
			}
		}
	}
	key, _, _ := strings.Cut(source, ":")
	return index[strings.ToLower(key)]
}

var embeddedRx = regexp.MustCompile(`[?&]gh_jid=[0-9]+`)

// byExtension reports whether the extension can fill in a form (as the query LeaseCandidate does).
func byExtension(index map[string]System, form, source string) bool {
	return systemOf(index, form, "").Extension || strings.HasPrefix(strings.ToLower(source), "greenhouse:") && embeddedRx.MatchString(form)
}

// SystemName is how a system is written, its key when it is not one of Systems.
func SystemName(key string) string {
	for _, s := range Systems {
		if s.Key == key {
			return s.Name
		}
	}
	return key
}
