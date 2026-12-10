package listings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateAttrs(t *testing.T) {
	tests := []struct {
		name    string
		cat     Category
		raw     json.RawMessage
		want    string
		wantErr bool
	}{
		{
			name: "to'g'ri to'liq vakansiya",
			cat:  CatJobVacancy,
			raw:  json.RawMessage(`{"employment": " full ", "experience": " 1-3 ", "company": "  Mening Kompaniyam  ", "schedule": " 5/2, 9:00-18:00 ", "requirements": ["  Java  ", "  Go  "], "benefits": ["  Ovqat  ", "  Ish haqi  "]}`),
			want: `{"employment":"full","experience":"1-3","company":"Mening Kompaniyam","schedule":"5/2, 9:00-18:00","requirements":["Java","Go"],"benefits":["Ovqat","Ish haqi"]}`,
		},
		{
			name: "faqat majburiy maydonlar",
			cat:  CatJobVacancy,
			raw:  json.RawMessage(`{"employment":"remote","experience":"none"}`),
			want: `{"employment":"remote","experience":"none"}`,
		},
		{
			name:    "employment yo'q",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"experience":"none"}`),
			wantErr: true,
		},
		{
			name:    "experience noto'g'ri qiymat",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"yil"}`),
			wantErr: true,
		},
		{
			name:    "nomalum maydon phone",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none","phone":"+998901234567"}`),
			wantErr: true,
		},
		{
			name:    "requirements 21 ta",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none","requirements":["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q","r","s","t","u"]}`),
			wantErr: true,
		},
		{
			name:    "bo'sh element",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none","requirements":["  ","ok"]}`),
			wantErr: true,
		},
		{
			name:    "201 belgili element",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none","requirements":["` + strings.Repeat("a", 201) + `"]}`),
			wantErr: true,
		},
		{
			name:    "company 121 belgi",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none","company":"` + strings.Repeat("a", 121) + `"}`),
			wantErr: true,
		},
		{
			name:    "JSON massiv",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`[1,2,3]`),
			wantErr: true,
		},
		{
			name:    "buzuq JSON",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{not json`),
			wantErr: true,
		},
		{
			name:    "nomalum kategoriya",
			cat:     Category("job.auto"),
			raw:     json.RawMessage(`{}`),
			wantErr: true,
		},
		{
			name: "to'g'ri to'liq rezyume",
			cat:  CatJobResume,
			raw:  json.RawMessage(`{"employment":["full","part","remote"],"experience":"3-6","position":"dasturchi","skills":["Go","SQL"],"education":"bachelor","languages":["uz","ru"]}`),
			want: `{"employment":["full","part","remote"],"experience":"3-6","position":"dasturchi","skills":["Go","SQL"],"education":"bachelor","languages":["uz","ru"]}`,
		},
		{
			name: "faqat majburiy maydonlar",
			cat:  CatJobResume,
			raw:  json.RawMessage(`{"employment":["full"],"experience":"none"}`),
			want: `{"employment":["full"],"experience":"none"}`,
		},
		{
			name:    "employment bo'sh ro'yxat",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":[],"experience":"none"}`),
			wantErr: true,
		},
		{
			name:    "employment 6 element",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":["full","part","remote","shift","project","full"],"experience":"none"}`),
			wantErr: true,
		},
		{
			name:    "employment takroriy",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":["full","full"],"experience":"none"}`),
			wantErr: true,
		},
		{
			name:    "education noto'g'ri qiymat",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":["full"],"experience":"none","education":"phd"}`),
			wantErr: true,
		},
		{
			name:    "noma'lum maydon age",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":["full"],"experience":"none","age":25}`),
			wantErr: true,
		},
		{
			name:    "skills 31 ta",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":["full"],"experience":"none","skills":[` + strings.Repeat("\"a\",", 30) + `"a"]}`),
			wantErr: true,
		},
		{
			name:    "skill 61 belgi",
			cat:     CatJobResume,
			raw:     json.RawMessage(`{"employment":["full"],"experience":"none","skills":["` + strings.Repeat("a", 61) + `"]}`),
			wantErr: true,
		},
		{
			name:    "job.resume JSON massiv",
			cat:     CatJobResume,
			raw:     json.RawMessage(`[1,2]`),
			wantErr: true,
		},
		{
			name:    "vakansiya trailing data",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none"}{}`),
			wantErr: true,
		},
		{
			name:    "vakansiya trailing garbage",
			cat:     CatJobVacancy,
			raw:     json.RawMessage(`{"employment":"full","experience":"none"} garbage`),
			wantErr: true,
		},
		{
			name:    "job.resume null",
			cat:     CatJobResume,
			raw:     json.RawMessage(`null`),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateAttrs(tt.cat, tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Fatal("kutilgan xato, lekin xato yo'q")
				}
				return
			}
			if err != nil {
				t.Fatalf("kutilmagan xato: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("natija xato:\n  got:  %s\n  want: %s", string(got), tt.want)
			}
		})
	}
}
