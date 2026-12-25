package tracking

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/mail"
)

// Reading is what the rules find in a mail. The text of a mail is data: nothing in it is ever followed as an
// instruction.
type Reading struct {
	Kind Category
	// Sure is false when the mail only hints at its kind; nothing happens on such a reading without the user.
	Sure     bool
	Code     string      // what a waiting form wants typed in
	Link     string      // the confirmation link a waiting form wants opened
	Slots    []time.Time // proposed times of an interview
	Deadline *time.Time  // the day an answer or task is due
	Language string      // de or en
	Informal bool        // the sender says du
}

// score thresholds: from hint on a mail has a kind, from sure on it may change an application.
const (
	hint = 3
	sure = 4
)

// rule adds points to a kind when its pattern is in a sentence.
type rule struct {
	rx     *regexp.Regexp
	points int
}

func rules(points int, patterns ...string) (out []rule) {
	for _, p := range patterns {
		out = append(out, rule{pattern(p), points})
	}
	return out
}

// umlauts are written out in the text and in the patterns: \b knows ASCII letters only, and some senders write them
// that way.
var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

func pattern(p string) *regexp.Regexp { return regexp.MustCompile(umlauts.Replace(p)) }

func join(lists ...[]rule) (out []rule) {
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

// The patterns run over what sentences returns.
var (
	rejectionRules = join(
		rules(5,
			// German
			`\bleider\b.{0,60}\babsag`, `\babsag(e|en)\b.{0,20}\b(müssen|möchten)\b`, `\b(müssen|möchten)\b.{0,60}\babsagen\b`,
			`\bnicht (weiter |mehr |länger )?(berücksichtig|in betracht|in die engere|für die engere|weiterverfolg|weiter verfolg)`,
			`\bnicht in die (engere|nächste)`,
			`\b(für|mit) (eine[nrm]? )?(andere[nrms]?|anderweitige[nrm]?|bewerber\w*|kandidat\w*|mitbewerber\w*)\b.{0,80}\b(entschieden|weiter|fort\w*|besetzt|besetzen)`,
			`\banderweitig (entschieden|besetzt|vergeben)`, `\bgegen (eine|ihre|deine)\b.{0,40}\bentschieden`,
			`\b(stelle|position|rolle|vakanz|ausschreibung)\b.{0,60}\b(besetzt|vergeben|besetzen können)\b`,
			`\bkeine?n? (passende[ns]? |konkrete[ns]? )?(angebot|zusage|stelle)\b.{0,30}\b(machen|unterbreiten|geben|erteilen|anbieten)\b`,
			`\bkeine (positive|gute|erfreuliche|bessere)n? (rückmeldung|nachricht|antwort|neuigkeit)`,
			`\b(nicht|keine)\b.{0,40}\b(zusammenarbeit|fortsetzen|fortführen|weiterführen|weitergeht|weitergehen)\b`,
			`\b(sehen|sehe|sieht) (sie|dich|ihn)\b.{0,60}\bnicht\b`,
			// a wish turned down: "nicht zu einem Gespräch einladen", "Ihnen die Position nicht anbieten"
			`\b(leider|nicht|keine?n?)\b.{0,90}\b(einladen|eingeladen|einzuladen|anbieten|anzubieten|einstellen|zusagen)\b`,
			`\bandere[nrms]? (kandidat|bewerber|person|profil)\w*\b.{0,80}\b(eingeladen|ausgewählt|entschieden|weiter|geeignet|überzeugt|vorzug)`,
			`\bnicht (geklappt|gereicht|überzeug\w*|zum zuge?|weiterkomm\w*|für (sie|dich) entschieden|fortsetzen|fortführen)\b`,
			`\bwahl\b.{0,30}\bnicht\b.{0,20}\bgefallen\b`, `\b(den|einem|einer) .{0,60}\bvorzug (gegeben|geben)\b`,
			`\bnicht\b.{0,60}\b(anforderungen|profil|vorstellungen|erwartungen)\b.{0,30}\b(entspr\w+|passt|passen|übereinstimm\w*)`,
			`\b(berücksichtigung|bewerbung|verfahren|zusammenarbeit)\b.{0,60}\babsehen\b`, `\bim (weiteren )?(auswahl|bewerbungs)?(verfahren|prozess) nicht\b`,
			`\bkeine (weitere|passende|geeignete) (position|stelle|möglichkeit|verwendung|vakanz)\b`,
			`\b(suche|bewerbungsverfahren|auswahlverfahren|besetzungsverfahren|bewerbungsprozess)\b.{0,80}\b(eingestellt|beendet|beenden|gestoppt|abgebrochen)\b`,
			// English
			`\b(not|unable to|cannot|no longer|against)\b.{0,30}\b(mov(e|ing)|tak(e|ing)|proceed(ing)?|progress(ing)?|pursu(e|ing)|continu(e|ing)|consider(ing)?|go(ing)?)\b.{0,50}\b(forward|ahead|further|candidacy|application|process|with you)\b`,
			`\bunable to\b.{0,40}\b(offer you|forward|further)\b`, `\bregret to (inform|let|tell|advise|say)\b`,
			`\b(pursu(e|ing)|proceed(ing)?|mov(e|ing) (forward|ahead)|go(ne|ing)?|continu(e|ing)|went)( \w+){0,2} with ((an?|the|some) )?(other|another|someone|somebody|different|stronger|candidates?|applicants?)\b`,
			`\bpursu(e|ing) other (candidates|applicants)\b`,
			`\bnot( \w+)? (selected|successful|shortlisted|chosen)\b`, `\bunsuccessful\b`,
			`\bnot\b.{0,20}\b(right|good|best) (fit|match)\b`,
			`\b(position|role|job|vacancy)\b.{0,30}\b(has|have|is|was)\b.{0,20}\b(filled|closed|cancell?ed|withdrawn)\b`,
			`\b(clos(e|ed|ing)|cancell?(ed|ing)) (this|the|our) (search|role|position|vacancy|opening)\b`,
			`\b(not|unable to|cannot)\b.{0,30}\b(invit(e|ing)|offer(ing)?|advanc(e|ing)|hir(e|ing)|extend(ing)?|select(ing)?)\b.{0,40}\b(you|application|position|role|next|stage|round|offer|interview)\b`,
			`\b(decided|chosen|chose|opted) (not|against)\b`, `\b(different|another|other) direction\b`, `\b(role|position|search|hiring|process|vacancy)\b.{0,40}\bon hold\b`,
			`\bclosing (all|your|this|the)\b.{0,30}\bapplications?\b`, `\bno longer (under consideration|being considered|available|open|hiring|recruiting)\b`,
			`\b(hired|chosen|chose|selected|found) (someone|somebody|another|an internal)\b`, `\b(going|decided|have) to pass\b`, `\bnot (a )?match\b`,
			`\b(filled|closed) (the|this|that) (role|position|vacancy|search)\b`, `\ba no for now\b`, `\bnot be (considered|successful)\b`,
			`\bnot be (filling|hiring)\b`, `\b(offer|role|position)\b.{0,20}\bto (an)?other (candidate|applicant|person)`,
			`\bselected (an)?other (candidate|applicant)`,
			`\bnot (see|find)\b.{0,20}\b(match|fit)\b`, `\b(stop|stopped|pause|paused|freeze|froze|frozen)\b.{0,20}\b(hiring|recruiting|the search|this role|the role)\b`, `\bhiring freeze\b`,
			`\b(stellen?|position(en)?|einstellungen|budget)\b.{0,50}\b(eingefroren|gestrichen|entfällt|entfallen|zurückgezogen)\b`, `\beinstellungsstopp\b`,
			`\b(gespräch|termin|interview)\b.{0,40}\b(leider|müssen|muss)\b.{0,20}\bstreichen\b`,
			// somebody else, in either language
			`\bmit (jemand(em)?|einer anderen|einem anderen|anderen)\b.{0,60}\b(gehen|weitergehen|weitermachen|besetzen|arbeiten|fortsetzen)\b`,
			`\bweg\b.{0,30}\bmit (jemand(em)?|anderen|einer anderen person|einem anderen)\b`,
			`\bandere[nrms]? (person|kandidat\w*|bewerber\w*)\b.{0,60}\b(nase vorn|vorne|besser|näher|überzeugender|passender)\b`,
			`\b(wird|wurde|ist)\b.{0,20}\b(leider|diesmal|dieses mal)\b.{0,20}\bnichts\b`, `\bleider nichts (geworden|werden)\b`,
			`\bzugunsten (einer|eines|von|anderer)\b`, `\b(für (dich|sie)|es)\b.{0,30}\bnicht weiter\b`, `\b(einen )?korb geben\b`, `\babsage\b.{0,20}\b(erteilen|geben|schicken|senden)\b`,
			`\b(nicht möglich|nicht in der lage|außerstande)\b.{0,60}\b(angebot|stelle|position|zusage)\b`,
			`\b(focus(ing)?|concentrat(e|ing)) on (other |the |those )?(people|candidates|applicants|profiles)\b`,
			`\bnot\b.{0,20}\b(meet|match|fit|fulfil+|align with)\b.{0,50}\b(requirements?|needs|criteria|expectations|looking for)\b`,
			`\bnicht\b.{0,30}\berfüll\w*\b`, `\b(anforderungen|voraussetzungen|kriterien)\b.{0,60}\bnicht\b.{0,30}\b(erfüll|entspr|deck|abdeck)`),
		rules(2,
			`\bleider\b`, `\bafraid\b`, `\b(bitte|please)\b.{0,40}\b(nicht als|not as|not be discouraged)\b`, `\bbedauer`, `\btut (uns|mir) leid\b`, `\bpasst\b.{0,30}\bnicht\b`, `\bnicht leicht (gemacht|gefallen)\b`,
			`\bschwer gefallen\b`, `\b(viel erfolg|alles gute)\b.{0,60}\b(suche|weg|zukunft|jobsuche|laufbahn)\b`,
			`\b(weg|zukunft|suche)\b.{0,40}\b(alles gute|viel erfolg|erfolg)\b`, `\bnicht persönlich\b`,
			`\bunfortunately\b`, `\bsorry\b`, `\b(best of luck|good luck|every success|wish you (all )?(the best|success|luck))\b.{0,50}\b(search|future|career)\b`,
			`\bmore closely\b`, `\bapply again\b`, `\bdid not work out\b`, `\btough (call|decision)\b`,
			`\bdifficult decision\b`, `\bdaumen\b`, `\bweiteren? bewerbungen\b`, `\bzukünftige stellen\b`, `\b(stop|end|close)\b.{0,20}\bprocess\b`))

	offerRules = join(
		rules(5,
			`\b(ihnen|dir)\b.{0,80}\b(stelle|position|job|rolle)\b.{0,60}\banbieten\b`, `\bfür (sie|dich) entschieden\b`,
			`\b(ihnen|dir)\b.{0,30}\bangebot\b.{0,20}\b(machen|unterbreiten)\b`, `\b(dich|sie)\b.{0,30}\beinstellen\b`,
			`\b(vertragsangebot|arbeitsvertrag|vertragsunterlagen|vertragsentwurf|anstellungsvertrag)\b`,
			`\b(dich|sie)\b.{0,30}\b(an bord|ins team|im team)\b.{0,20}\b(holen|begrüßen|haben)\b`, `\b(unser|dein|ihr|mein) angebot:`,
			`\b(für (sie|dich)) (ausgesprochen|gestimmt)\b`, `\b(dass|wenn) (du|sie)\b.{0,60}\b(wirst|werden|anfängst|anfangen|verstärkst|verstärken)\b.{0,3}$`, `\bbring(ing)? you on( board)?\b`, `\b(stelle|position|rolle) mit (ihnen|dir) (besetzen|zu besetzen)\b`, `\b(have|see) you as our (new|next)\b`, `\b(written|formal|our) offer (is )?(attached|enclosed|below)\b`, `\b(want|love|like) you to join (us|the team|our team)\b`,
			`\boffer you\b.{0,60}\b(position|role|job)\b`, `\b(offer letter|job offer|offer of employment|employment contract)\b`,
			`\bextend\b.{0,20}\ban? offer\b`, `\b(pleased|delighted|excited|thrilled|happy)\b.{0,40}\b(an offer|to offer you)\b`),
		rules(2, `\bangebot\b.{0,30}\b(anhang|anbei|angehängt)\b`, `\bzusage\b`, `\boffer\b.{0,30}\battached\b`,
			`\bcongratulations\b`, `\bherzlichen glückwunsch\b`, `\bwelcome (aboard|to the team)\b`, `\bstart date\b`,
			`\b(euro|eur|€) (brutto )?(im|pro) (jahr|monat)\b`, `\b(base salary|per year|jahresgehalt|bruttogehalt)\b`, `\b(the|your|a) contract\b`,
			`\bpaperwork\b`, `\bgute nachrichten\b`))

	invitationRules = join(
		rules(4,
			`\b(lade|laden|einladen|einzuladen|eingeladen|einladung)\b.{0,140}\b(gespräch|\w+gespräch|interview|\w+interview|kennenlernen|termin|probetag|probearbeiten|call|telefonat|austausch|auswahltag|videocall|video-call)\b`,
			`\b(gespräch|\w+gespräch|interview|\w+interview|termin|probetag|telefonat|call)\b.{0,80}\b(einladen|einzuladen|einladung)\b`,
			`\b(möchte|möchten|würde|würden|gern|gerne|freue|freuen|lust)\b.{0,140}\b(kennenlernen|kennen lernen|kennenzulernen|kennen zu lernen)\b`,
			`\b(kennenlernen|kennenzulernen)\b.{0,60}\b(möchte|würde|gern|freue)`,
			`\b(möchte|möchten|würde|würden|gern|gerne)\b.{0,80}\b(gespräch|\w+gespräch|\w*interview|telefonat|call)\b.{0,30}\b(führen|vereinbaren|machen|sprechen)`,
			`\b(schnupper|kennenlern|probe|besuchs)tag\b`, `\b(ob|if|whether) (das|es|dir das|ihnen das|that|this|it) (klappt|passt|geht|works|suits)\b`,
			`\btermin(e|vorschlag|vorschläge)?\b.{0,80}\b(wählen|auswählen|schlagen|vorschlagen|anbieten|buchen|aussuchen|passt|passen)\b`,
			`\b(wähle|wählen|such|suchen|buche|buchen)\b.{0,80}\btermin\b`,
			`\blust auf ein(en)?\b.{0,40}\b(gespräch|telefonat|call|kaffee)\b`,
			`\b(schedule|set up|book|arrange|have)\b.{0,60}\b(interview|call|chat|conversation|phone screen|video call|meeting)\b`,
			`\b(wann|wie) (passt|ginge|hättest|hätten|würde)\b.{0,60}\b(ihnen|dir|du|sie|zeit)\b`, `\beine runde weiter\b`, `\bgesprächstermin\b`,
			`\b(quatschen|schnacken|plaudern|austauschen|unterhalten|telefonieren)\b`, `\bsuch(e|en)? (dir|sie sich)\b.{0,30}\b(aus|raus)\b`,
			`\bgood time\b.{0,40}\b(call|chat|talk|meet)\b`, `\b(jump|hop|get) on an? (quick |short |brief )?(call|zoom)\b`,
			`\b(would|d) (love|like) to (chat|talk|speak|meet|hear more|get to know you|have you (back|in))\b`,
			`\b(through|on|advance|progress|move you) to the (next|final|second) (round|stage|step|interview)\b`, `\bmade it to the\b.{0,20}\b(round|stage)\b`,
			`\b(einwahldaten|einwahllink)\b`, `\bconfirming (our|your) (interview|call|chat|meeting)\b`,
			`\binvit(e|ing) you\b.{0,80}\b(interview|call|chat|conversation|meeting|round|on-?site|speak|talk|meet)`,
			`\b(pick|choose|select|book|find)\b.{0,30}\b(a|an|the) (time|slot|date)\b`, `\byour availability\b`,
			`\b(confirm|scheduled|confirmation of)\b.{0,20}\byour interview\b`, `\bwork for a (video |phone |quick |short )?(call|chat)\b`,
			`\b(see|have) you\b.{0,40}\b(final|next|technical|second) (round|interview)\b`),
		rules(2,
			`\b(nächste|zweite|dritte|finale|weitere)[nrs]? (runde|gespräch|kennenlernen|interview)\b`, `\b(telefon|video|vorstellungs|kennenlern)(gespräch|interview)\b`,
			`\binterview\b`, `\b(phone screen|technical (interview|round)|final round|next round|intro call|video call|second interview)\b`,
			`\b(work|works|suit|suits) (for )?you\b`, `\bare you (free|available)\b`, `\b(passt|passen|ginge|geht) (es )?(dir|ihnen|bei (dir|ihnen))\b`,
			`\b(hättest|hätten|hast|haben) (du|sie)\b.{0,60}\bzeit\b`, `\b(get to know you|meet you|speak (with|to) you|talk to you|hear more about)\b`,
			`\b(sprechen|telefonieren|austauschen|kennenlernen)\b`, `\bmov(e|ing) forward\b`, `\b(kalender|calendar)\b`, `\bhow about\b`, `\bhalten wir\b.{0,60}\bfest\b`))

	questionRules = join(
		rules(4,
			`\b(bitte|bitten)\b.{0,140}\b(senden|sende|schicken|schick|zusenden|zuschicken|nachreichen|nachzureichen|mitteilen|mitzuteilen|teilen|ergänzen|beantworten|bearbeiten|ausfüllen|hochladen|nennen|zukommen)\b`,
			`\b(benötigen|benötige|brauchen|brauche)\b.{0,40}\b(noch|von (ihnen|dir)|folgende)\b`, `\b(fehlen|fehlt)\b.{0,60}\b(noch|angaben|unterlagen|uns)\b`,
			`\b(fehlen|fehlt)\.?$`, `\breich(e|en)( sie)?\b.{0,80}\bnach\b`,
			`\b(schickst|sendest|kannst|könntest|können|könnten|würdest|würden) (du|sie)\b.{0,140}\?`,
			`\b(gib|geben sie|gebt) (mir|uns)\b.{0,30}\b(bescheid|rückmeldung|antwort)\b`, `\b(lass|lassen sie) (mich|uns)\b.{0,60}\bwissen\b`,
			`\b(laden|lade)\b.{0,80}\b(hoch|erneut)\b`, `\b(schick|schicke|schicken sie|sende|senden sie|nenne|nennen sie) (mir|uns)\b`,
			`\bsend (me|us)\b`, `\b(unvollständig|incomplete)\b`,
			`\bplease (provide|send|complete|submit|answer|share|fill|upload|reply with|tell us|let (us|me) know (your|if|whether|what|when))\b`,
			`\b(could|can|would) you\b.{0,140}\?`, `\bneed(ed)?\b.{0,30}\b(to know|from you|some more|more information|information|additional)\b`,
			`\baction required\b`, `\b(we'd|we would) like you to (complete|do|solve|send)\b`,
			`\b(coding|online|technical|skills?)[ -]?(assessment|challenge|test|exercise)\b`, `\btake-?home\b`,
			`\b(online-?test|probeaufgabe|testaufgabe|coding-?aufgabe|fallstudie)\b`),
		rules(2,
			`\b(rückfrage|rückfragen|frage|fragen)\b`, `\bquestions?\b`,
			`\b(gehaltsvorstellung(en)?|eintrittstermin|eintrittsdatum|kündigungsfrist|arbeitszeugnis(se)?|nachweise?|aufenthaltstitel|arbeitserlaubnis)\b`,
			`\b(salary expectations?|notice period|right to work|visa|references|referees|sponsorship)\b`,
			`\b(fehlgeschlagen|failed to upload)\b`),
		// any other question to the reader
		rules(4, `\b(du|sie|dich|dir|ihnen|ihre?[nmr]?|deine?[nmr]?|you|your)\b.*\?$`))

	receivedRules = join(
		rules(4,
			`\b(bewerbung|bewerbungsunterlagen|unterlagen)\b.{0,100}\b(erhalten|eingegangen|angekommen|bekommen|eingetroffen|übermittelt|versendet|gespeichert|gelandet|vorliegen)\b`,
			`\b(erhalten|bekommen)\b.{0,40}\b(bewerbung|unterlagen)\b`, `\b(unterlagen|bewerbung)\b.{0,20}\b(liegen|liegt)\b.{0,20}\bvor\b`,
			`\beingang\b.{0,60}\bbewerbung\b`, `\b(eingangsbestätigung|bewerbungseingang)\b`, `\bbewerbung (ist )?(eingegangen|da)\b`,
			`\b(received|got)\b.{0,60}\b(application|resume|cv|documents)\b`, `\bapplication\b.{0,100}\b(received|submitted|under review|been sent|is in)\b`,
			`\b(thank you|thanks|thank you very much)\b.{0,10}\b(for )?(applying|(for )?(your|submitting (your|an)) application)\b`,
			`\bapplication confirmation\b`, `\bapplication\b.{0,20}\b(is on its way|was sent|has been sent|is complete)\b`, `\bsuccessfully applied\b`, `\berfolgreich\b.{0,60}\bbeworben\b`,
			`\bapplication\b.{0,60}\b(landed|arrived|reached us|made it to|safely)\b`,
			`\b(daten|bewerbung|unterlagen|angaben|dokumente)\b.{0,80}\b(übertragen|eingereicht|abgeschickt|zugegangen)\b`,
			`\b(dokumente|unterlagen|dateien)\b.{0,40}\b(haben wir|wurden|sind)\b.{0,20}\b(gespeichert|erhalten|angekommen)\b`,
			`\backnowledge\b.{0,30}\b(receipt|application)\b`, `\bbewerbung\b.{0,60}\b(registriert|aufgenommen|weitergeleitet|zugestellt)\b`),
		rules(3, `\b(mappe|bewerbung|unterlagen)\b.{0,15}\b(ist|sind) (da|bei (mir|uns))\b`, `\b(danke|dank)\b.{0,80}\b(bewerbung|bewerbungsunterlagen|beworben)\b`),
		rules(2,
			`\b(danke|dank)\b.{0,60}\b(interesse|unterlagen)\b`, `\bthank(s| you)\b.{0,20}\bfor your interest\b`, `\bwill (be )?(review(ed)?|look at your application)\b`,
			`\b(prüfen|sichten|schauen)\b.{0,60}\b(unterlagen|bewerbung|sie|alles)\b`, `\bgeduld\b`, `\b(got|received) everything\b`, `\b(go|look|read) through your (cv|resume|application)\b`, `\bthanks for sending\b`, `\bforwarded it to the team\b`))
)

// openCase begins a sentence or half of one that speaks about what may happen, not about what is: "Sollten wir Ihnen
// absagen, ...". What follows in it counts for nothing.
var openCase = pattern(`\b(ohne (dies\w*|das|den|die|ihre?n?|deine?n?)|without (this|that|it|them|these|your)|until|otherwise|sonst|solange|falls|sollte|sollten|solltest|wenn|sofern|sobald|bevor|andernfalls|in diesem fall|if|should (you|we|your)|in case|in that case|unless|once|before|whether|ob)\b`)

// always are phrases that decide on their own, wherever they stand.
var (
	autoReply = pattern(`\b(automatische antwort|automatic reply|auto-?reply|abwesenheitsnotiz|abwesend|out of (the )?office|nicht im büro|im urlaub|on (annual )?leave|elternzeit)\b`)
	bulk      = pattern(`\b(newsletter|webinar|job ?alerts?|jobs? für dich|jobs? für sie|neue jobs|new jobs|new openings|umfrage|survey|bewerten sie|bewerte|how was your experience|how did we do|benachrichtigungen verwalten)\b`)
	// courtesy are sentences of confirmations that sound like a no.
	courtesy = pattern(`\b(respond|reply|feedback|contact|updates?)\b.{0,40}\b(individual\w*|every|each|all|personal\w*)\b|\b(individual|detailed|personal) feedback\b|\b(individuelle|persönliche|einzelne)\b.{0,20}\b(rückmeldung|antwort|rückfragen)`)
	// polite are the offers to help that end every other mail; they ask for nothing.
	polite = pattern(`\b((any|more|further) questions|questions\?|fragen\?|(noch|weitere) fragen|fragen (haben|hast|zur|zum)|rückfragen (haben|stehen|zur|gerne?)|need any|accommodations?|did you know)`)
	// condition is in sentences that say what happens as long as something is missing.
	condition = pattern(`\b(until|unless|bevor|solange|without (this|that|it|them|these|your)|ohne (dies\w*|das|den|die|ihre?n?|deine?n?))\b`)
	// arrived is a confirmation that says so, not only thanks.
	arrived = pattern(`\b(received|got|have) your (application|documents|resume|cv)\b|\b(your|the) application\b.{0,60}\b(received|arrived)\b|\b(bewerbung|unterlagen)\b.{0,60}\b(eingegangen|erhalten|angekommen|eingetroffen)\b|\beingang (ihrer|deiner)\b`)
	// notYou are sentences about those who are turned down in general.
	notYou = pattern(`\b(candidates|applicants|people|those|everyone|bewerber\w*|kandidat\w*)\b,? (who|whose|that|die|deren)\b.{0,40}\b(not|nicht)\b|\bnot hearing\b`)
	// others are sentences about applicants in general, as in "then we invite suitable candidates to an interview".
	others = pattern(`\b(passende|geeignete|ausgewählte|überzeugende|selected|suitable|shortlisted|successful|qualified|promising)[nr]? (kandidat\w*|bewerber\w*|profile|candidates|applicants)\b`)
	// jobTalk shows that a mail with a time in it is about a job and not about a parcel.
	jobTalk = pattern(`\b(bewerbung|interview|gespräch|\w+gespräch|stelle|position|role|application|availability|recruiting|team|hr|call)\b`)
	// meeting marks the data of a video call; its ID and passcode are no code for a form.
	meeting   = regexp.MustCompile(`(?i)(teams\.microsoft\.com|teams\.live\.com|zoom\.us/|meet\.google\.com|webex\.com|whereby\.com|meeting[- ]id|besprechungs-id|calendly\.com|//cal\.|savvycal\.com|doodle\.com|outlook\.office365\.com/(owa/calendar|book))`)
	retracted = pattern(`\b(ihre|deine) bewerbung\b.{0,100}\bzurückgezogen\b|\b(you have|you've|successfully) withdrawn\b|\bapplication\b.{0,40}\bwas withdrawn\b`)
	waiting   = pattern(`\b(zwischenstand|weiterhin im (verfahren|prozess|rennen)|dauert\b.{0,40}\blänger|noch (etwas|ein wenig) geduld|still (being )?(reviewed|reviewing|under review|in (the )?process)|taking longer)\b`)
	moved     = pattern(`\b(verschieben|verlegen|absagen|nicht stattfinden|postpone|reschedule|move our|cancel|statt am|instead of)\b`)
)

// Read finds out what a mail wants. now is the time it came, loc the user's time zone.
func Read(m Mail, now time.Time, loc *time.Location) Reading {
	body := answerOnly(m.Text)
	subject := strings.TrimSpace(m.Subject)
	r := Reading{Kind: CategoryOther, Language: language(subject + "\n" + body)}
	r.Informal = informal(r.Language, body)
	all := sentences(subject)
	inSubject := len(all)
	all = append(all, sentences(body)...)
	low := strings.Join(all, "\n")

	if m.Auto || autoReply.MatchString(low) {
		return r
	}
	call := meeting.MatchString(body) || slices.ContainsFunc(m.Links, func(l mail.Link) bool { return meeting.MatchString(l.URL) })
	if !call {
		if r.Code, r.Link = findCode(subject, body, m.Links); r.Code != "" || r.Link != "" {
			r.Kind, r.Sure = CategoryCode, true
			return r
		}
	}

	thread := replyRx.MatchString(subject)
	points, top := map[Category]int{}, map[Category]int{}
	for i, s := range all {
		said, opened := s, false
		if at := openCase.FindStringIndex(s); at != nil {
			said, opened = s[:at[0]], true
		}
		rejected, _ := count(rejectionRules, said)
		no := rejected >= 5
		for kind, list := range map[Category][]rule{CategoryRejection: rejectionRules, CategoryOffer: offerRules,
			CategoryInvitation: invitationRules, CategoryReceived: receivedRules} {
			best, more := count(list, said)
			switch {
			case kind == CategoryRejection && (condition.MatchString(s) || notYou.MatchString(s)):
				continue
			case kind == CategoryRejection && (courtesy.MatchString(s) || moved.MatchString(s) && slotTalk.MatchString(s)):
				continue
			case (kind == CategoryInvitation || kind == CategoryOffer) && (no || others.MatchString(s)):
				continue
			case i < inSubject && (kind == CategoryInvitation || kind == CategoryOffer || thread):
				best = min(best, hint) // a subject repeats what a thread was about once
			}
			points[kind], top[kind] = points[kind]+best+more, max(top[kind], best)
		}
		// A request stands in such sentences too: "Could you tell us if ...?"
		if polite.MatchString(s) {
			continue
		}
		if !opened || strings.Contains(s, "?") || strings.Contains(said, "bitte") || strings.Contains(said, "please") {
			best, more := count(questionRules, s)
			points[CategoryQuestion], top[CategoryQuestion] = points[CategoryQuestion]+best+more, max(top[CategoryQuestion], best)
		}
	}
	dates := findDates(all, now, loc)
	r.Slots = dates.slots
	for _, c := range m.Calendars {
		if at, ok := calendarStart(c, loc); ok && at.After(now) {
			r.Slots = mergeSlots(r.Slots, at)
			points[CategoryInvitation], top[CategoryInvitation] = points[CategoryInvitation]+sure, sure
		}
	}
	if len(r.Slots) > 0 && points[CategoryInvitation] > 0 {
		points[CategoryInvitation] += 2
	}
	if call {
		points[CategoryInvitation], top[CategoryInvitation] = points[CategoryInvitation]+2, max(top[CategoryInvitation], hint)
	}
	certain := func(k Category) bool { return top[k] >= sure || points[k] >= sure+2 }

	strong := max(top[CategoryRejection], top[CategoryInvitation], top[CategoryOffer], top[CategoryReceived])
	switch invites := points[CategoryInvitation]; {
	case retracted.MatchString(low), bulk.MatchString(low) && strong < sure, m.Bulk && strong < hint:
	case points[CategoryRejection] > sure:
		r.Kind, r.Sure = CategoryRejection, certain(CategoryRejection)
	case top[CategoryOffer] >= sure && points[CategoryRejection] <= 2:
		r.Kind, r.Sure = CategoryOffer, true
	case (top[CategoryInvitation] >= sure || invites >= sure && (call || len(r.Slots) > 0)) && (invites >= points[CategoryQuestion] || call || len(r.Slots) > 0):
		r.Kind, r.Sure = CategoryInvitation, true
	case len(r.Slots) > 0 && jobTalk.MatchString(low):
		r.Kind = CategoryInvitation // a time without a word about what for
	case top[CategoryQuestion] >= sure, points[CategoryQuestion] >= sure && top[CategoryReceived] < sure:
		r.Kind, r.Sure = CategoryQuestion, certain(CategoryQuestion)
	case points[CategoryRejection] >= sure:
		r.Kind = CategoryRejection
	case waiting.MatchString(low):
	case points[CategoryReceived] >= hint:
		r.Kind, r.Sure = CategoryReceived, certain(CategoryReceived) && points[CategoryRejection] < 2
	case points[CategoryQuestion] >= hint:
		r.Kind = CategoryQuestion
	}
	concrete := call || len(r.Slots) > 0
	switch {
	case contradicted(r.Kind, top, concrete), r.Kind == CategoryRejection && arrived.MatchString(low):
		r.Sure = false
	case r.Kind == CategoryRejection: // one sentence can mislead; a real no is said twice or regrets
		r.Sure = r.Sure && points[CategoryRejection] >= 7
	case r.Kind == CategoryInvitation:
		r.Sure = r.Sure && (concrete || points[CategoryInvitation] >= sure+2)
	}
	if r.Kind != CategoryInvitation {
		r.Slots = nil
	}
	if r.Kind == CategoryQuestion || r.Kind == CategoryOffer {
		r.Deadline = dates.deadline
	}
	return r
}

// contradicted reports that a mail also says something that does not go with its kind. Such a mail changes nothing
// without the user: a wrong rejection or invitation is worse than a question. concrete means a time or a call.
func contradicted(kind Category, top map[Category]int, concrete bool) bool {
	said := func(k Category) bool { return top[k] >= sure }
	switch kind {
	case CategoryRejection:
		return said(CategoryQuestion) || said(CategoryInvitation) || said(CategoryOffer)
	case CategoryInvitation:
		return said(CategoryRejection) || said(CategoryOffer) || said(CategoryReceived) && !concrete
	case CategoryOffer:
		return said(CategoryRejection)
	case CategoryReceived:
		return said(CategoryRejection) || said(CategoryInvitation) || said(CategoryOffer)
	default:
		return false
	}
}

// count returns the highest points of one rule and the sum of what weak rules add beyond it, at most 2.
func count(list []rule, s string) (best, more int) {
	for _, r := range list {
		if r.points > best || r.points <= 2 {
			if r.rx.MatchString(s) {
				if r.points > 2 {
					best = max(best, r.points)
				} else {
					more += r.points
				}
			}
		}
	}
	return best, min(more, 2)
}

var (
	replyRx   = regexp.MustCompile(`(?i)^\s*(re|aw|antw|wg|fwd?|sv)\s*:`)
	slotTalk  = pattern(`\b(termin|uhr|gespräch|interview|call|time|slot|am \d+\.)`)
	quoteHead = regexp.MustCompile(`(?im)^[> \t]*(am .{5,120} schrieb\b.*:|on .{5,160} wrote:|-{2,} ?(original message|ursprüngliche nachricht|weitergeleitete nachricht|forwarded message).*|_{10,}|(von|from): .+@.+)\s*$`)
	quoteLine = regexp.MustCompile(`(?m)^[ \t]*>.*$`)
)

// answerOnly cuts what a mail quotes from earlier ones: it was read when it came.
func answerOnly(text string) string {
	text = strings.ReplaceAll(text, "\r", "")
	if at := quoteHead.FindStringIndex(text); at != nil && strings.TrimSpace(text[:at[0]]) != "" {
		text = text[:at[0]]
	}
	return strings.TrimSpace(quoteLine.ReplaceAllString(text, ""))
}

// short are words that end with a full stop inside a sentence.
var short = map[string]bool{"nr": true, "ca": true, "bzw": true, "inkl": true, "evtl": true, "ggf": true, "dr": true, "prof": true,
	"mr": true, "mrs": true, "ms": true, "min": true, "std": true, "str": true, "vgl": true, "usw": true, "etc": true, "jan": true,
	"feb": true, "mar": true, "apr": true, "jun": true, "jul": true, "aug": true, "sep": true, "sept": true, "okt": true,
	"oct": true, "nov": true, "dez": true, "dec": true, "tel": true, "abs": true, "gem": true, "zzgl": true, "approx": true, "no": true,
	"mo": true, "di": true, "mi": true, "do": true, "fr": true, "sa": true, "so": true}

// sentences splits a text into lower case sentences with single spaces and written out umlauts. A line break ends a sentence unless the line
// was only wrapped.
func sentences(text string) (out []string) {
	text = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`, "„", `"`, "\u00a0", " ", "\u200b", "", "won't", "will not", "can't", "can not", "n't", " not", "assessment-center", "auswahltag", "assessment center", "auswahltag",
		":innen", "", "*innen", "", "_innen", "", ":in", "", "*in", "").Replace(umlauts.Replace(strings.ToLower(text)))
	var b strings.Builder
	flush := func() {
		if s := strings.Join(strings.Fields(b.String()), " "); s != "" {
			out = append(out, s)
		}
		b.Reset()
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		runes := []rune(line)
		for j, r := range runes {
			b.WriteRune(r)
			end := j+1 == len(runes) || unicode.IsSpace(runes[j+1])
			if (r == '!' || r == '?' || r == '.' && !abbreviated(runes[:j])) && end {
				flush()
			}
		}
		wrapped := len(runes) >= 55 && i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" && !strings.HasPrefix(strings.TrimSpace(lines[i+1]), "-") &&
			!strings.HasPrefix(strings.TrimSpace(lines[i+1]), "•") && !strings.HasSuffix(line, ":")
		if wrapped {
			b.WriteByte(' ')
		} else {
			flush()
		}
	}
	flush()
	return out
}

// abbreviated reports that the text ends with a word or number whose full stop does not end a sentence.
func abbreviated(before []rune) bool {
	i := len(before)
	for i > 0 && (unicode.IsLetter(before[i-1]) || unicode.IsDigit(before[i-1])) {
		i--
	}
	w := string(before[i:])
	if w == "" {
		return false
	}
	last := []rune(w)[len([]rune(w))-1]
	return len([]rune(w)) == 1 || short[w] || unicode.IsDigit(last) && len(w) <= 2
}

var (
	germanWords  = regexp.MustCompile(`(?i)\b(und|der|die|das|wir|sie|ihre|ihren|ihr|du|dich|dir|deine|deiner|ist|nicht|für|mit|bei|uns|eine|einen|zu|wird|haben|bitte|danke|gern|gerne|hallo|zum|zur|auf|als|im)\b`)
	englishWords = regexp.MustCompile(`(?i)\b(and|the|we|you|your|is|not|for|with|at|us|our|a|to|will|have|please|thanks|thank|hello|dear|of|in|on|this|that|be|are)\b`)
	informalRx   = regexp.MustCompile(`(?i)\b(du|dich|dir|dein|deine|deinen|deiner|deinem|deines)\b`)
	formalRx     = regexp.MustCompile(`\b(Sie|Ihnen|Ihre|Ihren|Ihrer|Ihrem|Ihr)\b`)
)

// language tells German from English by the small words.
func language(text string) string {
	if len(germanWords.FindAllString(text, 400)) >= len(englishWords.FindAllString(text, 400)) {
		return "de"
	}
	return "en"
}

func informal(lang, text string) bool {
	return lang == "de" && len(informalRx.FindAllString(text, 50)) > len(formalRx.FindAllString(text, 50))
}
