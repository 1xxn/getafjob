package views

// liveTrigger reloads the live crawl panel every 2 s while something runs or waits, else every 15 s (#755).
func liveTrigger(active bool) string {
	if active {
		return "every 2s"
	}
	return "every 15s"
}

// crawlJobKey names a job of the crawl queues.
func crawlJobKey(kind string) string {
	switch kind {
	case "crawl":
		return "admin.live.job.crawl"
	case "watch":
		return "admin.live.job.watch"
	case "board_backlog":
		return "admin.live.job.backlog"
	case "ats_tenants":
		return "admin.live.job.tenants"
	case "career_sites":
		return "admin.live.job.sites"
	case "board_discovery":
		return "admin.live.job.discovery"
	default:
		return "admin.live.job.other"
	}
}

// crawlRunKey names the kind of a run.
func crawlRunKey(kind string) string {
	switch kind {
	case "watch":
		return "admin.live.run.watch"
	case "backlog":
		return "admin.live.run.backlog"
	default:
		return "admin.live.run.crawl"
	}
}

// crawlPhaseKey names the phase of a run.
func crawlPhaseKey(phase string) string {
	switch phase {
	case "details":
		return "admin.live.phase.details"
	case "close":
		return "admin.live.phase.close"
	case "done":
		return "admin.live.phase.done"
	default:
		return "admin.live.phase.read"
	}
}
