package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Forms in other languages than English and German ask for the same few things. The lexicon knows the words of each
// subject in ten languages and turns such a question into the English one the rules know; the answer goes back in the
// language of the form. A question with more in it than its subject stays as it is.

// tongue is a language of the lexicon: how it writes yes and no, the units of a notice period (one, many), a yearly
// gross salary, "now", a date, and the countries a user of getafjob mostly lives in.
type tongue struct {
	yes, no, now, gross string
	day, week, month    [2]string
	date                string // layout of time.Format
	home                [3]string
}

var lexiconTongues = map[string]tongue{
	"fr": {"Oui", "Non", "immédiatement", "brut par an", [2]string{"jour", "jours"}, [2]string{"semaine", "semaines"}, [2]string{"mois", "mois"}, "02/01/2006", [3]string{"Allemagne", "Autriche", "Suisse"}},
	"es": {"Sí", "No", "de inmediato", "brutos al año", [2]string{"día", "días"}, [2]string{"semana", "semanas"}, [2]string{"mes", "meses"}, "02/01/2006", [3]string{"Alemania", "Austria", "Suiza"}},
	"it": {"Sì", "No", "subito", "lordi all'anno", [2]string{"giorno", "giorni"}, [2]string{"settimana", "settimane"}, [2]string{"mese", "mesi"}, "02/01/2006", [3]string{"Germania", "Austria", "Svizzera"}},
	"pt": {"Sim", "Não", "imediatamente", "brutos por ano", [2]string{"dia", "dias"}, [2]string{"semana", "semanas"}, [2]string{"mês", "meses"}, "02/01/2006", [3]string{"Alemanha", "Áustria", "Suíça"}},
	"nl": {"Ja", "Nee", "per direct", "bruto per jaar", [2]string{"dag", "dagen"}, [2]string{"week", "weken"}, [2]string{"maand", "maanden"}, "02-01-2006", [3]string{"Duitsland", "Oostenrijk", "Zwitserland"}},
	"sv": {"Ja", "Nej", "omgående", "brutto per år", [2]string{"dag", "dagar"}, [2]string{"vecka", "veckor"}, [2]string{"månad", "månader"}, "2006-01-02", [3]string{"Tyskland", "Österrike", "Schweiz"}},
	"da": {"Ja", "Nej", "straks", "brutto om året", [2]string{"dag", "dage"}, [2]string{"uge", "uger"}, [2]string{"måned", "måneder"}, "02.01.2006", [3]string{"Tyskland", "Østrig", "Schweiz"}},
	"no": {"Ja", "Nei", "umiddelbart", "brutto per år", [2]string{"dag", "dager"}, [2]string{"uke", "uker"}, [2]string{"måned", "måneder"}, "02.01.2006", [3]string{"Tyskland", "Østerrike", "Sveits"}},
	"pl": {"Tak", "Nie", "od zaraz", "brutto rocznie", [2]string{"dzień", "dni"}, [2]string{"tydzień", "tygodnie"}, [2]string{"miesiąc", "miesiące"}, "02.01.2006", [3]string{"Niemcy", "Austria", "Szwajcaria"}},
	"ro": {"Da", "Nu", "imediat", "brut pe an", [2]string{"zi", "zile"}, [2]string{"săptămână", "săptămâni"}, [2]string{"lună", "luni"}, "02.01.2006", [3]string{"Germania", "Austria", "Elveția"}},
}

// subjectIn is one subject in one language: the words of the question, normalized (no accents, "ø" is "o").
type subjectIn struct{ lang, rx string }

// lexicon lists the subjects with their English question; %C stands for the country the original names.
var lexicon = []struct {
	ask   string
	words []subjectIn
	rxs   []*regexp.Regexp
}{
	// Needing help and having the right are opposite questions, so the need comes first.
	{ask: "Will you require visa sponsorship to work in %C?", words: []subjectIn{
		{"fr", `\b(besoin|necessit\w+|requi\w+) .{0,40}\b(visa|parrainage|sponsor\w*|titre de sejour)\b`}, {"es", `\b(necesit\w+|requier\w+|precis\w+) .{0,40}\b(visado|visa|patrocinio|sponsor\w*|permiso de trabajo)\b`},
		{"it", `\b(bisogno|necessit\w+|richied\w+) .{0,40}\b(visto|sponsor\w*|permesso)\b`}, {"pt", `\b(precis\w+|necessit\w+) .{0,40}\b(visto|patrocinio|sponsor\w*)\b`},
		{"nl", `\b(nodig|behoefte)\b.{0,40}\b(visum|sponsor\w*|werkvergunning)\b|\b(visum|sponsor\w*|werkvergunning) nodig\b`}, {"sv", `\bbehover .{0,40}\b(visum|visering|sponsr\w*|arbetstillstand)\b`},
		{"da", `\b(brug for|behov for|kraever) .{0,40}\b(visum|sponsor\w*|arbejdstilladelse)\b`}, {"no", `\b(trenger|behov for|krever) .{0,40}\b(visum|sponsor\w*|arbeidstillatelse)\b`},
		{"pl", `\b(potrzebuj\w+|wymaga\w*) .{0,40}\b(wizy|sponsor\w*|pozwolenia)\b`}, {"ro", `\b(nevoie|necesit\w+) .{0,40}\b(viza|sponsor\w*|permis)\b`}}},
	{ask: "Are you authorized to work in %C?", words: []subjectIn{
		{"fr", `\b(droit|autorisee?s?|autorisation|permis|habilitee?) (de |a |pour )?travail\w*\b`}, {"es", `\b(permiso|autorizacion|derecho) (de |para |a )?trabaj\w+\b|\bautorizad[oa]s? (para|a) trabajar\b`},
		{"it", `\b(diritto|permesso|autorizzat[oa]|autorizzazione) (di |a |al )?lavor\w+\b`}, {"pt", `\b(autorizacao|permissao|visto|direito|autorizad[oa]) (de |para |a )?trabalh\w+\b`},
		{"nl", `\bwerkvergunning\b|\bmag je .{0,30}\bwerken\b|\b(recht|gerechtigd|bevoegd|toegestaan) (om )?.{0,30}\bte werken\b`}, {"sv", `\barbetstillstand\b|\bratt att arbeta\b`},
		{"da", `\barbejdstilladelse\b|\bret til at arbejde\b`}, {"no", `\barbeidstillatelse\b|\brett til a arbeide\b`},
		{"pl", `\bpozwoleni\w+ na prace\b|\bpraw\w* do pracy\b|\buprawnion\w+ do pracy\b`}, {"ro", `\bdrept\w* (de |la |sa )?munc\w+\b|\bpermis de munca\b|\bautorizat\w* sa lucr\w+\b`}}},

	{ask: "What is your notice period?", words: []subjectIn{{"fr", `\bpreavis\b`}, {"es", `\bpreaviso\b`}, {"it", `\bpreavviso\b`}, {"pt", `\baviso previo\b|\bpre aviso\b`}, {"nl", `\bopzegtermijn\b`},
		{"sv", `\buppsagningstid\w*\b`}, {"da", `\bopsigelses\w*\b`}, {"no", `\boppsigelses\w*\b`}, {"pl", `\b(okres\w* )?wypowiedzenia\b`}, {"ro", `\bpreaviz\b`}}},
	{ask: "When can you start?", words: []subjectIn{
		{"fr", `\b(sous )?quel delai\b.*\bdisponible\b|\bquand\b.*\b(commenc\w+|demarr\w+|disponible|debut\w+|rejoindre)\b|\bdate (de |d )?(disponibilite|debut|entree|prise de poste|embauche)\b|\bdate\b.*\b(commenc\w+|debut\w+)\b|\b(disponible|disponibilite) (a partir|des)\b|^((quelle est )?(votre|ta) )?disponibilite$|\ba partir de quand\b`},
		{"es", `\ben cuanto tiempo\b.*\bincorporar\w*\b|\bcuando\b.*\b(empezar|comenzar|incorporar\w*|disponible|empezarias)\b|\bfecha (de |estimada de )?(incorporacion|inicio|disponibilidad)\b|\bfecha\b.*\b(empezar|comenzar|incorporar\w*)\b|\b(disponibilidad|disponible) (de |para |desde)( la)?( incorporacion| inicio| empezar)?\b`},
		{"it", `\bquando\b.*\b(iniziare|cominciare|disponibile|inizieresti)\b|\bdata (di |d )?(inizio|disponibilita)\b|\bdata\b.*\b(iniziare|cominciare)\b|\bdisponibil\w+ (a partire )?da\w*\b`},
		{"pt", `\bquando\b.*\b(comecar|iniciar|disponivel|comecarias?)\b|\bdata (de |d )?(inicio|disponibilidade)\b|\bdisponibilidade (de |para )(inicio|comecar)\b`},
		{"nl", `\b(wanneer|per wanneer|vanaf wanneer)\b.*\b(beginnen|starten|beschikbaar|start|begin)\b|\bbeschikbaar (vanaf|per)\b|\b(gewenste )?(start|ingangs|aanvangs)datum\b|^beschikbaarheid$`},
		{"sv", `\bnar\b.*\b(borja|starta|tilltrad\w*|tillganglig)\b|\b(tilltrades\w*|tilltrade|startdatum|tillganglig fran)\b`}, {"da", `\bhvornar\b.*\b(starte|begynde|tiltraed\w*|start\w*)\b|\b(startdato|tiltraedelse\w*)\b`},
		{"no", `\bnar\b.*\b(begynne|starte|tiltre|tilgjengelig)\b|\b(tiltredelse\w*|oppstart\w*)\b`}, {"pl", `\b(od )?kiedy\b.*\b(zacz\w+|rozpocz\w+|dostepn\w+|prac\w+)\b|\b(data rozpoczecia|dostepnosc)\b`},
		{"ro", `\b(de )?cand\b.*\b(incep\w+|disponibil\w*)\b|\bdata (de )?(incep\w+|disponibilitat\w+|start)\b|^disponibilitate$`}}},

	{ask: "What is your expected monthly salary?", words: salaryIn(`\b(mensuel\w*|mensuale|mensile|mensual|mensal|maand\w*|manad\w*|maned\w*|miesiecz\w*|lunar\w*|par mois|al mes|al mese|por mes|pe luna)\b`)},
	{ask: "What is your expected annual salary?", words: salaryIn("")},

	{ask: "What type of contract are you looking for?", words: []subjectIn{{"fr", `\btype (de|du) contrat\b|\bcontrat (recherche|souhaite)\b`}, {"es", `\btipo de contrato\b`}, {"it", `\btipo(logia)? di contratto\b`}, {"pt", `\btipo de contrato\b`},
		{"nl", `\b(soort|type) (contract|dienstverband)\b|\bdienstverband\b`}, {"sv", `\banstallningsform\b`}, {"da", `\bansaettelsesform\b`}, {"no", `\bansettelsesform\b`}, {"pl", `\b(rodzaj|forma|typ) (umowy|zatrudnienia)\b`}, {"ro", `\btip\w* de contract\b`}}},
	{ask: "What is your current employment status?", words: []subjectIn{{"fr", `\bsituation (professionnelle|actuelle)\b`}, {"es", `\bsituacion (laboral|profesional)\b`}, {"it", `\bsituazione (lavorativa|professionale)\b`}, {"pt", `\bsituacao (profissional|laboral)\b`},
		{"nl", `\bhuidige (werk)?situatie\b`}, {"sv", `\bnuvarande (arbets)?situation\b`}, {"da", `\bnuvaerende (job)?situation\b`}, {"no", `\bnavaerende (arbeids)?situasjon\b`}, {"pl", `\b(sytuacja|status) zawodow\w+\b`}, {"ro", `\bsituatia profesionala\b`}}},
	{ask: "Are you willing to relocate?", words: []subjectIn{{"fr", `\b(pret|prete|disposee?|envisag\w+|ouverte?|accept\w+)\b.{0,30}\b(demenager|mobilite|relocalis\w+)\b|\bmobilite geographique\b`}, {"es", `\b(dispuest[oa]|disponibilidad|disposicion)\b.{0,30}\b(mudar\w*|mudanza|reubicar\w*|traslad\w+|cambio de residencia)\b`},
		{"it", `\b(dispost[oa]|disponibil\w+)\b.{0,30}\b(trasferir\w*|trasferimento)\b`}, {"pt", `\b(dispost[oa]|disponibilidade)\b.{0,30}\b(mudar\w*|mudanca|relocar\w*)\b`}, {"nl", `\b(bereid|bereidheid)\b.{0,30}\bverhuiz\w+\b`},
		{"sv", `\bflytta\b`}, {"da", `\bvillig til at flytte\b|\bflytte (til|for)\b`}, {"no", `\bvillig til a flytte\b|\bflytte (til|for)\b`}, {"pl", `\b(gotow\w+|mozliwosc)\b.{0,30}\b(przeprowadz\w+|relokac\w+)\b`}, {"ro", `\b(dispus\w*|disponibil\w*)\b.{0,30}\b(reloc\w+|muti)\b`}}},
	{ask: "Do you have a driver's license?", words: []subjectIn{{"fr", `\bpermis (de conduire|b)\b`}, {"es", `\b(carnet|carne|permiso|licencia) de conducir\b`}, {"it", `\bpatente( di guida| b)?\b`}, {"pt", `\bcarta de conducao\b|\bcarteira de (motorista|habilitacao)\b`},
		{"nl", `\brijbewijs\b`}, {"sv", `\bkorkort\b`}, {"da", `\bkorekort\b`}, {"no", `\bforerkort\b`}, {"pl", `\bprawo jazdy\b`}, {"ro", `\bpermis (de conducere|auto)\b`}}},
	{ask: "Are you over the age of 18?", words: []subjectIn{{"fr", `\b(plus de 18 ans|au moins 18 ans|(etes vous|es tu) majeure?)\b`}, {"es", `\b(mayor de (edad|18)|al menos 18 anos)\b`}, {"it", `\b(maggiorenne|almeno 18 anni|compiuto 18)\b`}, {"pt", `\bmaior de (idade|18)\b|\bpelo menos 18 anos\b`},
		{"nl", `\b18 jaar\b|\bmeerderjarig\b`}, {"sv", `\b(over|fyllt|minst) 18( ar)?\b|\bmyndig\b`}, {"da", `\b(over|fyldt|mindst) 18( ar)?\b`}, {"no", `\b(over|fylt|minst) 18( ar)?\b`}, {"pl", `\b(ukonczon\w+ 18|pelnoletni\w*)\b`}, {"ro", `\b(peste|cel putin|implinit) 18 ani\b|\best(i|eti) major\w*\b`}}},
	{ask: "How many years of professional experience do you have?", words: []subjectIn{{"fr", `^combien d annees d experience( professionnelle)?( (avez vous|as tu|possedez vous))?$|^(nombre d )?annees d experience( professionnelle)?$`},
		{"es", `^cuantos anos de experiencia( laboral| profesional)?( (tienes|tiene))?$|^anos de experiencia( laboral| profesional)?$`}, {"it", `^quanti anni di esperienza( lavorativa| professionale)?( hai)?$|^anni di esperienza( lavorativa| professionale)?$`},
		{"pt", `^quantos anos de experiencia( profissional)?( (tens|tem|possui|voce tem))?$|^anos de experiencia( profissional)?$`}, {"nl", `^hoeveel jaar (werk ?)?ervaring( heb je| heeft u)?$|^(aantal )?jaren (werk ?)?ervaring$`},
		{"sv", `^hur manga ars (arbetslivs|yrkes)?erfarenhet( har du)?$|^antal ars (arbetslivs|yrkes)?erfarenhet$`}, {"da", `^hvor mange ars (erhvervs)?erfaring( har du)?$`}, {"no", `^hvor mange ars (arbeids|yrkes)?erfaring( har du)?$`},
		{"pl", `^ile lat doswiadczenia( zawodowego)?( (masz|posiadasz))?$|^lata doswiadczenia( zawodowego)?$`}, {"ro", `^cati ani de experienta( profesionala)?( (ai|aveti))?$|^ani de experienta( profesionala)?$`}}},
	{ask: "How many years of relevant experience do you have?", words: []subjectIn{{"fr", `\bannees d experience\b.{0,60}\b(similaire|equivalent|pertinente)\b`}, {"es", `\banos de experiencia\b.{0,60}\b(similar\w*|relevante|equivalente)\b`},
		{"it", `\banni di esperienza\b.{0,60}\b(simil\w+|rilevante|analog\w+)\b`}, {"nl", `\bjaar relevante (werk ?)?ervaring\b`}, {"pt", `\banos de experiencia\b.{0,60}\b(similar\w*|relevante)\b`}, {"sv", `\bars relevant (arbetslivs|yrkes)?erfarenhet\b`},
		{"da", `\bars relevant (erhvervs)?erfaring\b`}, {"no", `\bars relevant (arbeids|yrkes)?erfaring\b`}, {"pl", `\blat doswiadczenia na podobnym\b`}, {"ro", `\bani de experienta (relevanta|similara)\b`}}},

	{ask: "How did you hear about us?", words: []subjectIn{
		{"fr", `\b(comment|ou|d ou|par quel \w+)\b.*\b(connu|entendu|decouvert|trouve\w*|vu|connaissance|connaissez)\b`}, {"es", `\b(como|donde|a traves de que|por que medio)\b.*\b(enter\w+|conoc\w+|encontr\w+|sup\w+|viste|has visto|conocido)\b`},
		{"it", `\b(come|dove|tramite quale)\b.*\b(conosciuto|sentito|trovato|saputo|visto|scoperto)\b`}, {"pt", `\b(como|onde|atraves de que)\b.*\b(soub\w+|conhec\w+|encontr\w+|viu|viste|ficou|descobri\w+)\b`},
		{"nl", `\b(hoe|waar|via welk\w* \w+)\b.*\b(gevonden|gehoord|terechtgekomen|gezien|gekomen|vernomen)\b`}, {"sv", `\b(hur|var)\b.*\b(hittade|horde|sag|fick)\b.*\b(oss|tjansten|jobbet|annonsen|foretaget)\b`},
		{"da", `\b(hvor|hvordan)\b.*\b(horte|sa|saa|fandt|hort|fundet)\b`}, {"no", `\b(hvor|hvordan)\b.*\b(horte|sa|fant|hort|funnet)\b`}, {"pl", `\b(skad|jak|gdzie)\b.*\b(dowiedzial\w*|znalaz\w*|trafil\w*|slyszal\w*)\b`},
		{"ro", `\b(de unde|cum|unde)\b.*\b(aflat|gasit|auzit|vazut)\b`}}},

	{ask: workedHere, words: []subjectIn{{"fr", `\bdeja (travaille|ete (employee?|salariee?))\b`}, {"es", `\b(has|ha) trabajado\b|\btrabajaste\b`}, {"it", `\blavorato\b`}, {"pt", `\btrabalh(ou|aste|ado)\b`}, {"nl", `\bgewerkt\b`}, {"sv", `\b(arbetat|jobbat)\b`},
		{"da", `\barbejdet\b`}, {"no", `\b(jobbet|arbeidet)\b`}, {"pl", `\bpracowal\w*\b`}, {"ro", `\blucrat\b`}}},
	{ask: "Were you referred by one of our employees?", words: []subjectIn{{"fr", `\b(coopt\w*|recommand\w*|parrain\w*)\b.*\b(employe\w*|collaborat\w*|salarie\w*)\b`}, {"es", `\b(referid\w+|recomendad\w+)\b.*\b(emplead\w+|colaborador\w*)\b`},
		{"it", `\b(segnalat\w+|raccomandat\w+)\b.*\bdipendent\w+\b`}, {"nl", `\b(aanbevolen|doorverwezen|aangedragen)\b.*\b(medewerker\w*|collega\w*)\b`}}},
	{ask: "Which languages do you speak?", words: []subjectIn{{"fr", `\bquelles langues\b|\blangues parlees\b`}, {"es", `\bque idiomas\b|^idiomas$`}, {"it", `\bquali lingue\b|\blingue (parlate|conosciute)\b`}, {"pt", `\b(que|quais) (linguas|idiomas)\b`}, {"nl", `\bwelke talen\b`},
		{"sv", `\bvilka sprak\b`}, {"da", `\bhvilke sprog\b`}, {"no", `\bhvilke sprak\b`}, {"pl", `\b(jakie|jakimi) jezyk\w+\b`}, {"ro", `\bce limbi\b`}}},
	{ask: "Which country do you live in?", words: []subjectIn{{"fr", `^pays$|\bpays (actuel )?de residence\b|\bquel pays\b.*\b(habit\w+|resid\w+|viv\w+|etes vous)\b`}, {"es", `^pais$|\bpais (actual )?de residencia\b|\bque pais\b.*\b(viv\w+|resid\w+|encuentras)\b`},
		{"it", `^paese$|\bpaese di residenza\b|\bquale paese\b.*\b(viv\w+|risied\w+|abit\w+)\b`}, {"pt", `^pais$|\bpais de residencia\b|\bque pais\b.*\b(viv\w+|mora\w*|resid\w+)\b`}, {"nl", `^land$|\bland van (verblijf|vestiging)\b|\bwelk land\b.*\bwoon\w*\b|\bwoonland\b`},
		{"sv", `\bvilket land\b.*\bbor\b|\b(bosattnings|hem)land\b`}, {"da", `\bhvilket land\b.*\bbor\b|\bbopaelsland\b`}, {"no", `\bhvilket land\b.*\bbor\b|\bbostedsland\b`}, {"pl", `^kraj$|\bkraj zamieszkania\b|\bjakim kraju\b.*\bmieszka\w+\b`},
		{"ro", `^tara$|\btara (de )?(resedint\w+|domiciliu\w*|locuint\w+)\b|\bce tara\b.*\blocui\w+\b`}}},
	{ask: "Which city do you live in?", words: []subjectIn{{"fr", `^(ville|commune)( actuelle)?( de residence)?$|\bquelle ville\b.*\b(habit\w+|resid\w+|viv\w+|etes vous)\b`}, {"es", `^(ciudad|localidad)( actual)?( de residencia)?$|\bque ciudad\b.*\b(viv\w+|resid\w+|encuentras)\b`},
		{"it", `^citta( attuale)?( di residenza)?$|\bquale citta\b.*\b(viv\w+|risied\w+|abit\w+)\b`}, {"pt", `^cidade( atual)?( de residencia)?$|\bque cidade\b.*\b(viv\w+|mora\w*|resid\w+)\b`}, {"nl", `^(woonplaats|stad|plaats)$|\bwelke (stad|plaats)\b.*\bwoon\w*\b`},
		{"sv", `^(stad|bostadsort|hemort)$|\bvilken stad\b.*\bbor\b`}, {"da", `^by$|\bhvilken by\b.*\bbor\b`}, {"no", `^(by|bosted)$|\bhvilken by\b.*\bbor\b`}, {"pl", `^(miasto|miejscowosc)( zamieszkania)?$|\bjakim miescie\b.*\bmieszka\w+\b`}, {"ro", `^(oras\w*|localitate\w*)( de resedinta)?$|\bce oras\b.*\blocui\w+\b`}}},
	{ask: "Where do you live?", words: []subjectIn{{"fr", `^ou (habit\w+|resid\w+|viv\w+|etes vous (base|situe)\w*)( tu| vous)?( actuellement)?$|^(lieu de residence|localisation actuelle)$`}, {"es", `^donde (viv\w+|resid\w+|te encuentras)( actualmente)?$|^(lugar de residencia|ubicacion( actual)?|residencia actual)$`},
		{"it", `^dove (viv\w+|abit\w+|risied\w+|ti trovi)( attualmente)?$|^(luogo di residenza|residenza( attuale)?)$`}, {"pt", `^onde (viv\w+|mora\w*|resid\w+)( atualmente)?$|^(local de residencia|localizacao atual)$`}, {"nl", `^waar (woon|woont) (je|jij|u)( momenteel| nu)?$|^huidige (locatie|woonplaats)$`},
		{"sv", `^var bor du( idag| just nu| nu)?$`}, {"da", `^hvor bor du( nu| i dag)?$|^bopael$`}, {"no", `^hvor bor du( na| i dag)?$`}, {"pl", `^gdzie (obecnie )?mieszka\w+( obecnie)?$|^miejsce zamieszkania$`}, {"ro", `^unde locui\w+( in prezent)?$|^locatia actuala$`}}},
}

const workedHere = "Have you previously worked for us?"

// oursRx is "with us" in the languages of the lexicon.
var oursRx = regexp.MustCompile(`\b(chez nous|notre (entreprise|societe|groupe)|con nosotros|nuestra (empresa|compania)|con noi|da noi|nostra azienda|connosco|conosco|nossa empresa|bij ons|ons bedrijf|hos oss|vart foretag|hos os|vores virksomhed|var bedrift|u nas|nasz\w* firm\w*|la noi|compania noastra)\b`)

// salaryIn are the words for the wanted salary; with month, only where the label also names the month.
func salaryIn(month string) []subjectIn {
	out := []subjectIn{
		{"fr", `\bpretentions?( salariales?| financieres?)?\b|\bremuneration (souhaitee|attendue|desiree|annuelle|mensuelle|brute)\b|\bsalaire \w* ?(souhaite|attendu|desire)\b|\battentes salariales\b|\bfourchette (salariale|de salaire)\b`},
		{"es", `\b(expectativas?|pretension\w*|aspiracion\w*|rango|banda)( \w+)? ?(salarial\w*|economicas?)\b|\bsalario \w* ?(deseado|esperado|pretendido)\b`},
		{"it", `\b(aspettativ\w+|richiest\w+|pretes\w+)( \w+)? (retributiv\w+|economic\w+|salarial\w+|di ral|di stipendio)\b|\bral (desiderata|attesa|richiesta)\b|\b(retribuzione|stipendio) (desiderat\w|attes\w)\b`},
		{"pt", `\b(pretens\w+|expectativ\w+|ambicao)( \w+)? ?salaria(l|is)\b|\b(salario|remuneracao) (pretendid\w|desejad\w|esperad\w)\b`},
		{"nl", `\bsalaris(verwachting\w*|indicatie|wens\w*|eis\w*)\b|\bgewenst\w* (bruto )?(jaar|maand)?salaris\b`}, {"sv", `\blone(ansprak\w*|onskemal|forvantning\w*|krav)\b|\bonskad lon\b`},
		{"da", `\blon(forventning\w*|krav|onske\w*)\b|\bonsket lon\b`}, {"no", `\blonns(forventning\w*|krav|onske\w*)\b|\bonsket lonn\b`}, {"pl", `\boczekiwan\w+ (finansow\w+|placow\w+)\b|\boczekiwane wynagrodzenie\b`},
		{"ro", `\b(asteptar\w*|pretenti\w*) .{0,12}(salarial\w*|financiar\w*)\b|\bsalari\w+ (dorit|asteptat)\b`}}
	if month == "" {
		return out
	}
	for i := range out {
		out[i].rx = `(?:` + out[i].rx + `).*` + month + `|` + month + `.*(?:` + out[i].rx + `)`
	}
	return out
}

// foreignLevel are the words with which a form in one of the languages asks how well one speaks a language, foreignAble
// the ones that ask whether.
var (
	foreignLevel = regexp.MustCompile(`\b(niveau|nivel\w*|livello|poziom\w*|niva|sprakniva|sprogniveau|sprakniva\w*|taalvaardigheid|taalniveau|hoe vaardig|hur bra|hvor god\w*|connaissances?|conocimientos?|conoscenza|kennis|kunskaper|kundskaber|kunnskaper|znajomosc\w*|cunostinte\w*|conhecimentos?|maitris\w+|dominio)\b`)
	foreignAble  = regexp.MustCompile(`\b(parlez|parles|capable|maitris\w+|hablas|habla|dominas|parli|conosci|falas?|dominas?|spreek\w*|beheers\w*|talar|taler|skriver|snakker|mowisz|znasz|vorbesti|vorbiti|couramment|fluidez|fluido|fluente\w*|vloeiend|flytande|flydende|flytende|plynnie|fluent)\b`)
	fluentAsked  = regexp.MustCompile(`\b(couramment|courant|fluidez|fluido|fluente\w*|vloeiend|flytande|flydende|flytende|plynnie|bilingue)\b`)
	// moreAskedRx marks a question with more in it than its subject.
	moreAskedRx = regexp.MustCompile(`\b(por hora|par heure|all ora|per uur|per timme|per time|presencial\w*|presentiel|hibrid\w*|in presenza|op kantoor|pourquoi|perche|por que (quieres|te|deseas)|waarom|varfor|hvorfor|dlaczego|de ce|actuel salaire|salaire actuel|salario actual|salario attuale|salario atual|huidige? salaris|nuvarande lon|nuvaerende lon|navaerende lonn|obecne wynagrodzenie|salariul actual|stage|stagiaire|alternance|practicas|tirocinio|estagio|naissance|nacimiento|nascita|nascimento|geboorte|fodsel\w*|urodzenia|nasterii|origine|origen|net|nets|netto|neto|netos|liquido|conjoint\w*|epou(x|se)|enfants|famille|parents|pareja|espos[oa]|hijos|familia|coniuge|marito|moglie|figli|famiglia|conjuge|filhos|kinderen|gezin|partner\w*|make|maka|barn|familj|aegtefaelle|ektefelle|zona|maz|dzieci|sotul|sotia|copii)\b`)
)

func init() {
	for i := range lexicon {
		for _, w := range lexicon[i].words {
			lexicon[i].rxs = append(lexicon[i].rxs, regexp.MustCompile(w.rx))
		}
	}
}

// maxForeign is the longest question in words the lexicon reads: longer ones say more than their subject.
const maxForeign = 24

// translated returns the English question for one in another language, and that language.
func translated(q Question, company string) (Question, string, bool) {
	raw := q.Label
	if ss := sentences(raw); len(ss) > 1 { // "Do you speak Dutch? This is a requirement."
		asked := slices.DeleteFunc(slices.Clone(ss), func(s string) bool { return !strings.Contains(s, "?") })
		if len(asked) != 1 {
			return q, "", false
		}
		raw = asked[0]
		for _, s := range ss {
			if strings.HasPrefix(s, "(") { // "(gross per month)"
				raw += " " + s
			}
		}
	}
	text := bare(raw)
	if n := len(strings.Fields(text)); n == 0 || n > maxForeign || moreAskedRx.MatchString(text) || inThousands.MatchString(q.Label) || len(englishRx.FindAllString(text, -1)) >= 3 {
		return q, "", false
	}
	for _, l := range lexicon {
		for i, rx := range l.rxs {
			if !rx.MatchString(text) {
				continue
			}
			ask, ok := fillIn(l.ask, raw)
			if l.ask == workedHere {
				ok = namesCompany(text, company) || oursRx.MatchString(text)
			}
			if !ok {
				return q, "", false
			}
			q.Label, q.Hint = ask, ""
			return q, l.words[i].lang, true
		}
	}
	if ks := languagesIn(text); len(ks) == 1 && len(englishRx.FindAllString(text, -1)) == 0 && len(germanRx.FindAllString(text, -1)) <= 1 {
		able, level := foreignAble.MatchString(text), foreignLevel.MatchString(text)
		name := englishName(ks[0])
		switch {
		case able && !level || able && fluentAsked.MatchString(text):
			q.Label = "Do you speak " + name + " fluently?"
		case level, len(strings.Fields(text)) == 1 && tongues[text] != "":
			q.Label = "What is your " + name + " level?"
		default:
			return q, "", false
		}
		q.Hint = ""
		return q, languageOf(text), true
	}
	return q, "", false
}

// bare is words without the German way to write umlauts: Swedish "ö" is "o" here.
func bare(s string) string { return words(noUmlauts.Replace(s)) }

var noUmlauts = strings.NewReplacer("ä", "a", "ö", "o", "ü", "u", "Ä", "A", "Ö", "O", "Ü", "U")

// fillIn puts the country a question names into its English form; without one it is about the country of the job.
func fillIn(ask, raw string) (string, bool) {
	if !strings.Contains(ask, "%C") {
		return ask, true
	}
	switch as := areasIn(raw); {
	case len(as) == 0 && len(spotsIn(raw, true)) == 0:
		return strings.ReplaceAll(ask, "%C", "the country of this job"), true
	case len(as) == 1 && as[0].code != "":
		return strings.ReplaceAll(ask, "%C", countryByCode(as[0].code).en), true
	case len(as) == 1 && as[0].letters == "E":
		return strings.ReplaceAll(ask, "%C", "the EU"), true
	}
	return "", false
}

func englishName(key string) string {
	best := ""
	for name, k := range tongues { // the English name is listed for each key; it is the one englishTongues holds
		if k == key && englishTongues[name] {
			best = name
		}
	}
	return strings.ToUpper(best[:1]) + best[1:]
}

var languageHints = []struct {
	lang string
	rx   *regexp.Regexp
}{
	{"fr", regexp.MustCompile(`\b(votre|vous|quel|quelle|est|niveau d|parlez|couramment|anglais|allemand|francais|ton|etes)\b`)}, {"es", regexp.MustCompile(`\b(cual|tu|nivel de ingles|hablas|ingles|aleman|como|es)\b`)},
	{"it", regexp.MustCompile(`\b(qual|livello|parli|inglese|tedesco|lingua|conosci|della)\b`)}, {"pt", regexp.MustCompile(`\b(qual|seu|teu|voce|falas?|nivel de ingles|alemao|portugues)\b`)}, {"nl", regexp.MustCompile(`\b(je|jouw|engels|duits|nederlandse?|spreek|beheers|taal|van)\b`)},
	{"sv", regexp.MustCompile(`\b(din|engelska|tyska|svenska|hur|talar|du)\b`)}, {"da", regexp.MustCompile(`\b(dit|engelsk|dansk|tysk|taler|godt|flydende)\b`)}, {"no", regexp.MustCompile(`\b(ditt|engelsk|norsk|snakker|flytende|godt)\b`)},
	{"pl", regexp.MustCompile(`\b(poziom|jezyka|angielskiego|mowisz|znasz|twoj)\b`)}, {"ro", regexp.MustCompile(`\b(limba|engleza|vorbesti|nivelul|de)\b`)},
}

// languageOf guesses which of the languages a text is in, by the most of its words.
func languageOf(text string) string {
	best, most := "", 0
	for _, h := range languageHints {
		if n := len(h.rx.FindAllString(text, -1)); n > most {
			best, most = h.lang, n
		}
	}
	return best
}

var (
	periodRx = regexp.MustCompile(`^(\d+(?:\.\d+)?) (day|week|month)s?$`)
	plainRxs = map[string]*regexp.Regexp{"date": regexp.MustCompile(`^\d{1,2} (January|February|March|April|May|June|July|August|September|October|November|December) \d{4}$`)}
)

// inTongue writes an English answer the way the language of the form does.
func inTongue(v, lang string) string {
	t, ok := lexiconTongues[lang]
	if !ok {
		return v
	}
	switch v {
	case "Yes":
		return t.yes
	case "No":
		return t.no
	case "immediately":
		return t.now
	}
	if m := periodRx.FindStringSubmatch(v); m != nil {
		units := map[string][2]string{"day": t.day, "week": t.week, "month": t.month}[m[2]]
		if m[1] == "1" {
			return "1 " + units[0]
		}
		if n, err := strconv.Atoi(m[1]); err == nil && lang == "pl" && m[2] != "day" && (n%10 < 2 || n%10 > 4 || n > 10 && n < 20) {
			return m[1] + " " + map[string]string{"week": "tygodni", "month": "miesięcy"}[m[2]]
		}
		return m[1] + " " + units[1]
	}
	if plainRxs["date"].MatchString(v) {
		if d, ok := parseDay(v); ok {
			return d.Format(t.date)
		}
	}
	for i, code := range []string{"DE", "AT", "CH"} {
		if v == countryByCode(code).en {
			return t.home[i]
		}
	}
	return strings.Replace(v, "gross per year", t.gross, 1)
}
