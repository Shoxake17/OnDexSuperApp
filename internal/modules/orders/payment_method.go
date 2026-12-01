package orders

import (
	"fmt"
	"strings"
)

// PaymentMethodFromRequest — so'rovdagi to'lov usulini o'qiydi.
//
// ┌─ TUZATILGAN NOSOZLIK (bug.md 81-band, SERVER TOMONI) ──────────────┐
// Avval bu funksiya noma'lum qiymatni JIMGINA naqd deb qabul
// qilardi. Pul tomonidan bu xavfsiz edi (buyurtma "to'langan" bo'lib
// qolmasdi), lekin u AYNAN 81-bandni yashirardi:
//
//	klient `"payme"` yuboradi → server `cash` yozadi → buyurtma
//	oshxonaga tushadi → kuryer eshik oldida naqd pul so'raydi.
//
// Ilova tomonidagi xato server logida ham, javobda ham ko'rinmasdi.
//
// Endi noma'lum qiymat XATO bilan rad etiladi: klientdagi nosozlik
// birinchi so'rovdayoq chiqadi. Bo'sh qiymat esa avvalgidek naqd —
// eski klientlar `payment_method` ni umuman yubormaydi.
// └────────────────────────────────────────────────────────────────────┘
func PaymentMethodFromRequest(v string) (PaymentMethod, error) {
	switch strings.TrimSpace(strings.ToLower(v)) {
	case "":
		// Ko'rsatilmagan — naqd (eski klientlar bilan moslik).
		return PaymentCash, nil
	case string(PaymentCash):
		return PaymentCash, nil
	case string(PaymentCard):
		return PaymentCard, nil
	case string(PaymentWallet):
		return PaymentWallet, nil
	default:
		return "", fmt.Errorf("to'lov usuli qo'llab-quvvatlanmaydi: %q (faqat %q, %q yoki %q)",
			v, PaymentCash, PaymentCard, PaymentWallet)
	}
}

// SetPaymentMethod — buyurtmaga to'lov usulini va boshlang'ich holatni
// qo'yadi. Kartada holat DARHOL "kutilmoqda" bo'ladi — aynan shu
// qiymat buyurtmani restorandan yashiradi va harakatlanishini
// to'xtatadi (`Order.AwaitingPayment`).
func SetPaymentMethod(o *Order, m PaymentMethod) {
	o.PaymentMethod = m
	if m.RequiresPrepayment() {
		o.PaymentState = PaymentAwaiting
	}
}

// MaxPartySize — "nechta kishi" uchun yuqori chegara.
//
// Bu maydon narxga ta'sir qilmaydi, lekin restoran panelida va
// affitsiant ilovasida ko'rsatiladi. Cheklovsiz bo'lsa, mijoz
// 2000000000 yozib qo'yishi va o'sha ekranlarni buzishi mumkin edi.
// 50 — eng katta banket stoli uchun ham yetarli.
const MaxPartySize = 50
