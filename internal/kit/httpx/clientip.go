package httpx

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// trustedProxies — `X-Forwarded-For` sarlavhasiga ISHONISH mumkin
// bo'lgan manbalar (`.env` dagi `TRUSTED_PROXIES`, vergul bilan;
// CIDR yoki yakka IP). Bo'sh bo'lsa sarlavha UMUMAN o'qilmaydi.
var trustedProxies []netip.Prefix

// SetTrustedProxies — ishga tushishda `main` tomonidan chaqiriladi.
// Noto'g'ri yozilgan qiymat JIM o'tkazib yuborilmaydi (ogohlantirish
// log qilinadi), aks holda konfiguratsiyadagi bitta harf xatosi
// himoyani bildirmasdan o'chirib qo'yardi.
func SetTrustedProxies(list []string) {
	trustedProxies = nil
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if p, err := netip.ParsePrefix(raw); err == nil {
			trustedProxies = append(trustedProxies, p)
			continue
		}
		if a, err := netip.ParseAddr(raw); err == nil {
			trustedProxies = append(trustedProxies, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		slog.Warn("TRUSTED_PROXIES: qiymat tushunarsiz, e'tiborga olinmadi", "value", raw)
	}
	if len(trustedProxies) > 0 {
		slog.Info("ishonchli proksilar sozlandi", "count", len(trustedProxies))
	}
}

// ClientIP — tezlik cheklovi uchun mijoz manzili.
//
// XAVFSIZLIK: `X-Forwarded-For` FAQAT ishonchli proksidan kelgan
// so'rovda o'qiladi. Avval u SHARTSIZ ishonilardi va bu barcha
// IP-asosidagi cheklovlarni bitta sarlavha bilan yo'q qilardi
// (jonli o'lchov: soxta XFF bilan 60/60 so'rov o'tdi, XFF'siz
// 32-so'rovda 429). Ochilib qoladigan narsalar:
//
//   - `otpIPLimiter`   -> cheksiz SMS (Eskiz.uz — haqiqiy pul);
//   - `loginIPLimiter` -> cheksiz brute-force;
//   - `geoIPLimiter`   -> cheksiz pullik geokodlash.
//
// Standart holat — sarlavhaga umuman ishonmaslik. Proksi/reverse-proxy
// (Caddy/nginx) orqasiga qo'yilganda `.env` da `TRUSTED_PROXIES`
// sozlanadi, aks holda hamma so'rov bitta (proksi) IP'dan kelgandek
// ko'rinib, cheklov barcha foydalanuvchini birga bloklab qo'yardi.
func ClientIP(r *http.Request) string {
	direct := RemoteHost(r)
	if len(trustedProxies) == 0 {
		return direct
	}
	addr, err := netip.ParseAddr(direct)
	if err != nil || !slices.ContainsFunc(trustedProxies,
		func(p netip.Prefix) bool { return p.Contains(addr) }) {
		return direct
	}
	// ┌─ O'NGDAN CHAPGA — ENG O'NGDAGI ISHONCHSIZ MANZIL ─────────────┐
	// Avval bu yerda zanjirning BIRINCHI (eng chapdagi) qiymati
	// olinardi va bu XATO edi: `X-Forwarded-For` ga har bir proksi
	// o'zi ko'rgan manzilni OXIRIGA qo'shadi, ya'ni chapdagi qiymatni
	// MIJOZNING O'ZI yozgan bo'lishi mumkin.
	//
	// Hujum: `X-Forwarded-For: 1.2.3.4` yuboriladi, proksi uni
	// `1.2.3.4, <haqiqiy>` qilib uzatadi, biz esa `1.2.3.4` ni
	// "asl mijoz" deb olardik. Har so'rovda yangi soxta qiymat yozib,
	// SMS byudjeti (Eskiz — haqiqiy pul), login brute-force va pullik
	// geokodlash cheklovlarini butunlay aylanib o'tish mumkin edi.
	//
	// TO'G'RI QOIDA: o'ngdan chapga yuriladi va ishonchli proksilar
	// ro'yxatiga KIRMAYDIGAN birinchi manzil olinadi. Undan chapdagi
	// hamma narsa — mijoz yozgan, ya'ni ishonchsiz.
	//
	// Hammasi ishonchli chiqsa (butun zanjir bizning proksilarimiz)
	// ulanish manzilining o'ziga qaytiladi — cheklov QATTIQROQ
	// bo'ladi, bu xavfsiz zaxira holat.
	// └───────────────────────────────────────────────────────────────┘
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			hop := strings.TrimSpace(parts[i])
			if hop == "" {
				continue
			}
			// IPv6 ba'zi proksilarda qavs ichida keladi: "[::1]".
			hop = strings.Trim(hop, "[]")
			a, err := netip.ParseAddr(hop)
			if err != nil {
				// Tushunarsiz qiymat — zanjir buzilgan. Undan
				// chapdagilarga ishonib bo'lmaydi, to'xtaymiz.
				break
			}
			if !slices.ContainsFunc(trustedProxies,
				func(p netip.Prefix) bool { return p.Contains(a) }) {
				return a.String()
			}
		}
	}
	return direct
}

func RemoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
