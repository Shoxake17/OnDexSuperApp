package listings

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// VacancyAttrs — job.vacancy kategoriyasiga xos maydonlar.
type VacancyAttrs struct {
	Employment   string   `json:"employment"`
	Experience   string   `json:"experience"`
	Company      string   `json:"company,omitempty"`
	Schedule     string   `json:"schedule,omitempty"`
	Requirements []string `json:"requirements,omitempty"`
	Benefits     []string `json:"benefits,omitempty"`
}

// ResumeAttrs — job.resume kategoriyasiga xos maydonlar.
type ResumeAttrs struct {
	Employment []string `json:"employment"`
	Experience string   `json:"experience"`
	Position   string   `json:"position,omitempty"`
	Skills     []string `json:"skills,omitempty"`
	Education  string   `json:"education,omitempty"`
	Languages  []string `json:"languages,omitempty"`
}

var (
	validEmployment = map[string]struct{}{
		"full":    {},
		"part":    {},
		"remote":  {},
		"shift":   {},
		"project": {},
	}
	validExperience = map[string]struct{}{
		"none": {},
		"1-3":  {},
		"3-6":  {},
		"6+":   {},
	}
	validEducation = map[string]struct{}{
		"secondary":  {},
		"vocational": {},
		"bachelor":   {},
		"master":     {},
		"other":      {},
	}
)

const (
	maxCompany     = 120
	maxSchedule    = 60
	maxListItems   = 20
	maxListItemLen = 200

	maxResumeEmployment  = 5
	maxResumeSkills      = 30
	maxResumeSkillLen    = 60
	maxResumeLanguages   = 10
	maxResumeLanguageLen = 40
	maxResumePosition    = 120
)

// ValidateAttrs — kategoriyaga xos maydonlarni tekshiradi va KANONIK JSON qaytaradi
// (bo'shliqlar kesilgan, maydonlar tartibi barqaror). Noma'lum kategoriya yoki xato — ErrInvalid.
func ValidateAttrs(cat Category, raw json.RawMessage) (json.RawMessage, error) {
	if !cat.Valid() {
		return nil, ErrInvalid
	}

	switch cat {
	case CatJobVacancy:
		return validateVacancyAttrs(raw)
	case CatJobResume:
		return validateResumeAttrs(raw)
	default:
		return nil, ErrInvalid
	}
}

func validateVacancyAttrs(raw json.RawMessage) (json.RawMessage, error) {
	var v VacancyAttrs
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return nil, ErrInvalid
	}
	// Qo'shimcha ma'lumot (trailing data) rad etiladi: faqat bitta JSON obyekt bo'lishi kerak.
	if err := dec.Decode(&json.RawMessage{}); err != io.EOF {
		return nil, ErrInvalid
	}

	v.Employment = strings.TrimSpace(v.Employment)
	if _, ok := validEmployment[v.Employment]; !ok {
		return nil, ErrInvalid
	}

	v.Experience = strings.TrimSpace(v.Experience)
	if _, ok := validExperience[v.Experience]; !ok {
		return nil, ErrInvalid
	}

	v.Company = strings.TrimSpace(v.Company)
	if v.Company != "" && utf8.RuneCountInString(v.Company) > maxCompany {
		return nil, ErrInvalid
	}

	v.Schedule = strings.TrimSpace(v.Schedule)
	if v.Schedule != "" && utf8.RuneCountInString(v.Schedule) > maxSchedule {
		return nil, ErrInvalid
	}

	if len(v.Requirements) > maxListItems {
		return nil, ErrInvalid
	}
	for i, r := range v.Requirements {
		v.Requirements[i] = strings.TrimSpace(r)
		if v.Requirements[i] == "" || utf8.RuneCountInString(v.Requirements[i]) > maxListItemLen {
			return nil, ErrInvalid
		}
	}

	if len(v.Benefits) > maxListItems {
		return nil, ErrInvalid
	}
	for i, b := range v.Benefits {
		v.Benefits[i] = strings.TrimSpace(b)
		if v.Benefits[i] == "" || utf8.RuneCountInString(v.Benefits[i]) > maxListItemLen {
			return nil, ErrInvalid
		}
	}

	out, err := json.Marshal(v)
	if err != nil {
		return nil, ErrInvalid
	}
	return out, nil
}

func validateResumeAttrs(raw json.RawMessage) (json.RawMessage, error) {
	var r ResumeAttrs
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, ErrInvalid
	}
	if err := dec.Decode(&json.RawMessage{}); err != io.EOF {
		return nil, ErrInvalid
	}

	if len(r.Employment) < 1 || len(r.Employment) > maxResumeEmployment {
		return nil, ErrInvalid
	}
	seen := make(map[string]struct{}, len(r.Employment))
	for i, e := range r.Employment {
		r.Employment[i] = strings.TrimSpace(e)
		if r.Employment[i] == "" {
			return nil, ErrInvalid
		}
		if _, ok := validEmployment[r.Employment[i]]; !ok {
			return nil, ErrInvalid
		}
		if _, dup := seen[r.Employment[i]]; dup {
			return nil, ErrInvalid
		}
		seen[r.Employment[i]] = struct{}{}
	}

	r.Experience = strings.TrimSpace(r.Experience)
	if _, ok := validExperience[r.Experience]; !ok {
		return nil, ErrInvalid
	}

	r.Position = strings.TrimSpace(r.Position)
	if r.Position != "" && utf8.RuneCountInString(r.Position) > maxResumePosition {
		return nil, ErrInvalid
	}

	if len(r.Skills) > maxResumeSkills {
		return nil, ErrInvalid
	}
	for i, s := range r.Skills {
		r.Skills[i] = strings.TrimSpace(s)
		if r.Skills[i] == "" || utf8.RuneCountInString(r.Skills[i]) > maxResumeSkillLen {
			return nil, ErrInvalid
		}
	}

	r.Education = strings.TrimSpace(r.Education)
	if r.Education != "" {
		if _, ok := validEducation[r.Education]; !ok {
			return nil, ErrInvalid
		}
	}

	if len(r.Languages) > maxResumeLanguages {
		return nil, ErrInvalid
	}
	for i, l := range r.Languages {
		r.Languages[i] = strings.TrimSpace(l)
		if r.Languages[i] == "" || utf8.RuneCountInString(r.Languages[i]) > maxResumeLanguageLen {
			return nil, ErrInvalid
		}
	}

	out, err := json.Marshal(r)
	if err != nil {
		return nil, ErrInvalid
	}
	return out, nil
}
