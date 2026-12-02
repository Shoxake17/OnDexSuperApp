package images

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"

	"chustapp/internal/kit/httpx"
	"chustapp/internal/kit/ratelimit"
	"chustapp/internal/modules/books"
	"chustapp/internal/modules/identity/users"
)

// HTTP — modulning HTTP qismi (MM-1.3, ADR-003). Bog'liqliklarni
// kompozitsiya ildizi (httpapi.Server) beradi; kirish qoidasi Auth orqali.
type HTTP struct {
	Auth          users.AuthFunc
	ImageStore    Store
	UploadLimiter *ratelimit.Limiter
}

// UploadQuotaKey — yuklash chegarasi kimga hisoblanadi.
//
// Restoran xodimi uchun kalit RESTORAN bo'yicha: bir nechta xodim
// bo'lishi mumkin, lekin bucket va hisob bitta. Adminda `EntityID`
// bo'lmaydi, shuning uchun uning o'z ID si ishlatiladi — aks holda
// barcha adminlar bitta chelakni bo'lishardi va biri ikkinchisini
// bloklab qo'yardi.
//
// Claims umuman bo'lmasa (bu yo'lda bo'lmasligi kerak, `h.auth`
// o'tkazmaydi) chegara eng qattiq holatga tushadi: hamma uchun bitta
// kalit.
func UploadQuotaKey(c *users.Claims) string {
	if c == nil {
		return "anon"
	}
	if c.EntityID != "" {
		return c.EntityID
	}
	if c.Subject != "" {
		return c.Subject
	}
	return "anon"
}

func (h *HTTP) RegisterUploads(mux *http.ServeMux) {
	// maxUploadSize / allowedImageExt — yuklash chegaralari.
	const maxUploadSize = 5 << 20 // 5MB
	allowedImageExt := map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

	// allowUpload — xodim bo'yicha tezlik chegarasi.
	//
	// Kalit RESTORAN/foydalanuvchi bo'yicha, IP bo'yicha emas: bitta
	// restoranning bir nechta xodimi bo'lishi mumkin, lekin bucket
	// bitta va uni to'ldirish pul turadi. Admin ham shu chegaraga
	// tushadi — o'g'irlangan admin tokeni eng xavflisi.
	allowUpload := func(w http.ResponseWriter, r *http.Request) bool {
		if h.UploadLimiter == nil {
			return true
		}
		key := "upload:" + UploadQuotaKey(users.ClaimsFrom(r))
		if h.UploadLimiter.Allow(key) {
			return true
		}
		httpx.Error(w, http.StatusTooManyRequests,
			errors.New("juda ko'p yuklash — biroz kuting va qayta urining"))
		return false
	}

	mux.HandleFunc("POST /uploads", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			if !allowUpload(w, r) {
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
			if err := r.ParseMultipartForm(maxUploadSize); err != nil { //nolint:gosec // G120: tana oldingi qatorda http.MaxBytesReader bilan cheklangan
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl juda katta (maks 5MB) yoki formati noto'g'ri"))
				return
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl topilmadi (multipart 'file' maydoni kerak)"))
				return
			}
			defer file.Close()

			ext := strings.ToLower(filepath.Ext(header.Filename))
			if !allowedImageExt[ext] {
				httpx.Error(w, http.StatusBadRequest, errors.New("faqat jpg, png, webp rasm formatlari qabul qilinadi"))
				return
			}

			// ?type=cover — restoran banneri (keng, to'ldirib kesiladi).
			// ?type=logo — restoran logosi (kvadrat, TO'LDIRIB kesiladi,
			// oq joysiz — kichik doirada "bo'sh joy" bo'lib ko'rinmasligi
			// uchun mahsulot rasmidan ATAYLAB farqli).
			// Standart — mahsulot rasmi (kvadrat, oq joy bilan).
			imgType := r.URL.Query().Get("type")
			var webpBytes []byte
			switch imgType {
			case "cover":
				webpBytes, err = ProcessCoverImage(file)
			case "banner":
				// Bosh sahifa / do'kon banneri: tayyor grafika kesilmaydi.
				webpBytes, err = ProcessBannerImage(file)
			case "logo":
				webpBytes, err = ProcessLogoImage(file)
			default:
				webpBytes, err = ProcessProductImage(file)
			}
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl haqiqiy rasm emas yoki buzilgan"))
				return
			}

			prefix := "products"
			switch imgType {
			case "cover":
				prefix = "covers"
			case "banner":
				prefix = "banners"
			case "logo":
				prefix = "logos"
			}
			key := prefix + "/" + httpx.NewID() + ".webp"
			url, err := UploadImmutable(r.Context(), h.ImageStore, key, webpBytes, "image/webp")
			if err != nil {
				slog.Error("rasm yuklashda xato", "err", err)
				httpx.Error(w, http.StatusInternalServerError, errors.New("rasm saqlashda xato"))
				return
			}
			httpx.WriteJSON(w, http.StatusCreated, map[string]string{"url": url})
		}))

	// POST /uploads/book-cover — kitob muqovasi.
	//
	// Alohida marshrut, `?type=` emas: kitob muqovasi restoran
	// bannerining teskarisi (tik, 2:3) va boshqa papkaga tushadi.
	mux.HandleFunc("POST /uploads/book-cover", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			if !allowUpload(w, r) {
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
			if err := r.ParseMultipartForm(maxUploadSize); err != nil { //nolint:gosec // G120: tana oldingi qatorda http.MaxBytesReader bilan cheklangan
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl juda katta (maks 5MB) yoki formati noto'g'ri"))
				return
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl topilmadi (multipart 'file' maydoni kerak)"))
				return
			}
			defer file.Close()

			if !allowedImageExt[strings.ToLower(filepath.Ext(header.Filename))] {
				httpx.Error(w, http.StatusBadRequest, errors.New("faqat jpg, png, webp rasm formatlari qabul qilinadi"))
				return
			}
			webpBytes, err := ProcessBookCoverImage(file)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl haqiqiy rasm emas yoki buzilgan"))
				return
			}
			// Kalit TASODIFIY: foydalanuvchi bergan fayl nomi kalitga
			// umuman qo'shilmaydi. Aks holda `../` yoki bir xil nom
			// bilan boshqa kitobning muqovasini bosib ketish mumkin
			// bo'lardi.
			key := "book-covers/" + httpx.NewID() + ".webp"
			url, err := UploadImmutable(r.Context(), h.ImageStore, key, webpBytes, "image/webp")
			if err != nil {
				slog.Error("muqova yuklashda xato", "err", err)
				httpx.Error(w, http.StatusInternalServerError, errors.New("rasm saqlashda xato"))
				return
			}
			httpx.WriteJSON(w, http.StatusCreated, map[string]string{"url": url})
		}))

	// POST /uploads/book-pdf — kitob PDF fayli.
	//
	// ┌─ NIMA QAYTADI VA NEGA ─────────────────────────────────────────────┐
	// Javobda IKKI narsa bor: R2 dagi manzil va PDF dan AJRATILGAN matn.
	//
	// Sabab: maketdagi o'quvchi PDF ni ocha olmaydi (Godot'da PDF
	// tahlilchisi yo'q), shuning uchun matn serverda, yuklash paytida
	// bir marta ajratiladi. Admin panel ikkalasini ham kitob yozuviga
	// qo'shib yuboradi.
	// └────────────────────────────────────────────────────────────────────┘
	mux.HandleFunc("POST /uploads/book-pdf", h.Auth([]users.Role{users.RoleRestaurant, users.RoleAdmin},
		func(w http.ResponseWriter, r *http.Request) {
			if !allowUpload(w, r) {
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, books.MaxPDFBytes)
			// Diskka emas, XOTIRAGA: chegara allaqachon 25MB va
			// `ParseMultipartForm` ga shu qiymat berilsa vaqtinchalik
			// fayl umuman yaratilmaydi (tozalanmay qolish xavfi yo'q).
			if err := r.ParseMultipartForm(books.MaxPDFBytes); err != nil { //nolint:gosec // G120: tana oldingi qatorda http.MaxBytesReader bilan cheklangan
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl juda katta (maks 25MB) yoki formati noto'g'ri"))
				return
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl topilmadi (multipart 'file' maydoni kerak)"))
				return
			}
			defer file.Close()

			if strings.ToLower(filepath.Ext(header.Filename)) != ".pdf" {
				httpx.Error(w, http.StatusBadRequest, errors.New("faqat PDF qabul qilinadi"))
				return
			}

			// Faylni to'liq o'qiymiz: PDF tahlili `io.ReaderAt` talab
			// qiladi (format oxiridagi jadvaldan boshlab o'qiladi),
			// ya'ni oqim bo'ylab bir marta o'tish yetmaydi.
			raw, err := io.ReadAll(file)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl o'qilmadi"))
				return
			}

			// ┌─ KENGAYTMAGA ISHONILMAYDI ────────────────────────────────┐
			// `.pdf` deb nomlangan fayl ichida HTML, SVG yoki skript
			// bo'lishi mumkin. R2 ommaviy domenda turadi va brauzer
			// ba'zi holatlarda mazmunni o'zi aniqlaydi — ya'ni bu
			// saqlangan XSS ga yo'l ochardi. Imzo (`%PDF-`) HAQIQIY
			// formatni tekshiradi.
			// └───────────────────────────────────────────────────────────┘
			if len(raw) < 5 || !bytes.HasPrefix(raw, []byte("%PDF-")) {
				httpx.Error(w, http.StatusBadRequest, errors.New("fayl haqiqiy PDF emas"))
				return
			}

			text, pageCount, extractErr := books.ExtractText(bytes.NewReader(raw), int64(len(raw)))
			if extractErr != nil && !errors.Is(extractErr, books.ErrNoText) {
				httpx.Error(w, http.StatusBadRequest, extractErr)
				return
			}

			key := "book-pdfs/" + httpx.NewID() + ".pdf"
			// Content-Type MAJBURAN qo'yiladi — klient yuborgan qiymat
			// ishlatilmaydi. Fayl imzo bo'yicha PDF ekani tekshirilgan,
			// shuning uchun bu yolg'on emas va brauzerning mazmunni
			// o'zicha aniqlashiga yo'l qo'ymaydi.
			url, err := UploadImmutable(r.Context(), h.ImageStore, key, raw, "application/pdf")
			if err != nil {
				slog.Error("PDF yuklashda xato", "err", err)
				httpx.Error(w, http.StatusInternalServerError, errors.New("PDF saqlashda xato"))
				return
			}

			resp := map[string]any{
				"url":   url,
				"text":  text,
				"pages": pageCount,
			}
			// Skanerlangan kitob — xato emas, lekin admin buni BILISHI
			// kerak: maketda kitob ochilganda sahifalar bo'sh bo'ladi.
			if errors.Is(extractErr, books.ErrNoText) {
				resp["warning"] = books.ErrNoText.Error()
			}
			httpx.WriteJSON(w, http.StatusCreated, resp)
		}))

	// GET /uploads/* — faqat lokal disk rejimida kerak (R2'da rasmlar
	// to'g'ridan-to'g'ri R2_PUBLIC_URL orqali, bu serverni chetlab o'tib
	// ko'rsatiladi). Yozish (yuqoridagi POST) doim himoyalangan.
	if local, ok := h.ImageStore.(*LocalStore); ok {
		mux.Handle("GET /uploads/", http.StripPrefix("/uploads/", noDirListing(http.FileServer(http.Dir(local.Dir)))))
	}

	// ---------- Kuryer amallari ----------

	// POST /couriers/register — mijoz kuryer bo'lishga ariza beradi.
	// Kuryer yaratiladi, lekin approved=false: superadmin tasdiqlamaguncha
	// online bo'la olmaydi va taklif olmaydi. Yangi token qaytariladi
	// (eski tokenda rol hali "customer" edi).
}

// noDirListing — `http.FileServer` papka so'ralganda (`/uploads/`,
// `/uploads/books/`) uning ichidagi BARCHA fayllar ro'yxatini HTML qilib
// beradi: kimdir boshqa restoranlarning yuklagan fayl nomlarini (va
// e'lon qilinmagan kitob PDF'larini) ko'rib chiqishi mumkin edi
// (audit 480). Fayl manzili bilangina ochiladi, ro'yxat — 404.
func noDirListing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
