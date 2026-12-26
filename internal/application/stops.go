package application

import (
	"strings"
	"time"
)

// Stop says why an application stopped before it was sent, in the terms the pages and the retry rule need. The
// runner and the server write reasons as free text; StopOf is the only place that reads them.
type Stop string

// Stops.
const (
	StopNone      Stop = ""
	StopAnswers   Stop = "answers"   // form questions wait for the user
	StopApproval  Stop = "approval"  // filled in; the user checks it before it goes out
	StopCheck     Stop = "check"     // a CAPTCHA, a code or a link from a mail waits for the user
	StopAccount   Stop = "account"   // the site wants an account the user has not allowed, or did not take the one there is
	StopUser      Stop = "user"      // the user stopped it
	StopTechnical Stop = "technical" // browser, network or runner trouble: tried again on its own
	StopForm      Stop = "form"      // the form could not be filled in or did not move on
	StopRefused   Stop = "refused"   // the form did not take the application, or the click showed no effect
	StopExternal  Stop = "external"  // nothing getafjob can fill in: a portal, an e-mail address, no form
	StopDevice    Stop = "device"    // the system takes it only from the user's own computer, and none is there
	StopGuard     Stop = "guard"     // not sent on purpose: excluded, duplicate, company limit, stopped account
)

// StopOf reads the reason of a park or failure.
func StopOf(reason string) Stop {
	r := strings.ToLower(strings.TrimSpace(reason))
	has := func(prefixes ...string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(r, p) {
				return true
			}
		}
		return false
	}
	switch {
	case r == "":
		return StopNone
	case has("parked by user"):
		return StopUser
	case has("waiting for your answers"):
		return StopAnswers
	case has("waiting for your approval"):
		return StopApproval
	case has("check:", "handoff window closed", "captcha", "verification"):
		return StopCheck
	case has("account:", "sign-in"):
		return StopAccount
	case r == strings.ToLower(ErrExcluded.Error()), r == strings.ToLower(ErrDuplicate.Error()),
		r == strings.ToLower(ErrCompanyWindow.Error()), r == strings.ToLower(ErrClosed.Error()),
		r == strings.ToLower(ErrStopped.Error()):
		return StopGuard
	case has("device:"):
		return StopDevice
	case has("external:", "no application form", "open the posting: not a web address"):
		return StopExternal
	case has("the form rejected the submit", "submit had no effect"):
		return StopRefused
	case has("runner lost", "maintenance", "browser:", "documents:", "open the posting:", "run:", "run data:"):
		return StopTechnical
	default:
		return StopForm
	}
}

// NeedsYou reports stops that end with something the user does: an answer, a check, a look before sending.
func (s Stop) NeedsYou() bool {
	return s == StopAnswers || s == StopApproval || s == StopCheck || s == StopAccount
}

// Unfinished reports stops after which getafjob could not complete the application: the user may apply by hand.
func (s Stop) Unfinished() bool { return s == StopTechnical || s == StopForm || s == StopRefused }

// Technical stops are tried again after these waits; a form that did not move on gets one more try, because pages
// that load slowly look the same. After the last try the application stays with the user.
var (
	technicalRetries = []time.Duration{5 * time.Minute, time.Hour, 6 * time.Hour}
	formRetries      = []time.Duration{30 * time.Minute}
)

// retryAt returns when an application that stopped for s after retries automatic tries is tried again, nil for never.
func retryAt(s Stop, retries int, now time.Time) *time.Time {
	var waits []time.Duration
	switch s {
	case StopTechnical:
		waits = technicalRetries
	case StopForm:
		waits = formRetries
	default:
		return nil
	}
	if retries < 0 || retries >= len(waits) {
		return nil
	}
	at := now.Add(waits[retries])
	return &at
}
