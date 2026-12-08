package flags

import "testing"

func TestFullyOn(t *testing.T) {
	cases := []struct {
		name string
		flag Flag
		want bool
	}{
		{"hammasi yoqiq", Flag{Key: "a.b", Enabled: true, RolloutPercent: 100}, true},
		{"o'chiq", Flag{Key: "a.b", Enabled: false, RolloutPercent: 100}, false},
		{"99%", Flag{Key: "a.b", Enabled: true, RolloutPercent: 99}, false},
		{"deny ro'yxati bor", Flag{Key: "a.b", Enabled: true, RolloutPercent: 100, DenyBusinesses: []string{"b1"}}, false},
		{"nol qiymatli", Flag{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.flag.FullyOn(); got != c.want {
				t.Fatalf("FullyOn() = %v, kutilgan %v", got, c.want)
			}
		})
	}
}
