package cvimport

import (
	"context"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/profile"
)

// Source reads the lines of a document (Extractor in production).
type Source interface {
	Read(ctx context.Context, mime string, data []byte) (Layout, error)
}

// Importer fills a profile from one of the user's documents.
type Importer struct {
	docs     *profile.Documents
	profiles *profile.Service
	stations *profile.Stations
	source   Source
	now      func() time.Time
}

// NewImporter wires the import.
func NewImporter(docs *profile.Documents, profiles *profile.Service, stations *profile.Stations, source Source) *Importer {
	return &Importer{docs: docs, profiles: profiles, stations: stations, source: source, now: time.Now}
}

// Read reads a CV that is not stored, such as the one a visitor shows before there is an account.
func (i *Importer) Read(ctx context.Context, mime string, data []byte) (ParsedCV, error) {
	if mime != profile.MimePDF && mime != profile.MimeDOCX {
		return ParsedCV{}, profile.ErrFileType
	}
	layout, err := i.source.Read(ctx, mime, data)
	if err != nil {
		return ParsedCV{}, err
	}
	return parse(layout, i.now()), nil
}

// Extract extracts structured profile and career station data from a document without modifying the database.
func (i *Importer) Extract(ctx context.Context, userID, docID uuid.UUID) (ParsedCV, error) {
	d, data, err := i.docs.Read(ctx, userID, docID)
	if err != nil {
		return ParsedCV{}, err
	}
	return i.Read(ctx, d.Mime, data)
}

// Import reads the document, finds what the heuristics can and stores it in the empty fields of the profile
// and adds career stations if none exist yet. Nothing the user entered is changed. It returns what it read
// and whether anything was filled.
func (i *Importer) Import(ctx context.Context, userID, docID uuid.UUID) (ParsedCV, bool, error) {
	parsed, err := i.Extract(ctx, userID, docID)
	if err != nil {
		return ParsedCV{}, false, err
	}
	snap, err := i.profiles.Get(ctx, userID)
	if err != nil {
		return ParsedCV{}, false, err
	}
	merged := Merge(snap.Profile, parsed.Profile)
	changed := !reflect.DeepEqual(merged, snap.Profile)
	if changed {
		// Heuristics can find odd values; drop what the schema refuses instead of failing the whole import.
		merged = dropInvalid(merged, snap.Profile)
		if err := i.profiles.SaveProfile(ctx, userID, merged, snap.Version); err != nil {
			return ParsedCV{}, false, err
		}
	}
	if i.stations != nil {
		exps, err := i.stations.WorkExperiences(ctx, userID)
		if err == nil && len(exps) == 0 && len(parsed.Experiences) > 0 {
			for _, exp := range parsed.Experiences {
				if _, err := i.stations.SaveWorkExperience(ctx, userID, exp); err != nil {
					return ParsedCV{}, false, err
				}
			}
			changed = true
		}
		edus, err := i.stations.Educations(ctx, userID)
		if err == nil && len(edus) == 0 && len(parsed.Educations) > 0 {
			for _, edu := range parsed.Educations {
				if _, err := i.stations.SaveEducation(ctx, userID, edu); err != nil {
					return ParsedCV{}, false, err
				}
			}
			changed = true
		}
	}
	return parsed, changed, nil
}

// dropInvalid resets fields that fail validation to the user's value.
func dropInvalid(p, before profile.Profile) profile.Profile {
	for _, e := range p.Validate() {
		switch e.Field {
		case "email":
			p.Personal.Email = before.Personal.Email
		case "phone":
			p.Personal.Phone = before.Personal.Phone
		case "street":
			p.Personal.Street = before.Personal.Street
		case "city":
			p.Personal.City = before.Personal.City
		case "country":
			p.Personal.Country = before.Personal.Country
		case "birth_date":
			p.Personal.BirthDate = before.Personal.BirthDate
		case "nationality":
			p.Personal.Nationality = before.Personal.Nationality
		case "postal_code":
			p.Personal.PostalCode = before.Personal.PostalCode
		case "linkedin":
			p.Personal.LinkedIn = before.Personal.LinkedIn
		case "github":
			p.Personal.GitHub = before.Personal.GitHub
		case "website":
			p.Personal.Website = before.Personal.Website
		case "summary":
			p.Summary = before.Summary
		case "skills":
			p.Skills = before.Skills
		case "certifications":
			p.Certifications = before.Certifications
		case "languages":
			p.Languages = before.Languages
		default:
			return before
		}
	}
	return p
}
