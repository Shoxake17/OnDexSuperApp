package runtimex

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCgroupMemoryLimit(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "memory.max")
	old := cgroupMemFiles
	t.Cleanup(func() { cgroupMemFiles = old })
	cgroupMemFiles = []string{f}

	for _, c := range []struct {
		content string
		want    int64
		ok      bool
	}{
		{"max\n", 0, false},
		{"2147483648\n", 2147483648, true},
		{"9223372036854771712", 0, false}, // v1 chegarasiz
		{"", 0, false},
	} {
		if err := os.WriteFile(f, []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		got, ok := cgroupMemoryLimit()
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %d %v, kutilgan %d %v", c.content, got, ok, c.want, c.ok)
		}
	}
	cgroupMemFiles = []string{filepath.Join(dir, "yoq")}
	if _, ok := cgroupMemoryLimit(); ok {
		t.Error("fayl yo'q - ok=false kutilgan")
	}
}

func TestScaled(t *testing.T) {
	p := runtime.GOMAXPROCS(0)
	if got := Scaled("", 3, 1, 0); got != 3*p {
		t.Errorf("Scaled = %d, kutilgan %d", got, 3*p)
	}
	if got := Scaled("", 1, 1000, 2000); got != 1000 {
		t.Errorf("pastki chegara: %d", got)
	}
	if got := Scaled("x", 1000, 1, 5); got != 5 {
		t.Errorf("yuqori chegara: %d", got)
	}
	if got := Scaled("7", 1000, 1, 5); got != 7 {
		t.Errorf("env ustun bo'lishi kerak: %d", got)
	}
}
