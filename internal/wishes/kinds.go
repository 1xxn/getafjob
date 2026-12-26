package wishes

import (
	"regexp"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/jobkind"
)

func rx(s string) *regexp.Regexp { return regexp.MustCompile(`\b(?:` + s + `)\b`) }

// kindRules are the words people use for a sort of employer or job, on folded text.
var kindRules = []struct {
	kind jobkind.Kind
	ask  *regexp.Regexp
}{
	{jobkind.TempWork, rx(`zeitarbeit\w*|leiharbeit\w*|arbeitnehmerueberlass\w*|anue|personaldienstleist\w*|personalvermittl\w*|headhunter\w*|recruiting ?(agenc\w+|firm\w*|agentur\w*)|recruiters?|staffing( agenc\w+| firms?)?|temp(orary)?[ -]?(work|agenc\w+|employment|staffing)|body ?leas\w+|body ?shop\w*|vermittler`)},
	{jobkind.Consulting, rx(`(unternehmens|it-?|it )?beratung(en|sfirm\w*|sunternehmen|shaeus\w*)?|berater\w*|consult(ing|anc\w+|ants?)( firms?| compan\w+| jobs?)?|systemhaeus\w*|systemhaus|systemintegrator\w*|dienstleister|kundenprojekte?n?|client projects?`)},
	{jobkind.Agency, rx(`(werbe|digital|web|internet|marketing|kreativ|online)?-?agentur(en)?|(advertising|digital|web|marketing|creative) agenc\w+|agenc(y|ies)`)},
	{jobkind.Defense, rx(`ruestung\w*|waffen\w*|militaer\w*|bundeswehr|verteidigung\w*|defen[cs]e( industry| sector| compan\w+)?|military|weapons?|arms( industry)?`)},
	{jobkind.Finance, rx(`banke?n?|grossbanken|sparkassen?|versicherung(en|sfirm\w*|skonzern\w*)?|versicherer\w*|finanz(branche|sektor|firm\w*|dienstleist\w*|industrie)|fintechs?|banks?|banking|insur(ance|ers?)( compan\w+)?|financ(e|ial) (services|sector|industry|compan\w+)`)},
	{jobkind.Gambling, rx(`gluecksspiel\w*|casinos?|kasinos?|sportwetten|wettanbieter|wetten|gambling|betting|i ?gaming|lotter\w+`)},
	{jobkind.Crypto, rx(`krypto\w*|crypto(currenc\w+)?s?|blockchains?|web ?3|bitcoin|nfts?|defi`)},
	{jobkind.Public, rx(`behoerden?|oeffentliche[rnm]? dienst|oeffentliche[rnm]? (hand|sektor|verwaltung)|aemter|(public|government) (sector|administration|service|jobs?)|government|authorit\w+`)},
	{jobkind.Startup, rx(`start ?ups?|start-ups?|early stage( compan\w+)?`)},
	{jobkind.OnCall, rx(`(ruf)?bereitschaft\w*|on ?-?call( duty| rotation)?|pager( duty)?|nachteinsaetze?`)},
	{jobkind.Shifts, rx(`schicht(en|arbeit|dienst\w*)?|wechselschicht|nachtschicht\w*|nachtarbeit|wochenendarbeit|shifts?( work)?|night (shifts?|work)|weekend work`)},
	{jobkind.Lead, rx(`fuehrungs(rolle\w*|verantwortung|position\w*|kraft)|personalverantwortung|leitungs\w+|teamleit\w+|(people )?management( roles?| positions?)?|manag(?:e|ing) (?:people|teams?)|people lead\w*|lead(ership)? (roles?|positions?)|(team )?leads?`)},
	{jobkind.Student, rx(`werkstudent\w*|praktik\w+|ausbildung(en|splaetze?)?|azubis?|duales? studium|trainee\w*|(student|working student|trainee) ?(jobs?|roles?|positions?)?|intern(ship)?s?|apprentice\w*|minijobs?`)},
}

// plain folds a text and keeps words only.
func plain(s string) string {
	return strings.Join(strings.FieldsFunc(fold(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), " ")
}
