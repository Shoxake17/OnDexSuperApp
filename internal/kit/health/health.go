// Package health — jarayon tirikligi endpointi (platforma darajasi, domen emas).
package health

import (
	"net/http"

	"chustapp/internal/kit/httpx"
)

// GET /healthz — jarayon tirik va HTTP so'rovlarni qabul qilyapti (FF-20).
//
// ┌─ NEGA FAQAT "TIRIK", BAZA TEKSHIRUVISIZ ──────────────────────────┐
// Buni Docker HEALTHCHECK (`/api -healthcheck`) va deploy tekshiruvi
// chaqiradi. Baza qisqa uzilganda API ni "nosog'lom" deb belgilash
// foyda bermaydi (qayta ishga tushirish bazani tuzatmaydi), aksincha
// konteyner almashtirishlari zanjirini keltirib chiqarishi mumkin.
// Haqiqiy oqim (katalog -> Postgres/Redis, kirish -> Postgres) smoke va
// blackbox tekshiruvlarida sinaladi.
// └───────────────────────────────────────────────────────────────────┘
func Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
}
