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
	"chustapp/internal/kit/httpx"
)

// NewID — 8 baytlik kriptografik tasodifiy identifikator.
// Eksport qilingan: main() ham xizmatlarga uzatish uchun ishlatadi.
func NewID() string { return httpx.NewID() }
