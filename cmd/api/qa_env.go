package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"chustapp/internal/modules/identity/identitystore"
	"chustapp/internal/modules/identity/users"
)

// splitCSV — vergul bilan ajratilgan ro'yxat (bo'sh elementlarsiz).
func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// promoteQAAdmin — `QA_ADMIN_PHONE` (ONDEXECOSY-521): Shaddiy'ning admin
// akkaunti. BOOTSTRAP_ADMIN_PHONE bilan bir xil yo'l (mavjud akkaunt
// ko'tariladi, yangisi yaratilmaydi), lekin raqam QA_PHONES ichida bo'lishi
// SHART — shunda u serverda FAQAT O'QIYDI (httpapi/qa_sandbox.go). Ro'yxatda
// bo'lmasa ko'tarilmaydi: aks holda to'liq huquqli ikkinchi admin paydo
// bo'lardi. Xato API'ni to'xtatmaydi (2026-11-21 hodisasi saboqi).
func promoteQAAdmin(pool *pgxpool.Pool, auth *users.Service, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	phone, err := users.NormalizePhone(raw)
	if err != nil || !auth.IsQAPhone(phone) {
		slog.Error("QA_ADMIN_PHONE e'tiborsiz: raqam yaroqsiz yoki QA_PHONES ro'yxatida emas")
		return
	}
	if pool == nil {
		slog.Error("QA_ADMIN_PHONE: Postgres yo'q - qo'llanmadi")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	promoted, err := identitystore.PromoteToAdmin(ctx, pool, phone)
	switch {
	case err != nil:
		slog.Error("QA_ADMIN_PHONE qo'llanmadi", "err", err)
	case promoted:
		slog.Warn("QA_ADMIN_PHONE: QA akkaunti admin (faqat o'qish) roliga ko'tarildi", "phone", phone)
	default:
		slog.Warn("QA_ADMIN_PHONE: akkaunt hali yo'q - avval `shaddiy tayyorla` uni mijoz sifatida ochadi, keyin API qayta ishga tushiriladi")
	}
}
