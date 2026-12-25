package documents

import "github.com/1xxn/getafjob/internal/platform/prose"

// The wordings of the letters. A pattern counts only when all its places have a value; places with a question mark are
// conditions. "[Sie|ihr]" is the formal and the informal address.

var openings = map[string][]string{
	prose.English: {
		"I am applying for {position} {at}.",
		"I would like to work for {company} as {a role}.",
		"Please consider me for {position} {at}.",
		"I read your posting for {position} {at} and would like to apply.",
		"{?close}{?now}{Position} {at} is close to the work I do now, so I am applying.",
		"I have {years} years of professional experience and would like to join {company} as {a role}.",
		"I am writing to apply for {position} {at}.",
		"{Company} is hiring {a role}, and I would like to apply.",
	},
	prose.German: {
		"Ich bewerbe mich {at} um {position}.",
		"{?person}Ich möchte gern als {role} {at} arbeiten und bewerbe mich um die Stelle.",
		"{?person}Ich habe [Ihre|eure] Anzeige gelesen und bewerbe mich als {role} {at}.",
		"Mich interessiert {position} {at}, deshalb bewerbe ich mich.",
		"{?close}{?now}Was [Sie|ihr] in der Anzeige für {position} [beschreiben|beschreibt], ist nah an meiner jetzigen Arbeit. Deshalb bewerbe ich mich {at}.",
		"Mit diesem Schreiben bewerbe ich mich um {position} {at}.",
		"{?person}Ich bringe {years} Jahre Berufserfahrung mit und bewerbe mich als {role} {at}.",
		"Ich möchte mich {at} um {position} bewerben.",
	},
}

// plainOpenings are for postings that do not name the company.
var plainOpenings = map[string][]string{
	prose.English: {
		"I am applying for {position} you advertise.",
		"I read your posting for {position} and would like to apply.",
		"Please consider me for {position}.",
		"I am writing to apply for {position}.",
		"{?person}You are looking for {a role}, and I would like to apply.",
		"I am interested in {position} and would like to apply.",
	},
	prose.German: {
		"Ich bewerbe mich um {position}.",
		"Ich habe [Ihre|eure] Anzeige gelesen und bewerbe mich um {position}.",
		"Mich interessiert {position}, deshalb bewerbe ich mich.",
		"Mit diesem Schreiben bewerbe ich mich um {position}.",
		"Ich möchte mich um {position} bewerben.",
		"{?person}Ich bringe {years} Jahre Berufserfahrung mit und bewerbe mich als {role}.",
	},
}

var situations = map[string][]string{
	prose.English: {
		"{?now}I have worked as {a title} {at employer} since {since}.",
		"{?now}Since {since} I have been {a title} {at employer}.",
		"{?now}At the moment I work as {a title} {at employer}, where I started in {since}.",
		"{?now}I have {years} years of professional experience and work as {a title} {at employer}.",
		"{?now}I currently work as {a title} {at employer}.",
		"{?now}My current job is {title} {at employer}.",
		"{?now}{?untitled}I have worked {at employer} since {since}.",
		"{?past}Most recently I worked as {a title} {at employer}.",
		"{?past}Until {until} I was {a title} {at employer}.",
		"{?past}From {from} to {until} I worked as {a title} {at employer}.",
		"{?past}My last job was {title} {at employer}.",
		"{?past}I have {years} years of professional experience, most recently as {a title} {at employer}.",
		"{?past}{?untitled}I last worked {at employer}.",
	},
	prose.German: {
		"{?now}Seit {since} arbeite ich als {title} {at employer}.",
		"{?now}Zurzeit arbeite ich als {title} {at employer}.",
		"{?now}Ich bin seit {since} {title} {at employer}.",
		"{?now}{At employer} arbeite ich seit {since} als {title}.",
		"{?now}Ich habe {years} Jahre Berufserfahrung und arbeite zurzeit als {title} {at employer}.",
		"{?now}Im Moment bin ich {title} {at employer}.",
		"{?past}Zuletzt habe ich als {title} {at employer} gearbeitet.",
		"{?past}Bis {until} war ich {title} {at employer}.",
		"{?past}Von {from} bis {until} habe ich als {title} {at employer} gearbeitet.",
		"{?past}Zuletzt war ich {title} {at employer}.",
		"{?past}Ich habe {years} Jahre Berufserfahrung, zuletzt als {title} {at employer}.",
		"{?past}Meine letzte Stelle war {title} {at employer}.",
	},
}

// longs say how many years they have worked with one or two skills.
var longs = map[string][]string{
	prose.English: {
		"{?steady}I have worked with {A} for {n} years and with {B} for {m}.",
		"{?steady}{?one}I have worked with {A} for {n} years.",
		"{?steady}{?one}You ask for {A}, which I have worked with for {n} years.",
		"I have {n} years of experience with {A} and {m} with {B}.",
		"{?one}I have {n} years of experience with {A}.",
		"I have used {A} for {n} years and {B} for {m}.",
		"{?one}I have used {A} for {n} years.",
		"You ask for {A} and {B}. I have {n} years of experience with the first and {m} with the second.",
	},
	prose.German: {
		"{?steady}Mit {A} arbeite ich seit {n} Jahren, mit {B} seit {m}.",
		"{?steady}{?one}Mit {A} arbeite ich seit {n} Jahren.",
		"{?steady}{?one}[Sie suchen|Ihr sucht] Erfahrung mit {A}. Damit arbeite ich seit {n} Jahren.",
		"Mit {A} habe ich insgesamt {n} Jahre gearbeitet, mit {B} {m}.",
		"{?one}Mit {A} habe ich insgesamt {n} Jahre gearbeitet.",
		"Meine Erfahrung mit {A} umfasst {n} Jahre, die mit {B} {m}.",
		"{?one}Meine Erfahrung mit {A} umfasst {n} Jahre.",
	},
}

// mores name further skills of the posting: used at work, or only listed in the profile.
var mores = map[string][]string{
	prose.English: {
		"{?then}I have also worked with {used}.",
		"{?then}{?several}{used} are part of my work experience as well.",
		"{?then}{?single}{used} is part of my work experience as well.",
		"{?first}Of what you ask for, I have worked with {used}.",
		"{?first}You ask for {used}, which I know from my work.",
		"{?then}I also know {listed}.",
		"{?then}{?several}{listed} are among my skills too.",
		"{?then}{?single}{listed} is among my skills too.",
		"{?first}Your posting also names {listed}, which I am familiar with.",
		"{?first}Of the skills you ask for, I bring {listed}.",
	},
	prose.German: {
		"{?then}Auch mit {used} habe ich gearbeitet.",
		"{?then}{used} kenne ich ebenfalls aus meiner Arbeit.",
		"{?then}Dazu kommt Erfahrung mit {used}.",
		"{?first}Von dem, was [Sie suchen|ihr sucht], kenne ich {used} aus der eigenen Arbeit.",
		"{?first}[Sie suchen|Ihr sucht] Erfahrung mit {used}. Damit habe ich gearbeitet.",
		"{?then}Auch mit {listed} kenne ich mich aus.",
		"{?then}Kenntnisse in {listed} bringe ich ebenfalls mit.",
		"{?first}Von den Kenntnissen, die [Sie suchen|ihr sucht], bringe ich {listed} mit.",
		"{?first}[Ihre|Eure] Anzeige nennt auch {listed}. Damit kenne ich mich aus.",
	},
}

// fields are for a business they know from an employer.
var fields = map[string][]string{
	prose.English: {
		"I know {field} from my work {there}.",
		"The field is not new to me, I know {field} from my work {there}.",
		"I also know the field, {field}, from my work {there}.",
	},
	prose.German: {
		"Das Thema {field} kenne ich aus meiner Arbeit {there}.",
		"Mit dem Thema {field} hatte ich schon {there} zu tun.",
		"Das Umfeld ist mir vertraut, das Thema {field} kenne ich aus der Arbeit {there}.",
	},
}

var schools = map[string][]string{
	prose.English: {
		"{?still}I am still studying ({what}, {school}).",
		"{?still}At the moment I study at {school} ({what}).",
		"{?study}I completed my degree ({what}, {school}) in {end}.",
		"{?study}In {end} I finished my studies at {school} ({what}).",
		"{?training}I completed my training ({what}, {school}) in {end}.",
		"{?training}In {end} I finished my training at {school} ({what}).",
	},
	prose.German: {
		"{?still}{?study}Zurzeit studiere ich noch ({what}, {school}).",
		"{?still}{?training}Zurzeit bin ich noch in der Ausbildung ({what}, {school}).",
		"{?study}Mein Studium ({what}, {school}) habe ich {end} abgeschlossen.",
		"{?study}{end} habe ich mein Studium abgeschlossen ({what}, {school}).",
		"{?training}Meine Ausbildung ({what}, {school}) habe ich {end} abgeschlossen.",
		"{?training}{end} habe ich meine Ausbildung abgeschlossen ({what}, {school}).",
	},
}

var certificates = map[string][]string{
	prose.English: {
		"I also hold a certificate: {certificate}.",
		"My certificate for this: {certificate}.",
	},
	prose.German: {
		"Ein passendes Zertifikat habe ich auch: {certificate}.",
		"Mein Zertifikat dazu: {certificate}.",
	},
}

var closings = map[string][]string{
	prose.English: {
		"I would be glad to tell you more in an interview.",
		"I look forward to hearing from you.",
		"I am happy to answer your questions in a call.",
		"If my experience fits what you need, I would be glad to talk.",
		"I would like to hear more about the team and the work in a conversation.",
		"I would be happy to go into detail in an interview.",
		"Thank you for reading my application. I look forward to your reply.",
	},
	prose.German: {
		"Gern erzähle ich [Ihnen|euch] in einem Gespräch mehr.",
		"Über eine Einladung zum Gespräch freue ich mich.",
		"Ich freue mich auf [Ihre|eure] Rückmeldung.",
		"Mehr zu meiner Arbeit erzähle ich gern persönlich.",
		"Gern beantworte ich [Ihre|eure] Fragen in einem Gespräch.",
		"Wenn meine Erfahrung zu [Ihrer|eurer] Stelle passt, freue ich mich auf ein Gespräch.",
		"In einem Gespräch würde ich gern mehr über die Aufgaben und das Team erfahren.",
	},
}
