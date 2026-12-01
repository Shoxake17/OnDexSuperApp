// HTTP javob yozishning YAGONA joyi.
//
// Handlerlar hech qachon `w.Write`/`json.NewEncoder(w)` ni to'g'ridan-
// to'g'ri chaqirmaydi — faqat shu funksiyalar orqali. Shu sababli
// xato formati butun API bo'ylab bir xil bo'ladi va 5xx tafsilotini
// yashirish qoidasi bitta joyda kafolatlanadi.
//
// MM-1.3: haqiqiy amalga oshirish `kit/httpx` da - modullarning o'z
// `http.go` lari ham AYNAN shuni ishlatadi. Bu yerdagi nomlar httpapi
// ichidagi mavjud chaqiruvlar uchun qoldirildi.
package httpapi

import (
	"net/http"
	"time"

	"chustapp/internal/kit/httpx"
)

// NewID — 8 baytlik kriptografik tasodifiy identifikator.
// Eksport qilingan: main() ham xizmatlarga uzatish uchun ishlatadi.
func NewID() string { return httpx.NewID() }

const statusClientClosed = httpx.StatusClientClosed

func writeJSON(w http.ResponseWriter, status int, v any) { httpx.WriteJSON(w, status, v) }

// tooManyRequests — 429, ANIQ kutish vaqti va Retry-After bilan (RFC 9110).
func tooManyRequests(w http.ResponseWriter, wait time.Duration) { httpx.TooManyRequests(w, wait) }

// unavailable — funksiya o'chiq yoki sozlanmagan (503, ONDEXECOSY-544).
func unavailable(w http.ResponseWriter, msg string) { httpx.Unavailable(w, msg) }

// httpError — xatoni mijozga qaytaradi (5xx yashiriladi, 499, Responder).
func httpError(w http.ResponseWriter, status int, err error) { httpx.Error(w, status, err) }
