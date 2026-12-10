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
)

const (
	maxCompany     = 120
	maxSchedule    = 60
	maxListItems   = 20
	maxListItemLen = 200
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
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, ErrInvalid
		}
		if obj == nil {
			return nil, ErrInvalid
		}
		return raw, nil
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
