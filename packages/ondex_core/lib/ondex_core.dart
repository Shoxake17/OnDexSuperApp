/// OnDex — barcha Flutter ilovalari (mijoz, kuryer, admin panel,
/// restoran paneli) uchun UMUMIY yadro.
///
/// NEGA KERAK: audit natijasida bir xil kod bir necha marta yozilgani
/// aniqlandi — API klienti 4 marta, `formatSum` 5 marta, `fullImageUrl`
/// 4 marta, `ApiException` 4 marta, login ekrani 4 marta, WebSocket
/// qayta ulanish 4 marta.
///
/// Asosiy zarar ortiqcha kod EMAS, ajralib ketish edi: `401` ni ishlash
/// va HTTP timeout to'rtala nusxada ham yo'q edi, geolokatsiya timeout'i
/// esa faqat bittasida tuzatilgan edi. Endi har bir tuzatish BIR marta
/// qilinadi va to'rtala ilovaga birdan yetadi.
library ondex_core;

export 'src/analytics.dart';
// Super ilova ranglari — YAGONA manba (ONDEXECOSY-640). Ekranlarda
// `Color(0xFF...)` yozilmaydi, faqat `AppPalette.<token>`.
export 'src/app_palette.dart';
export 'src/api_client.dart';
// Kesh qatlami — "avval keshdan chiz, keyin tarmoqdan yangila".
// Ekranlar yuklanish mantig'ini O'ZI yozmaydi, faqat shu ikkitasini
// ishlatadi (`src/cache/repository.dart` izohiga qarang).
export 'src/cache/cache_store.dart';
export 'src/cache/repository.dart';
export 'src/config.dart';
export 'src/format.dart';
// Huquqiy hujjatlar (maxfiylik siyosati, ommaviy oferta) — beshta
// ilovaning hammasida bir xil manzil va bir xil ko'rinish
// (bug.md 70-band).
export 'src/legal.dart';
export 'src/live_bus.dart';
// Ilova o'zini yangilashi (APK, Ed25519 imzo) - ONDEXECOSY-663.
export 'src/app_update/app_update_gate.dart';
export 'src/app_update/app_updater.dart';
// Xarita manbasi (`GOOGLE_MAP` bayrog'i serverdan) va Google'ga qaytish.
export 'src/maps/map_config.dart';
// Google Maps JS yuklovchisi — veb'da haqiqiy, qolgan nishonlarda stub.
export 'src/maps/maps_loader.dart';
export 'src/order_item.dart';
export 'src/order_status.dart';
export 'src/passkey.dart';
export 'src/passkey_widgets.dart';
// Restoran "Ochiq/Yopiq" holati — server hisobini o'qiydi (ish vaqti bilan).
export 'src/restaurant_status.dart';
export 'src/token_store.dart';
export 'src/ws_client.dart';
