package answers

import "regexp"

// paraphrases are other ways to ask what a rule knows: a pattern of the label and the same question in known words.
// Yes has to mean yes in both.
var paraphrases = func() (out []paraphrase) {
	for _, l := range [][2]string{
		{`^where (do|would) you (prefer|like|want|plan|intend) to (be )?(based|located|live|work from)$`, "Where do you live?"},
		{`^(befindet sich|liegt|ist) (dein|ihr) .{0,20}(haupt)?wohnsitz in ([\p{L} ]+)$`, "Do you live in $4?"},
		{`^is your .{0,20}(primary|main|current) (residence|home|place of residence) in ([\p{L} ]+)$`, "Do you live in $3?"},
		{`\b(agree|consent|willing|okay)\b.{0,60}\b(screening|vog)\b|\b(agree|consent|willing)\b.{0,60}\bverification of (my |your )?(employment )?references\b`, "Do you agree to a background check?"},
		{`\bcitizenship requirements? .*\b(u\.?s\.?|american) |\b(documentation|proof) (for|of) (u\.?s\.?|american) citizenship\b`, "Are you a citizen of the United States?"},
		{`^((what|which) )?citizenship(\(s\)|s)?( for visa purposes| do you (currently )?(hold|have))?$`, "What is your nationality?"},
		{`\bverbindung\b.{0,30}\bverwandt?schaft\b.*\bzu\b|\bindicate (whether|if) any .{0,30}\bfamily members?\b.*\bemployed\b`, "Are any of your relatives or friends employed by us?"},
		{`^ist (ihnen|dir) diese stelle empfohlen worden$`, "Wurde Ihnen diese Stelle durch einen Mitarbeiter empfohlen?"},
		{`^(sind sie|bist du) (bereits |aktuell |derzeit |schon )*mitarbeiter\S*( \(\S+\))? (der|bei|von|des) (.+?)( oder .{0,30}(tochter|konzern|gruppe)\S*)?$`, "Arbeiten Sie bereits bei $5?"},
		{`\b(willing|able|happy) .{0,20}\bto visit our\b.*\boffice\b`, "Are you willing to travel occasionally?"},
		{`^do you have a valid residence permit\b`, "Do you have a valid work permit for the country of this job?"},
		{`^do you have a residence permit (for|in) ([\p{L} ]+)$`, "Do you have a valid work permit for $2?"},
		{`^do you have the (legal )?right to (reside|live) (and|or) work in (.+)$`, "Do you have the right to work in $4?"},
		{`^(will|would|do) you need a (work |residence )?permit to .*\bwork in ([\p{L} ]+)$`, "Do you need a work permit to work in $3?"},
		{`^(are|do) you (currently )?(live|living|based|located) .{0,12}\b(european?|cet|central european) time ?zones?`, "Do you live in Europe?"},
		{`^would you (need|require) (a )?visa( sponsorship)? to work (from|in) (your|the) (preferred|chosen|desired) (location|country)$`, "Do you need a visa to work in the country where you live?"},
		{`^(spoken )?languages( you speak)?$`, "Which languages do you speak?"},
		{`\bdo you have permissions? to work in (.+)$`, "Do you have the right to work in $1?"},
		{`^what is your (total |overall )?experience( in years)?$`, "How many years of professional experience do you have?"},
		{`^what is your relevant experience( in years)?$`, "How many years of relevant experience do you have?"},
		{`^are you in the ([\p{L} ]+) area$`, "Do you live in $1?"},
		{`^(dein |ihr )?(deutsch|englisch)[- ]?level$`, "What is your $2 level?"},
		{`^what is your motivation (in|for|to|behind) appl`, "Why are you applying for this role?"},
		{`^are you (willing|able|open|ready) to (do|go on|make) (occasional )?business trips$`, "Are you willing to travel occasionally?"},
		{`^(please )?(list|name|state|provide|enter|specify) your (most recent|latest|last|current) (employer|company)$`, "Who is your $3 employer?"},
		{`^how many years of full[- ]time (work |professional )?experience do you have$`, "How many years of professional experience do you have?"},
		{`^are you (legally |currently )*(authori[sz]ed|allowed|eligible|permitted) to work in europe$`, "Are you legally authorized to work in the EU?"},
		{`^can you (give and |understand and )?(follow|understand|read) (work |working |written |oral )*instructions in (\p{L}+)$`, "Do you speak $4?"},
		{`^wohnort und hauptwohnsitz$`, "Which country do you live in?"},
		{`^(source (for|of) (the |your )?application|quelle der bewerbung)$`, "How did you hear about us?"},
		{`^(employee referral|mitarbeiterempfehlung)$`, "Were you referred by one of our employees?"},
		{`^(deutsche|eu-?)[ -]?staatsangeh(ö|oe)rigkeit( liegt vor| vorhanden)?$`, "Haben Sie die $1 Staatsangehörigkeit?"},
		{`^highest (level of )?education( level)?$`, "What is your highest level of education?"},
		{`^(if you (were to )?(receive|get|accept)\w* an offer,? )?(what|when) is the earliest (date )?you (could|can|would be available to|are available to|would be able to) (join|start)\b.*$`, "What is your earliest start date?"},
		{`^please (indicate|confirm|state) (whether|if) you are an? .{0,3}(u\.?s\.?|united states) person\b.*$`, "Are you a U.S. person, that is a U.S. citizen or national, lawful permanent resident, refugee or asylee?"},
		{`^how would you rate your (english|german) (language )?(skills|proficiency|level)$`, "What is your $1 level?"},
		{`^are you (living|based|located|residing) (with)?in (a |an |the )?european time ?zone$`, "Do you live in Europe?"},
		{`^are you (available|able|ready) to (begin|start)\b.{0,40}\bimmediately$`, "Could you start within one week?"},
	} {
		out = append(out, paraphrase{regexp.MustCompile(`(?i)` + l[0]), l[1]})
	}
	return out
}()

type paraphrase struct {
	rx  *regexp.Regexp
	ask string
}

// headRx is a label of a few words with its explanation behind a colon: "Desired compensation range: we ask only ...".
var headRx = regexp.MustCompile(`^([^:?.]{3,45}):\s+[^?]{40,}$`)

// reworded returns the question in words the rules know.
func reworded(q Question) (Question, bool) {
	if has(words(q.Label), `\b(drugs?|alcohol|medical|health|credit|financ\w*|criminal|polygraph|fingerprint\w*|disab\w*)\b`) {
		return q, false // other words may hide what nobody answers for the user
	}
	text := trimmed(match(`\?\s*/.*$`).ReplaceAllString(q.Label, ""))
	for _, p := range paraphrases {
		if m := p.rx.FindStringSubmatchIndex(text); m != nil {
			q.Label, q.Hint = string(p.rx.ExpandString(nil, p.ask, text, m)), ""
			return q, true
		}
	}
	if m := headRx.FindStringSubmatch(q.Label); m != nil {
		q.Label = m[1]
		return q, true
	}
	return q, false
}
