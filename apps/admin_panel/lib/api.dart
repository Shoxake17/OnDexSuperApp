import 'package:ondex_core/ondex_core.dart';

// Umumiy yadro qayta eksport qilinadi - sahifalar api.dart ni import
// qilgani uchun formatSum, ApiException va boshqalarga o'zgarishsiz
// kirishda davom etadi. Ular endi 4 ta ilovada takrorlanmaydi.
export 'package:ondex_core/ondex_core.dart';

/// Backend manzili — BUILD vaqtida `--dart-define-from-file` orqali keladi,
/// bu yerga qattiq yozilmaydi (`config/dev.json`, `config/dev-tunnel.json`,
/// `config/prod.json`). Sozlama berilmasa `http://localhost:8080`.
const baseUrl = apiBaseUrl;

/// Admin paneli endpointlari.
///
/// Transport (`send`, timeout, tarmoq xatosi, 401, JSON guard) va
/// umumiy endpointlar (`telegramStart`/`verify`/`me`/`wsTicket`/
/// `mapsApiKey`/`reverseGeocode`/`uploadImage`) `ondex_core.ApiClient`
/// da. Ilgari bu yerda ULARNING NUSXASI turardi va u yomonroq edi:
/// timeout yo'q, tarmoq xatosi ushlanmaydi, nginx HTML javobi
/// `FormatException` bilan yiqiladi, 401 ishlanmaydi.
/// Xavfli amal uchun foydalanuvchidan olinadigan tasdiq (CC-0.4).
typedef AdminActionConfirm = ({String reason, String code});

/// Xavfli amal tasdiq oynasi — ilova (`main.dart`) navigator orqali ulaydi.
/// [needReason]/[needCode] — server nimani so'ragani; [error] — oldingi
/// urinish xatosi (noto'g'ri kod). `null` — foydalanuvchi bekor qildi.
typedef AdminActionPrompt = Future<AdminActionConfirm?> Function({
  required bool needReason,
  required bool needCode,
  String? error,
});

class AdminApi extends ApiClient {
  AdminApi() : super(baseUrl: apiBaseUrl);

  /// Xavfli amal tasdiq oynasi (CC-0.4). Ulanmagan bo'lsa (testlar) server
  /// talabi oddiy xato sifatida qaytadi.
  AdminActionPrompt? actionPrompt;

  /// Xavfli admin amali (o'chirish, hamkor yaratish): server 428 bilan sabab
  /// yoki Authenticator kodini so'rasa — oyna ochiladi va so'rov sarlavhalar
  /// bilan QAYTA yuboriladi. Noto'g'ri kod (403 step_up_invalid) — oyna xato
  /// bilan qayta ochiladi. Bekor qilinsa — `ApiException('Bekor qilindi')`.
  Future<dynamic> guarded(String method, String path,
      [Map<String, dynamic>? body]) async {
    var reason = '';
    var code = '';
    String? error;
    for (var attempt = 0; attempt < 4; attempt++) {
      try {
        return await sendWithHeaders(method, path, body, {
          if (reason.isNotEmpty)
            'X-OnDex-Reason': Uri.encodeQueryComponent(reason),
          if (code.isNotEmpty) 'X-OnDex-StepUp': code,
        });
      } on ApiException catch (e) {
        final d = e.data ?? const {};
        final needReason = d['reason_required'] == true;
        final needCode = d['step_up_required'] == true;
        final badCode = d['step_up_invalid'] == true;
        final prompt = actionPrompt;
        if (prompt == null || !(needReason || needCode || badCode)) rethrow;
        error = badCode ? e.message : null;
        final c = await prompt(
          needReason: needReason || reason.isEmpty,
          needCode: needCode || badCode || code.isNotEmpty,
          error: error,
        );
        if (c == null) throw ApiException('Bekor qilindi');
        if (c.reason.isNotEmpty) reason = c.reason;
        code = c.code;
      }
    }
    throw ApiException('Tasdiq olinmadi');
  }

  /// Umumiy statistika. [period]: `today`, `7d`, `30d`, `all` (server
  /// noma'lum qiymatni 30 kunga tushiradi).
  Future<Map<String, dynamic>> stats({String period = '30d'}) async =>
      Map<String, dynamic>.from(await send(
          'GET', '/admin/stats?period=${Uri.encodeQueryComponent(period)}'));

  /// Buyurtmalar. [restaurantId] berilsa faqat shu restoranniki — filtrni
  /// SERVER qiladi (umumiy oxirgi 100 tadan mijozda ajratish kam faol
  /// restoran uchun bo'sh ro'yxat berardi).
  Future<List<dynamic>> orders({String? restaurantId}) async {
    final q = (restaurantId == null || restaurantId.isEmpty)
        ? ''
        : '?restaurant_id=${Uri.encodeQueryComponent(restaurantId)}';
    return (await send('GET', '/admin/orders$q')) as List<dynamic>? ?? [];
  }

  Future<List<dynamic>> couriers() async =>
      (await send('GET', '/admin/couriers')) as List<dynamic>? ?? [];

  /// Rol bo'yicha akkauntlar: `entity_id` -> {userId, phone, name}.
  ///
  /// PostHog seans yozuviga havola qurish uchun kerak (userId).
  /// Telefon raqam ham — admin panel restoranlar jadvalida
  /// ko'rsatish uchun. Ism — "mas'ul shaxs" ko'rsatish uchun.
  ///
  /// Backend `GET /admin/accounts` har bir yozuvda `entity_id`,
  /// `user_id`, `name`, `phone` ni hammaisini qaytaradi.
  Future<Map<String, ({String userId, String phone, String name})>>
      accountsByEntity(String role) async {
    final list =
        (await send('GET', '/admin/accounts?role=$role')) as List<dynamic>? ??
            [];
    final map = <String, ({String userId, String phone, String name})>{};
    for (final row in list) {
      if (row is! Map) continue;
      final e = (row['entity_id'] as String?) ?? '';
      final u = (row['user_id'] as String?) ?? '';
      final p = (row['phone'] as String?) ?? '';
      final n = (row['name'] as String?) ?? '';
      if (e.isNotEmpty && u.isNotEmpty) {
        map.putIfAbsent(e, () => (userId: u, phone: p, name: n));
      }
    }
    return map;
  }

  Future<void> approveCourier(String id, bool approved) =>
      send('POST', '/admin/couriers/$id/approve', {'approved': approved});

  /// Mijozlar ro'yxati: `{'count': int, 'items': [...]}`.
  ///
  /// Har bir yozuvda `devices` — foydalanuvchi qaysi ilovadan
  /// kirgani (`tma`, `android`, `ios`, `web`, ...) va ilova versiyasi.
  /// Server buni har so'rovdagi `X-Ondex-Client` sarlavhasidan yig'adi.
  Future<Map<String, dynamic>> customers() async =>
      Map<String, dynamic>.from(await send('GET', '/admin/customers'));

  /// Affitsiantlar ro'yxati — mijozlar bilan bir xil shaklda, ustiga
  /// `restaurant_id`/`restaurant_name` qo'shiladi.
  Future<Map<String, dynamic>> waiters() async =>
      Map<String, dynamic>.from(await send('GET', '/admin/waiters'));

  /// Akkauntni o'chiradi.
  ///
  /// Server tomonda bu bitta amalda uch ishni bajaradi: sessiyani bekor
  /// qiladi (qo'lidagi token darhol yaroqsiz bo'ladi), ochiq ilovaga
  /// WebSocket orqali `account_deleted` yuboradi va shaxsiy
  /// ma'lumotlarni o'chiradi. Yakunlanmagan buyurtmasi bor akkaunt
  /// uchun 409 qaytadi — bu XATO EMAS, ataylab qo'yilgan to'siq.
  Future<void> deleteUser(String id) => guarded('DELETE', '/admin/users/$id');

  // ── Kafe kutubxonasi ────────────────────────────────────────────
  //
  // Kitob 3D maketdagi javondan olib o'qiladi. Sotilmaydi va savatga
  // tushmaydi - narx maydoni umuman yo'q, shuning uchun bu yo'nalishda
  // moliyaviy xavf ham yo'q.

  /// Restoran kitoblari. Matn QAYTMAYDI - ro'yxat uchun kerak emas
  /// va javobni o'nlab barobar shishirardi.
  Future<List<dynamic>> books(String restaurantId) async =>
      (await send('GET', '/restaurants/$restaurantId/books'))
          as List<dynamic>? ??
      [];

  /// Boshqaruv ro'yxati - O'CHIRILGAN kitoblar ham qaytadi.
  ///
  /// Panel ilgari ochiq ro'yxatni (`books`) ishlatardi va u o'chirilgan
  /// kitobni yashirardi: "faol" tugmasi o'chirilgan zahoti kitob
  /// ro'yxatdan yo'qolib, uni qayta yoqib bo'lmay qolardi.
  Future<List<dynamic>> booksAll(String restaurantId) async =>
      (await send('GET', '/restaurants/$restaurantId/books/all'))
          as List<dynamic>? ??
      [];

  /// Bitta kitob, matni bilan.
  Future<Map<String, dynamic>> book(String id) async =>
      Map<String, dynamic>.from(await send('GET', '/books/$id') as Map);

  Future<Map<String, dynamic>> createBook({
    required String restaurantId,
    required String title,
    String author = '',
    String coverUrl = '',
    String pdfUrl = '',
    String text = '',
  }) async =>
      Map<String, dynamic>.from(
          await send('POST', '/restaurants/$restaurantId/books', {
        'title': title,
        'author': author,
        'cover_url': coverUrl,
        'pdf_url': pdfUrl,
        'text': text,
      }) as Map);

  /// Kitob muqovasini yuklaydi va manzilini qaytaradi.
  ///
  /// Server rasmni tik (2:3) muqova nisbatiga kesib, WebP ga o'giradi -
  /// javondagi muqovalar orasida bo'sh oq chiziqlar qolmasligi uchun.
  Future<String> uploadBookCover(List<int> bytes, String filename) async {
    final data =
        await sendMultipart('POST', '/uploads/book-cover', bytes, filename);
    return (data is Map ? data['url'] as String? : null) ?? '';
  }

  /// Kitob PDF ini yuklaydi.
  ///
  /// Javobda R2 dagi manzil BILAN BIRGA ajratilgan matn keladi: maketdagi
  /// o'quvchi PDF ni ocha olmaydi, shuning uchun matn serverda bir marta
  /// ajratiladi. `warning` - skanerlangan (matnsiz) kitob belgisi.
  Future<Map<String, dynamic>> uploadBookPdf(
      List<int> bytes, String filename) async {
    final data =
        await sendMultipart('POST', '/uploads/book-pdf', bytes, filename);
    return data is Map ? Map<String, dynamic>.from(data) : <String, dynamic>{};
  }

  /// Kitobni yangilaydi.
  ///
  /// FAQAT berilgan maydonlar yuboriladi: server yuborilmagan
  /// maydonga tegmaydi. Hammasini yuborish yuborilmaganini
  /// o'chirib yuborardi.
  Future<void> updateBook(
    String id, {
    String? title,
    String? author,
    String? coverUrl,
    String? pdfUrl,
    String? text,
    bool? active,
  }) =>
      send('PATCH', '/books/$id', {
        if (title != null) 'title': title,
        if (author != null) 'author': author,
        if (coverUrl != null) 'cover_url': coverUrl,
        if (pdfUrl != null) 'pdf_url': pdfUrl,
        if (text != null) 'text': text,
        if (active != null) 'active': active,
      });

  Future<void> deleteBook(String id) => send('DELETE', '/books/$id');
  Future<List<dynamic>> restaurants() async =>
      (await send('GET', '/restaurants')) as List<dynamic>? ?? [];

  Future<Map<String, dynamic>> createRestaurant({
    required String name,
    required String address,
    required String phone,
    required String staffName,
    double lat = 41.0030,
    double lng = 71.2360,
    String password = '',
  }) async =>
      Map<String, dynamic>.from(await guarded('POST', '/admin/restaurants', {
        'name': name,
        'address': address,
        'phone': phone,
        'staff_name': staffName,
        'lat': lat,
        'lng': lng,
        if (password.isNotEmpty) 'password': password,
      }));

  /// Do'kon + unga kirish akkaunti (OnDex akkaunti: ilova va veb panelga
  /// SHU akkaunt bilan kiriladi). `password` bo'sh bo'lsa faqat SMS/Telegram kod.
  Future<Map<String, dynamic>> createStore({
    required String name,
    required String phone,
    required String category,
    String password = '',
  }) async =>
      Map<String, dynamic>.from(await guarded('POST', '/admin/stores', {
        'name': name,
        'phone': phone,
        'category': category,
        if (password.isNotEmpty) 'password': password,
      }));

  Future<void> deleteStore(String id) => guarded('DELETE', '/admin/stores/$id');

  // ── Qurt statistikasi (`internal/qurtorders`) — FAQAT o'qish ──
  //
  // Logistikani (kuryerlar, biriktirish, naqd pul) do'konning o'zi boshqaradi — OnDexPos
  // panelidagi "Logistika" bo'limida. Admin faqat umumiy raqamlarni ko'radi.

  /// Qurt ko'rsatkichlari: {orders_total, by_status, sold_tiyin, cash_held_tiyin,
  /// cash_settled_tiyin, couriers, stores: [...]}.
  Future<Map<String, dynamic>> qurtStats() async =>
      Map<String, dynamic>.from(await send('GET', '/admin/qurt/stats') as Map);

  /// Do'kon nomi va/yoki kategoriyasini o'zgartirish. Yangi kategoriya POS
  /// panelida egasi tokenini yangilaganda (qisqa muddatda) kuchga kiradi.
  Future<void> updateStore(String id, {String? name, String? category}) =>
      send('POST', '/admin/stores/$id', {
        if (name != null) 'name': name,
        if (category != null) 'category': category,
      });

  /// Do'kon akkauntlari: [{entity_id, user_id, name, phone}].
  Future<List<dynamic>> storeAccounts() async =>
      // ONDEXECOSY-507: katalogdan — restoran egasiga qo'shilgan do'konlar ham.
      (await send('GET', '/admin/stores')) as List<dynamic>? ?? [];

  Future<void> setRestaurantOpen(String id, bool open) =>
      send('POST', '/admin/restaurants/$id/open', {'open': open});

  Future<void> deleteRestaurant(String id) =>
      guarded('DELETE', '/admin/restaurants/$id');

  // ── Reklama/aksiya bannerlari (`internal/banners`) ──
  //
  // Mijoz ilovasining reklama bloklari (bosh sahifa, restoranlar, do'kon) shu yerdan
  // boshqariladi (Yandex Eats/Go uslubi). Rasm oldindan
  // `api.uploadImage(bytes, filename, type: 'cover')` orqali
  // yuklanadi — bu metodlar faqat tayyor URL'ni saqlaydi.

  Future<List<dynamic>> banners() async =>
      (await send('GET', '/admin/banners')) as List<dynamic>? ?? [];

  /// Joylashuvlar (backend `internal/banners` bilan AYNAN bir xil qiymatlar).
  static const bannerPlacements = ['menu', 'restaurant', 'store'];

  Future<Map<String, dynamic>> createBanner({
    required String imageUrl,
    String placement = 'restaurant',
    String title = '',
    String subtitle = '',
    String buttonText = '',
    String action = '',
    String restaurantId = '',
    bool active = true,
    int sortOrder = 0,
  }) async =>
      Map<String, dynamic>.from(await send('POST', '/admin/banners', {
        'image_url': imageUrl,
        'placement': placement,
        'title': title,
        'subtitle': subtitle,
        'button_text': buttonText,
        'action': action,
        'restaurant_id': restaurantId,
        'active': active,
        'sort_order': sortOrder,
      }));

  /// Tahrirlash HAR DOIM to'liq holatni yuboradi (server kelmagan maydonni
  /// "o'zgarishsiz" emas, bo'sh deb oladi).
  Future<Map<String, dynamic>> updateBanner(
    String id, {
    required String imageUrl,
    String placement = 'restaurant',
    String title = '',
    String subtitle = '',
    String buttonText = '',
    String action = '',
    String restaurantId = '',
    bool active = true,
    int sortOrder = 0,
  }) async =>
      Map<String, dynamic>.from(await send('POST', '/admin/banners/$id', {
        'image_url': imageUrl,
        'placement': placement,
        'title': title,
        'subtitle': subtitle,
        'button_text': buttonText,
        'action': action,
        'restaurant_id': restaurantId,
        'active': active,
        'sort_order': sortOrder,
      }));
  Future<void> deleteBanner(String id) => send('DELETE', '/admin/banners/$id');

  /// Restoran ma'lumotlarini tahrirlaydi. Har doim TO'LIQ holatni
  /// yuboradi (edit oynasi mavjud qiymatlar bilan oldindan to'ldirilgan).
  ///
  /// ┌─ REYTING/ETA PARAMETRLARI NEGA `required` ────────────────────────┐
  /// Server bu maydonlarni SHARTSIZ o'zlashtiradi. Ya'ni ular JSON'da
  /// bo'lmasa Go nol qiymat oladi va mavjud reyting/vaqt JIMGINA
  /// NOLLANADI — tahrir oynasida faqat nomni o'zgartirgan admin
  /// buni sezmasdi. `required` shu xatoni kompilyatsiya vaqtida
  /// to'xtatadi (standart qiymat qo'yilsa, kelajakdagi chaqiruvchi
  /// uni jimgina o'tkazib yuborardi).
  /// └───────────────────────────────────────────────────────────────────┘
  // `rating`/`rating_count`/`eta_min_minutes`/`eta_max_minutes` ENDI BU
  // YERDA YO'Q — ikkalasi ham haqiqiy buyurtma ma'lumotidan serverda
  // avtomatik hisoblanadi (`internal/ratings`, `internal/orders.
  // ComputeETARange`). Yuborilsa ham server ularni e'tiborsiz qoldiradi
  // (`routes_admin.go`).
  Future<Map<String, dynamic>> editRestaurant({
    required String id,
    required String name,
    required String address,
    required double lat,
    required double lng,
    String logoUrl = '',
    String coverUrl = '',
    String tags = '',
    // Restoran turi (`catalog.RestaurantKinds`). null — o'zgartirilmaydi.
    String? kind,
  }) async =>
      Map<String, dynamic>.from(await send('POST', '/admin/restaurants/$id', {
        if (kind != null) 'kind': kind,
        'name': name,
        'address': address,
        'lat': lat,
        'lng': lng,
        'logo_url': logoUrl,
        'cover_url': coverUrl,
        'tags': tags,
      }));

  // ── Qo'llab-quvvatlash: aloqa ma'lumotlari va restoranlar bilan chat ──

  /// Barcha panellarda ko'rinadigan aloqa ma'lumotlari.
  Future<Map<String, dynamic>> supportContacts() async =>
      Map<String, dynamic>.from(await send('GET', '/support/contacts') as Map);

  /// Saqlaydi. Server har maydonni QAT'IY tekshiradi va normallashtirilgan
  /// qiymatni qaytaradi (masalan Telegram "@" siz).
  Future<Map<String, dynamic>> saveSupportContacts(
          Map<String, dynamic> body) async =>
      Map<String, dynamic>.from(
          await send('PUT', '/admin/support/contacts', body) as Map);

  /// Xarita manbasi (`internal/mapprovider`) — butun tizim qaysi
  /// provayderdan (Google yoki OnDexMap) foydalanishi. DIQQAT: bu
  /// ChustApp'ning O'Z sozlamasi — yon paneldagi "OnDexMap" bo'limi
  /// (mahalla/ko'cha muharriri) bilan bog'liq EMAS, u butunlay alohida
  /// loyiha.
  Future<Map<String, dynamic>> mapModeConfig() async =>
      Map<String, dynamic>.from(
          await send('GET', '/admin/config/map-mode') as Map);

  /// `mode` — "google" yoki "ondexmap". Natija XOTIRADA darhol
  /// qo'llanadi (server qayta ishga tushirilmaydi).
  Future<Map<String, dynamic>> setMapModeConfig(String mode) async =>
      Map<String, dynamic>.from(
          await send('POST', '/admin/config/map-mode', {'mode': mode}) as Map);

  /// Suhbatlar (oxirgi xabar bo'yicha) + `unread_total`.
  Future<Map<String, dynamic>> supportThreads() async =>
      Map<String, dynamic>.from(
          await send('GET', '/admin/support/threads') as Map);

  Future<Map<String, dynamic>> supportSummary() async =>
      Map<String, dynamic>.from(
          await send('GET', '/admin/support/summary') as Map);

  Future<Map<String, dynamic>> supportMessages(String restaurantId,
      {int? before, int? after, int limit = 50}) async {
    final q = [
      'limit=$limit',
      if (before != null && before > 0) 'before=$before',
      if (after != null && after > 0) 'after=$after',
    ].join('&');
    return Map<String, dynamic>.from(await send('GET',
            '/admin/support/threads/${Uri.encodeComponent(restaurantId)}/messages?$q')
        as Map);
  }

  /// [clientId] — qayta urinishda AYNI qiymat: server ikkinchi xabar yaratmaydi.
  Future<Map<String, dynamic>> sendSupportMessage(
          String restaurantId, String body, String clientId) async =>
      Map<String, dynamic>.from(await send(
          'POST',
          '/admin/support/threads/${Uri.encodeComponent(restaurantId)}/messages',
          {'body': body, 'client_id': clientId}) as Map);

  Future<Map<String, dynamic>> markSupportRead(
          String restaurantId, int upToSeq) async =>
      Map<String, dynamic>.from(await send(
          'POST',
          '/admin/support/threads/${Uri.encodeComponent(restaurantId)}/read',
          {'up_to_seq': upToSeq}) as Map);

  /// Rasm + ixtiyoriy izoh (multipart). Server rasmni tekshiradi va qayta kodlaydi.
  Future<Map<String, dynamic>> sendSupportImage(String restaurantId,
      String body, String clientId, List<int> bytes, String filename) async {
    final data = await sendMultipart(
        'POST',
        '/admin/support/threads/${Uri.encodeComponent(restaurantId)}/messages',
        bytes,
        filename,
        fields: {'client_id': clientId, if (body.isNotEmpty) 'body': body},
        errorText: 'Rasm yuborilmadi — internetni tekshiring');
    return data is Map ? Map<String, dynamic>.from(data) : <String, dynamic>{};
  }

  /// Chatdagi rasm manzili — faqat admin tokeni bilan ochiladi.
  String supportAttachmentUrl(String restaurantId, String attachmentId) =>
      '$baseUrl/admin/support/threads/${Uri.encodeComponent(restaurantId)}/attachments/${Uri.encodeComponent(attachmentId)}';

  // ── KYC (A6): tashkilotlarni tasdiqlash — faqat OnDex ID admin sessiyasi ──

  /// Tashkilotlar. [status]: pending | active | rejected | suspended | ''.
  Future<List<Map<String, dynamic>>> organizations({String status = ''}) async {
    final q =
        status.isEmpty ? '' : '?status=${Uri.encodeQueryComponent(status)}';
    final d = await send('GET', '/v2/admin/organizations$q');
    return [
      for (final o in ((d as Map)['organizations'] as List? ?? const []))
        Map<String, dynamic>.from(o as Map),
    ];
  }

  /// KYC qarori: [decision] approve | reject | suspend. [stepUpCode] —
  /// Authenticator yoki tiklash kodi (server HAR qarorda talab qiladi).
  Future<Map<String, dynamic>> decideOrganization(String id, String decision,
          {String reason = '', required String stepUpCode}) async =>
      Map<String, dynamic>.from(await send(
          'POST', '/v2/admin/organizations/${Uri.encodeComponent(id)}/verify', {
        'decision': decision,
        'reason': reason,
        'stepup_code': stepUpCode,
      }) as Map);
}

final api = AdminApi();

/// Sessiya tokeni SAQLANADIGAN joy.
///
/// ┌─ TUZATILGAN NOSOZLIK (bug.md 2-band) ──────────────────────────────┐
/// Panel tokenni AVVAL to'g'ridan-to'g'ri `SharedPreferences` ga
/// yozardi — shifrlanmagan faylga. Windows'da bu `%APPDATA%` ichidagi
/// oddiy JSON: foydalanuvchi nomidan ishlayotgan istalgan jarayon,
/// zaxira nusxa yoki fayl menejeri uni o'qiy oladi.
///
/// Bu eng imtiyozli kalit edi: admin tokeni butun platformaga kirish
/// beradi (restoran yaratish/o'chirish, kuryer tasdiqlash, mijozlar
/// ro'yxati) va 30 kun amal qiladi. Mijoz, kuryer va affitsiant
/// ilovalari esa allaqachon shifrlangan omborni ishlatardi.
///
/// `TokenStore` `ondex_core` da va u `flutter_secure_storage` ga
/// bog'liq — ya'ni paket panelga TRANZITIV ravishda allaqachon
/// yetib kelgan, `pubspec.yaml` ga hech narsa qo'shish shart emas.
///
/// Eski `SharedPreferences` yozuvi birinchi o'qishda avtomatik
/// ko'chiriladi va shifrlanmagan nusxa O'CHIRILADI — foydalanuvchi
/// qayta login qilmaydi (`TokenStore.read()` izohiga qarang).
/// └────────────────────────────────────────────────────────────────────┘
const adminTokenStore = TokenStore('admin_token');

/// Rasm manzilini ko'rsatishga tayyorlaydi.
///
/// Mantiq `ondex_core` da (`coreFullImageUrl`) — bu yerda faqat shu
/// ilovaning `baseUrl` i bog'lanadi. Ilgari bu funksiya to'rt ilovada
/// qo'lda takrorlangan edi.
String imageUrl(String? path) => coreFullImageUrl(path, baseUrl);
