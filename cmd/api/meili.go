package main

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"chustapp/internal/modules/catalog/catalogstore"
	"chustapp/internal/modules/catalog/search"
)

// setupMeiliSearch — tezkor taom qidiruvi (ixtiyoriy). MEILI_HOST bo'sh
// bo'lsa o'chiq: `GET /products/search` SQL orqali ishlaydi. Meili nosoz
// bo'lsa ham server to'xtamaydi - faqat SQL qidiruvida qoladi.
func setupMeiliSearch(repo *catalogstore.PgCatalogRepo) {
	host := strings.TrimSpace(os.Getenv("MEILI_HOST"))
	if host == "" {
		slog.Info("MeiliSearch o'chiq - MEILI_HOST berilmagan, qidiruv SQL orqali")
		return
	}
	meili := search.New(host, os.Getenv("MEILI_API_KEY"))
	mctx, mcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer mcancel()
	if err := meili.EnsureIndex(mctx); err != nil {
		slog.Error("MeiliSearch indeksi sozlanmadi - SQL qidiruvi ishlatiladi "+
			"(MEILI_HOST/MEILI_API_KEY to'g'rimi, konteyner ko'tarilganmi?)", "err", err)
		return
	}
	repo.SetSearchClient(meili)
	// Dastlabki to'liq indekslash: Meili birinchi ulanganda bo'sh bo'ladi.
	rctx, rcancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer rcancel()
	if err := repo.ReindexSearch(rctx); err != nil {
		slog.Error("MeiliSearch dastlabki indekslash muvaffaqiyatsiz - SQL qidiruviga qaytildi", "err", err)
		repo.SetSearchClient(nil)
		return
	}
	slog.Info("MeiliSearch yoqilgan (tezkor taom qidiruv)", "host", host)
}
