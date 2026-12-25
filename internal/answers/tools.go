package answers

import (
	"regexp"
	"slices"

	"github.com/1xxn/getafjob/internal/platform/prose"
)

// How the user works with AI tools (work.ai_use) and on which operating system: facts they state once.

var (
	aiRx = regexp.MustCompile(`\b(ai|ki|genai|gen ai|generative ai|llms?|chatgpt|copilot|claude|cursor|codex|agentic|ia)\b`)
	// aiUseRx is about using such tools, not about building products with them.
	aiUseRx = regexp.MustCompile(`\b(ai|ki|genai|generative ai|agentic|ia|coding)( coding| powered| based| assisted| gestuetzte\w*)? (tools?|assistants?|agents?|werkzeuge\w*|modelle)\b|\b(use|using|used|usage|utili[sz]\w*|nutz\w*|einsatz|integration|workflow\w*|outils|leverage)\b.{0,60}\b(ai|ki|genai|generative ai|llms?|chatgpt|copilot|claude|cursor|codex|ia)\b|\b(ai|ki|ia)\b.{0,40}\b(day to day|daily|alltag|workflow|your work)\b`)
	// aiElseRx asks for something else about AI: an opinion, a rule of the hiring, a product, one certain case.
	aiElseRx = regexp.MustCompile(`\b(policy|guidelines?|consent|agree|acknowledge|attest\w*|disclos\w*|notes?|transcri\w*|record\w*|mitschreib\w*|protokoll\w*|calls|interviews?|during (the|your|our) (application|hiring|recruit\w*)|interview process|evaluat\w* my|recruit\w*|hiring|should be|do you think|overhyped|believe|opinion|products?|customers?|kunden|specific example|an example|last time|project|projekt|prototype|built|build|build\w* (agents?|with)|shipped|deployed|langchain|langgraph|rag|embeddings|security|ergebnis|application materials?|your application|this application|answers?|written (by|with))\b`)

	aiNoneRx    = regexp.MustCompile(`\b(do not( currently)? use|don t( currently)? use|not use|never|not yet|none|opposed|rarely|nie|gar nicht|kein\w*|aucune|no|starter)\b`)
	aiBuildRx   = regexp.MustCompile(`\b(automat\w+|agents|custom gpts?|repeatable|gone beyond|builder|build my own|i build|own (custom|tools))\b`)
	aiDailyRx   = regexp.MustCompile(`\b(daily|every day|regular\w*|taeglich|a few times a week|weekly|practitioner|actively|reguliere|often)\b`)
	aiSomeRx    = regexp.MustCompile(`\b(occasional\w*|sporadic\w*|sometimes|experiment\w*|tried|explorer|simple tasks|manchmal|gelegentlich|occasionnelle|once or twice)\b`)
	aiOftenRx   = regexp.MustCompile(`\b(daily|regular\w*|day to day|every day|taeglich|part of your|alltag|actively)\b`)
	systemRx    = regexp.MustCompile(`\b(which|what|welche\w*|preferred|bevorzugt\w*) .{0,20}\b(operating system|os|betriebssystem)\b|^(operating system|betriebssystem)\b`)
	systemNames = map[string][2]string{"linux": {`\blinux\b|\bubuntu\b`, "Linux"}, "macos": {`\b(mac ?os|macos|mac|os x|apple)\b`, "macOS"}, "windows": {`\bwindows\b`, "Windows"}}
)

// Ways to use AI tools, from not at all to building one's own automations with them.
var aiUses = []string{"none", "sometimes", "daily", "builder"}

func toolUse(p *person, r *reading) (*Answer, bool) {
	if systemRx.MatchString(r.ask) {
		sys, ok := systemNames[p.fact("work.operating_system")]
		if !ok {
			return nil, true
		}
		if r.q.Choice() {
			v, ok := r.only(func(_ int, o string) bool { return has(o, sys[0]) })
			return derived(v, ok, "fact:work.operating_system")
		}
		return derived(sys[1], r.free(), "fact:work.operating_system")
	}
	if !aiRx.MatchString(r.ask) || !aiUseRx.MatchString(r.ask) || trapRx.MatchString(r.label) || r.box() {
		return nil, false
	}
	if aiElseRx.MatchString(r.ask) || r.polar() && !aiScale(r) && !has(r.ask, `\b(use|used|using|utili[sz]e|worked with|fluent|nutz\w*|verwend\w*|einsetz\w*|setzt)\b`) {
		return nil, false
	}
	const key = "fact:work.ai_use"
	use := slices.Index(aiUses, p.fact("work.ai_use"))
	if use < 0 {
		return nil, true
	}
	if !r.q.Choice() {
		if has(r.ask, `^(do|are|have|nutzt|nutzen|verwendest|setzt) (you|du|sie)\b`) && r.q.Input != "textarea" && !detailsRx.MatchString(r.label) {
			v, ok := r.yesNo(use > 0, false)
			return derived(v, ok, key)
		}
		return p.aiText(r, use, key)
	}
	if r.q.Input == "checkbox_group" && !aiScale(r) { // "Which of these tools do you use?"
		return nil, false
	}
	if r.polar() && !aiScale(r) {
		if use == 1 && aiOftenRx.MatchString(r.ask) { // now and then, and they ask for every day
			v, ok := r.yesNo(false, false)
			return derived(v, ok, key)
		}
		v, ok := r.yesNo(use > 0, true)
		return derived(v, ok, key)
	}
	// The highest option that claims no more than what the user said; "daily" before other words for often.
	best, bestAt, daily := -1, -1, false
	for i, o := range r.opts {
		l, ok := aiLevel(o)
		if !ok || l > use {
			continue
		}
		d := has(o, `\b(daily|every day|taeglich)\b`)
		switch {
		case l > best || l == best && d && !daily:
			best, bestAt, daily = l, i, d
		case l == best && d == daily:
			bestAt = -1
		}
	}
	if bestAt < 0 || best == 0 && use > 0 {
		return nil, true
	}
	return derived(r.q.Options[bestAt], true, key)
}

// aiLevel reads how much use of AI tools an option claims.
func aiLevel(o string) (int, bool) {
	switch {
	case aiNoneRx.MatchString(o) && !aiSomeRx.MatchString(o):
		return 0, true
	case aiBuildRx.MatchString(o):
		return 3, true
	case has(o, `\b(extensively|redesigned|shaper)\b`):
		return 3, false // between every day and building
	case aiDailyRx.MatchString(o):
		return 2, true
	case aiSomeRx.MatchString(o):
		return 1, true
	}
	return 0, false
}

func aiScale(r *reading) bool {
	n := 0
	for _, o := range r.opts {
		if _, ok := aiLevel(o); ok {
			n++
		}
	}
	return n >= 3 && n*2 >= len(r.opts)
}

// aiText takes the confirmed text on AI tools; without one it says which tools the user uses and how often.
func (p *person) aiText(r *reading, use int, key string) (*Answer, bool) {
	if s, ok := p.story(storyAI, r); ok {
		return r.prose([]string{s}, "story:ai")
	}
	if use == 0 {
		return r.prose([]string{r.say("I do not use AI tools in my work at the moment.", "Ich nutze zurzeit keine KI-Werkzeuge bei der Arbeit.")}, key)
	}
	var tools, basis []string
	for _, t := range kindsOf["ai tools"] {
		if s, ok := p.knows(techKey(t)); ok && !slices.Contains(tools, s.name) {
			tools, basis = append(tools, s.name), append(basis, "skill:"+s.name)
		}
	}
	if len(tools) == 0 {
		return nil, true
	}
	often := [][2]string{{}, {"now and then", "gelegentlich"}, {"every day", "jeden Tag"}, {"every day", "jeden Tag"}}[use]
	text := r.say("I use "+prose.List(tools, prose.English)+" "+often[0]+" in my work.", "Ich nutze "+prose.List(tools, prose.German)+" "+often[1]+" bei der Arbeit.")
	return r.prose([]string{text}, append(basis, key)...)
}
