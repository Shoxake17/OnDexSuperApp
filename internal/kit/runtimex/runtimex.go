// Package runtimex — jarayonni ajratilgan resursga moslaydi (vertikal
// masshtab): serverga yoki konteynerga ko'proq CPU/RAM berilsa, ilova
// qayta sozlashsiz undan foydalanadi.
//
//   - CPU: Go 1.25+ GOMAXPROCS'ni cgroup CPU chegarasidan o'zi oladi
//     (va chegara o'zgarsa yangilaydi) - bu yerda faqat log.
//   - RAM: GOMEMLIMIT avtomatik EMAS. Chegarasiz GC xotirani konteyner
//     chegarasigacha o'stirib, OOM-killer'ga uchrashi mumkin. `Apply`
//     cgroup chegarasining 90% ini yumshoq chegara qilib qo'yadi: GC
//     chegaraga yaqinlashganda tez-tez ishlaydi, jarayon o'lmaydi.
//   - Pool/ishchi o'lchamlari `Scaled` orqali CPU soniga bog'lanadi.
package runtimex

import (
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// memoryLimitFraction — cgroup chegarasining qancha qismi Go heap'iga
// (qolgani: goroutine steklari, cgo, OS buferlari).
const memoryLimitFraction = 0.9

// cgroup fayllari (v2, keyin v1). Testda almashtiriladi.
var cgroupMemFiles = []string{
	"/sys/fs/cgroup/memory.max",
	"/sys/fs/cgroup/memory/memory.limit_in_bytes",
}

// Apply — xotira chegarasini o'rnatadi va resurslarni log qiladi.
// GOMEMLIMIT env berilgan bo'lsa unga tegilmaydi (Go o'zi o'qigan).
func Apply() {
	limit := int64(-1)
	src := "yo'q"
	if os.Getenv("GOMEMLIMIT") != "" {
		limit, src = debug.SetMemoryLimit(-1), "GOMEMLIMIT env"
	} else if c, ok := cgroupMemoryLimit(); ok {
		limit = int64(float64(c) * memoryLimitFraction)
		debug.SetMemoryLimit(limit)
		src = "cgroup x0.9"
	}
	attrs := []any{"gomaxprocs", runtime.GOMAXPROCS(0), "cpu", runtime.NumCPU(), "xotira_chegarasi_manbai", src}
	if limit > 0 && limit < 1<<62 {
		attrs = append(attrs, "xotira_chegarasi_mb", limit>>20)
	}
	slog.Info("resurslar (vertikal masshtab)", attrs...)
}

// cgroupMemoryLimit — konteyner xotira chegarasi (bayt). Chegarasiz yoki
// o'qib bo'lmasa ok=false.
func cgroupMemoryLimit() (int64, bool) {
	for _, f := range cgroupMemFiles {
		b, err := os.ReadFile(f) //nolint:gosec // G304: yo'l o'zgarmas ro'yxatdan (cgroup fayllari), foydalanuvchi kiritmaydi
		if err != nil {
			continue
		}
		v := strings.TrimSpace(string(b))
		if v == "" || v == "max" {
			return 0, false
		}
		n, err := strconv.ParseInt(v, 10, 64)
		// v1 chegarasiz bo'lsa ulkan son (~2^63) qaytaradi.
		if err != nil || n <= 0 || n >= 1<<60 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// Scaled — CPU soniga proporsional o'lcham: perCPU x GOMAXPROCS, [lo, hi]
// oralig'ida. `override` (odatda env qiymati) musbat son bo'lsa o'sha ustun.
func Scaled(override string, perCPU, lo, hi int) int {
	if override != "" {
		if n, err := strconv.Atoi(override); err == nil && n > 0 {
			return n
		}
		slog.Warn("qo'lda berilgan qiymat noto'g'ri - CPU bo'yicha hisoblanadi", "qiymat", override)
	}
	n := perCPU * runtime.GOMAXPROCS(0)
	if n < lo {
		n = lo
	}
	if hi > 0 && n > hi {
		n = hi
	}
	return n
}
