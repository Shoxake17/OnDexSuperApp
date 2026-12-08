package flags

import "testing"

func TestFlag_FullyOn(t *testing.T) {
	tests := []struct {
	name string
	flag Flag
	want bool
	}{
	{
		name: "hammasi yoqilgan",
		flag: Flag{
			Enabled:         true,
			RolloutPercent:  100,
			DenyBusinesses:  nil,
		},
		want: true,
	},
	{
		name: "o'chirilgan",
		flag: Flag{
			Enabled:         false,
			RolloutPercent:  100,
			DenyBusinesses:  nil,
		},
		want: false,
	},
	{
		name: "99 foiz",
		flag: Flag{
			Enabled:         true,
			RolloutPercent:  99,
			DenyBusinesses:  nil,
		},
		want: false,
	},
	{
		name: "deny ro'yxati bor",
		flag: Flag{
			Enabled:         true,
			RolloutPercent:  100,
			DenyBusinesses:  []string{"biz-1"},
		},
		want: false,
	},
	{
		name: "nol qiymatli flag",
		flag: Flag{},
		want: false,
	},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.flag.FullyOn(); got != tt.want {
				t.Errorf("FullyOn() = %v, want %v", got, tt.want)
			}
		})
	}
}