import 'dart:async';

import 'package:flutter/material.dart';
import 'package:google_maps_flutter/google_maps_flutter.dart' show LatLng;
import 'package:url_launcher/url_launcher.dart';

import '../api.dart';
import '../payment_nav_policy.dart' show isAcceptablePayUrl;
import '../tablebill/bill_screen.dart';
import 'ar_table_screen.dart';
import '../live.dart';
import '../widgets/common.dart';
import '../delivery_tracking.dart';
import '../widgets/courier_tracking_map.dart';
import '../widgets/order_status.dart';
import '../widgets/page_sheet.dart';
import '../widgets/sheet_page.dart';
import '../widgets/product_grid.dart' show discountLineLabel;
import 'catalog_screen.dart' show kBrand;
import 'ondex_map_screen.dart';
import 'payment_webview_screen.dart';

/// Buyurtma kuzatuvi — NATIVE (mobil oqimdagi OXIRGI WebView shu edi).
///
/// ┌─ JONLI YANGILANISH ───────────────────────────────────────────────┐
/// Holat WebSocket orqali keladi (`lib/live.dart` — butun ilova uchun
/// bitta kanal). Zaxira so'rov sikli `LiveRefresher` ichida: soket
/// ulangan bo'lsa siyrak, uzilgan bo'lsa tez-tez.
///
/// Qayta ulanish mantig'i BU YERDA YOZILMAGAN — u `ondex_core` da,
/// bitta joyda (eksponensial backoff + jitter bilan).
/// └───────────────────────────────────────────────────────────────────┘
class TrackingScreen extends StatefulWidget {
  final String orderId;

  const TrackingScreen({super.key, required this.orderId});

  @override
  State<TrackingScreen> createState() => _TrackingScreenState();
}

/// To'lov kutayotgan buyurtma uchun ogohlantirish.
///
/// ┌─ NEGA ALOHIDA KARTOCHKA ──────────────────────────────────────────┐
/// Karta tanlangan buyurtma pul bloklanmaguncha OSHXONAGA TUSHMAYDI.
/// Mijoz to'lov oynasini yopib yuborsa, buyurtma jimgina kutib turardi
/// va u "buyurtma qabul qilindi" deb o'ylab qolardi. Shuning uchun
/// holat ochiq aytiladi va qayta to'lash tugmasi beriladi.
/// └───────────────────────────────────────────────────────────────────┘
class _AwaitingPaymentCard extends StatelessWidget {
  final VoidCallback onPay;
  final bool busy;
  final String? error;

  const _AwaitingPaymentCard({
    required this.onPay,
    required this.busy,
    required this.error,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: AppPalette.warningTint,
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: AppPalette.warningBorder),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Row(
            children: [
              Icon(Icons.credit_card, size: 20, color: AppPalette.warningInk),
              SizedBox(width: 8),
              Expanded(
                child: Text(
                  'To\'lov kutilmoqda',
                  style: TextStyle(
                    fontWeight: FontWeight.bold,
                    color: AppPalette.warningInk,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 6),
          const Text(
            'Buyurtma restoranga YUBORILMAGAN. To\'lovni yakunlaganingizdan '
            'keyin u avtomatik oshxonaga tushadi.\n\n'
            'Pul darhol yechilmaydi — u vaqtincha bloklanadi va restoran '
            'buyurtmani qabul qilgandagina yechiladi.',
            style: TextStyle(
              fontSize: 13,
              height: 1.4,
              color: AppPalette.warningInk,
            ),
          ),
          if (error != null) ...[
            const SizedBox(height: 8),
            Text(
              error!,
              style: const TextStyle(fontSize: 12.5, color: AppPalette.danger),
            ),
          ],
          const SizedBox(height: 12),
          SizedBox(
            height: 46,
            width: double.infinity,
            child: FilledButton.icon(
              style: FilledButton.styleFrom(
                backgroundColor: kBrand,
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(12),
                ),
              ),
              onPressed: busy ? null : onPay,
              icon:
                  busy
                      ? const SizedBox(
                        height: 16,
                        width: 16,
                        child: CircularProgressIndicator(
                          strokeWidth: 2,
                          color: Colors.white,
                        ),
                      )
                      : const Icon(Icons.lock_outline, size: 18),
              label: Text(busy ? 'Ochilmoqda…' : 'To\'lovni yakunlash'),
            ),
          ),
        ],
      ),
    );
  }
}

class _TrackingScreenState extends State<TrackingScreen> {
  Map<String, dynamic>? _order;
  bool _loading = true;
  String? _error;
  late final LiveRefresher _live;

  /// Kuryerning oxirgi ma'lum joylashuvi: ekran ochilganda
  /// `GET /orders/{id}` dan, keyin jonli `courier_location` hodisalaridan.
  ///
  /// `LiveRefresher` ga `courier_location` QO'SHILMAGAN: u har ~10 soniyada
  /// keladi va butun buyurtmani qayta so'rashga arzimaydi — faqat belgi siljiydi.
  ///
  /// `ValueNotifier` (optimizatsiya, 2026-09-15): har ~10 soniyadagi
  /// joylashuv faqat XARITANI yangilaydi — avval `setState` butun sahifani
  /// (taom rasmlari ro'yxati bilan) qayta qurardi.
  final _courierPos = ValueNotifier<LatLng?>(null);
  StreamSubscription<Map<String, dynamic>>? _courierSub;

  /// Yetkazish yo'li va qolgan vaqt (`GET /orders/{id}/tracking`) — kuryer
  /// taomni olgandan keyin va yetkazilgach. Faqat xarita tinglaydi.
  final _tracking = ValueNotifier<DeliveryTracking?>(null);
  DateTime? _trackingAt;
  String? _trackedStatus;
  bool _trackingBusy = false;

  /// Karta to'lovi holati (to'lov sahifasi yopilib qolgan holat uchun).
  bool _paying = false;
  String? _payError;

  /// Mijoz shu buyurtma uchun qo'ygan baho. `null` — hali so'ralmagan
  /// YOKI hali baho yo'q (ikkalasi ham bir xil ko'rinadi — buyurtma
  /// tugagach so'raladi, `_maybeLoadRating`).
  Map<String, dynamic>? _myRating;
  /// Serverdan javob kelganmi (baho bor/yo'q — ikkalasi ham shu bilan
  /// belgilanadi). `false` bo'lsa karta umuman chizilmaydi — aks holda
  /// yulduzcha tanlagich bir lahza chaqnab, "rahmat" holatiga
  /// almashib qolardi.
  bool _ratingKnown = false;
  bool _ratingLoading = false;
  String? _ratingError;
  /// Hali YUBORILMAGAN tanlov — mijoz yulduzchani bosadi, keyin
  /// "Baholash" tugmasi bilan tasdiqlaydi (`image/reyting.png`
  /// namunasidagi kabi, bitta bosishda darhol yuborish o'rniga).
  int _pendingStars = 0;

  /// "Stolni kameraga tuting" taklifi BIR MARTA ko'rsatiladi.
  ///
  /// Ro'yxat har 15-20 soniyada qayta yuklanadi (`LiveRefresher`);
  /// bayroqsiz taklif har yangilanishda qayta ochilib, mijozni
  /// bezovta qilardi.
  bool _arPromptShown = false;

  /// Shu buyurtmadagi 3D modeli bor taomlar. FAQAT stol
  /// buyurtmasida — yetkazib berishda mijoz stol oldida emas.
  List<ArDish> get _arDishes {
    final o = _order;
    if (o == null) return const [];
    if ((o['type'] as String?) != 'dine_in') return const [];
    return ArDish.fromOrder(o);
  }

  @override
  void initState() {
    super.initState();
    _load();
    customerLive.start();
    _live = LiveRefresher(
      bus: customerLive,
      onRefresh: _load,
      // Faqat SHU buyurtmaga tegishli hodisalar.
      types: const {'order_status', 'courier_assigned', 'dispatch_failed'},
    )..start();
    _courierSub = customerLive.events.listen((e) {
      final p = courierPointFromEvent(e, widget.orderId);
      if (p == null || !mounted) return;
      final o = _order;
      if (o == null || !courierTrackable(o)) return;
      _courierPos.value = p;
      // Yo'l va qolgan vaqt ham yangilanadi (so'rov 15 soniyada bittadan
      // oshmaydi, server esa Google'ga 30 soniyada bir boradi).
      _refreshTracking();
    });
  }

  @override
  void dispose() {
    _live.dispose();
    _courierSub?.cancel();
    _courierPos.dispose();
    _tracking.dispose();
    super.dispose();
  }

  Future<void> _refreshTracking({bool force = false}) async {
    final o = _order;
    if (o == null || !deliveryMapVisible(o) || _trackingBusy) return;
    final status = o['status'] as String?;
    // Taom olinmaguncha yo'l chizilmaydi (server ham bermaydi).
    if (status != 'picked_up' && status != 'delivered') return;
    final previous = _tracking.value;
    final last = _trackingAt;
    if (!force) {
      // Yetkazilgan buyurtmaning yo'li o'zgarmaydi — bir marta olinadi.
      if (status == 'delivered' && previous?.phase == TrackingPhase.delivered) {
        return;
      }
      if (last != null &&
          DateTime.now().difference(last) < const Duration(seconds: 15)) {
        return;
      }
    }
    _trackingBusy = true;
    try {
      // A→B yo'li bir marta yuklanadi; keyin faqat kuryer, qolgan yo'l va vaqt.
      final planned = previous?.plannedRoute;
      final t = await api.orderTracking(
        widget.orderId,
        withPlanned: planned == null,
      );
      if (!mounted) return;
      _tracking.value = t?.keepStaticFrom(previous);
      _trackingAt = DateTime.now();
      _trackedStatus = status;
    } catch (_) {
      // Tarmoq xatosi — oldingi xarita va vaqt qoladi, keyingi hodisada
      // qayta so'raladi.
    } finally {
      _trackingBusy = false;
    }
  }

  /// Buyurtma berilgandan keyin "Stolni kameraga tuting" taklifi.
  ///
  /// Taklif SHU YERDA, buyurtma yuklangandan keyin chiqadi (checkout
  /// ekranida emas): u paytda buyurtma tarkibi hali serverdan
  /// olinmagan va qaysi taomda 3D borligi noma'lum bo'ladi.
  void _maybePromptAr() {
    if (_arPromptShown) return;
    final dishes = _arDishes;
    if (dishes.isEmpty) return;
    _arPromptShown = true;

    // Ekran chizilib bo'lgach ochiladi: `_load` `initState` dan ham
    // chaqiriladi va o'sha paytda dialog ochib bo'lmaydi.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      showDialog<void>(
        context: context,
        builder:
            (ctx) => _ArPromptDialog(
              count: dishes.length,
              onOpen: () {
                Navigator.pop(ctx);
                _openAr();
              },
            ),
      );
    });
  }

  void _openAr() {
    final dishes = _arDishes;
    if (dishes.isEmpty) return;
    Navigator.of(
      context,
    ).push(MaterialPageRoute(builder: (_) => ArTableScreen(dishes: dishes)));
  }

  Future<void> _load() async {
    try {
      final o = await api.getOrder(widget.orderId);
      if (!mounted) return;
      setState(() {
        _order = o;
        _loading = false;
        _error = null;
      });
      // Yetkazma tugagan — kuryer joylashuvi endi bu mijozga tegishli emas.
      _courierPos.value =
          courierTrackable(o)
              ? (courierPointFromOrder(o) ?? _courierPos.value)
              : null;
      _maybePromptAr();
      // Holat o'zgarsa (kuryer oldi / yetkazildi) — darhol, kutmasdan.
      _refreshTracking(force: o['status'] != _trackedStatus);
      _maybeLoadRating(o);
      _maybeLoadReceipt(o);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        // Buyurtma ALLAQACHON ko'rsatilgan bo'lsa uni o'chirmaymiz —
        // tarmoq uzilgani uchun mijoz holatini yo'qotmasligi kerak.
        if (_order == null) {
          _error = errorText(e, 'Buyurtmani ochib bo\'lmadi');
        }
      });
    }
  }

  /// To'lov kutayotgan KARTA buyurtmasimi.
  ///
  /// Server `payment_state` ni faqat karta buyurtmasida to'ldiradi,
  /// shuning uchun naqd buyurtmada bu hech qachon rost bo'lmaydi.
  static bool _awaitingPayment(Map<String, dynamic> o) {
    final method = (o['payment_method'] as String?) ?? '';
    final state = (o['payment_state'] as String?) ?? '';
    return method == 'card' && state != 'held' && state != 'paid';
  }

  /// Fiskal chek havolasi (ONDEXECOSY-702). Server uni faqat pul yechilgan
  /// onlayn to'lovda beradi; bitta urinishdan keyin yana so'ralmaydi.
  String? _receiptUrl;
  bool _receiptFetched = false;

  void _maybeLoadReceipt(Map<String, dynamic> o) {
    if (_receiptFetched) return;
    final method = (o['payment_method'] as String?) ?? '';
    final state = (o['payment_state'] as String?) ?? '';
    if (method != 'card' || (state != 'held' && state != 'paid')) return;
    _receiptFetched = true;
    api
        .paymentStatus((o['id'] as String?) ?? widget.orderId)
        .then((p) {
          final url = (p['receipt_url'] as String?) ?? '';
          if (!mounted || !isReceiptUrl(url)) {
            // Chek hali kelmagan bo'lishi mumkin (shlyuz kechiktiradi) -
            // keyingi yangilanishda yana so'raladi.
            if (url.isEmpty) _receiptFetched = false;
            return;
          }
          setState(() => _receiptUrl = url);
        })
        .catchError((_) {
          _receiptFetched = false;
        });
  }

  Future<void> _openReceipt() async {
    final url = _receiptUrl;
    if (url == null) return;
    await launchUrl(Uri.parse(url), mode: LaunchMode.externalApplication);
  }

  bool _ratingFetched = false;

  /// Buyurtma yetkazilgan/stolga berilgandan keyin mijozning bahosini
  /// BIR MARTA so'raydi (`LiveRefresher` har safar `_load` ni qayta
  /// chaqirgani uchun — aks holda har 15-20 soniyada takror so'rov
  /// ketardi).
  void _maybeLoadRating(Map<String, dynamic> o) {
    if (_ratingFetched) return;
    final status = (o['status'] as String?) ?? '';
    if (status != 'delivered' && status != 'served') return;
    _ratingFetched = true;
    final id = (o['id'] as String?) ?? widget.orderId;
    api
        .getOrderRating(id)
        .then((rt) {
          if (!mounted) return;
          setState(() {
            _myRating = rt;
            _ratingKnown = true;
          });
        })
        .catchError((_) {
          // Tarmoq xatosi — baho blokini ko'rsatmaymiz, keyingi
          // yangilanishda qayta so'raladi.
          _ratingFetched = false;
        });
  }

  Future<void> _submitRating(int stars) async {
    if (_ratingLoading) return;
    setState(() {
      _ratingLoading = true;
      _ratingError = null;
    });
    try {
      final rt = await api.submitOrderRating(widget.orderId, stars);
      if (!mounted) return;
      setState(() {
        _myRating = rt;
        _ratingLoading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _ratingLoading = false;
        _ratingError = errorText(e, 'Bahoni yuborib bo\'lmadi');
      });
    }
  }

  /// To'lov sahifasini QAYTA ochadi.
  ///
  /// Mijoz to'lov oynasini yopib yuborgan yoki to'lov bank tomonda
  /// uzilib qolgan bo'lishi mumkin (masalan "takroriy SMS xabarlarining
  /// maksimal soni"). Shuning uchun bu yerda `retry: true` yuboriladi —
  /// server eski urinishni yopib, YANGI tranzaksiya ochadi. Aks holda
  /// mijoz o'sha o'lik havolaga qaytaverib tuzoqqa tushib qolardi.
  Future<void> _payAgain() async {
    if (_paying) return;
    setState(() {
      _paying = true;
      _payError = null;
    });
    try {
      final p = await api.startPayment(widget.orderId, retry: true);
      final url = (p['pay_url'] as String?) ?? '';
      // Faqat https (bug.md 85d).
      if (!isAcceptablePayUrl(url)) throw Exception('to\'lov havolasi yaroqsiz');
      if (!mounted) return;
      await Navigator.of(context).push<bool>(
        MaterialPageRoute(
          builder:
              (_) => PaymentWebViewScreen(
                payUrl: url,
                returnUrl: (p['return_url'] as String?) ?? '',
              ),
        ),
      );
      if (!mounted) return;
      setState(() => _paying = false);
      // Oyna yopilishi to'lov o'tganini bildirmaydi — serverdan
      // haqiqiy holatni so'raymiz.
      await _load();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _paying = false;
        _payError = errorText(e, 'To\'lov sahifasini ochib bo\'lmadi');
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final o = _order;

    return SheetPage(
      child: Scaffold(
        backgroundColor: Colors.white,
        appBar: PageAppBar(
          title:
              o == null
                  ? 'Buyurtma'
                  : '№ ${(o['order_number'] as String?) ?? ''}',
        ),
        body:
            _loading && o == null
                ? const Center(child: CircularProgressIndicator())
                : _error != null && o == null
                ? ErrorView(message: _error!, onRetry: _load)
                : RefreshIndicator(
                  color: kBrand,
                  onRefresh: _load,
                  child: ListView(
                    padding: const EdgeInsets.fromLTRB(16, 12, 16, 32),
                    children: [
                      _PlacedAt(order: o!),
                      const SizedBox(height: 12),
                      // To'lov kutayotgan buyurtma — eng tepada, chunki
                      // bu yerda mijozdan HARAKAT talab qilinadi.
                      if (_awaitingPayment(o)) ...[
                        _AwaitingPaymentCard(
                          onPay: _payAgain,
                          busy: _paying,
                          error: _payError,
                        ),
                        const SizedBox(height: 14),
                      ],
                      _StatusHeader(
                        order: o,
                        givenStars: (_myRating?['stars'] as num?)?.toInt(),
                      ),
                      // Olib ketish (Plane 475): olish kodi va restoranga yo'l.
                      if ((o['type'] as String?) == 'pickup' &&
                          !const {'delivered', 'cancelled', 'rejected', 'not_picked_up'}.contains(o['status']) &&
                          !_awaitingPayment(o)) ...[
                        const SizedBox(height: 12),
                        _PickupCodeCard(order: o),
                      ],
                      // RS-5: stolda hisobni o'z telefonidan to'lash (teng yoki o'z taomlari).
                      if ((o['type'] as String?) == 'dine_in' &&
                          !const {'cancelled', 'rejected'}.contains(o['status'])) ...[
                        const SizedBox(height: 12),
                        SizedBox(
                          width: double.infinity,
                          child: FilledButton.icon(
                            key: const ValueKey('open-table-bill'),
                            style: FilledButton.styleFrom(backgroundColor: kBrand, minimumSize: const Size.fromHeight(48)),
                            onPressed: () => Navigator.of(context).push(sheetRoute(BillScreen(orderId: o['id'] as String))),
                            icon: const Icon(Icons.receipt_long_outlined),
                            label: const Text('Hisobni to\'lash'),
                          ),
                        ),
                      ],
                      // Baho qo'yilgach bu karta BUTUNLAY yo'qoladi —
                      // natija endi yuqoridagi "Yetkazildi!" blokida
                      // ko'rinadi, ikki marta ko'rsatish shart emas.
                      if (_canRate(o) && _ratingKnown && _myRating == null) ...[
                        const SizedBox(height: 16),
                        _RatingCard(
                          rating: _myRating,
                          pendingStars: _pendingStars,
                          loading: _ratingLoading,
                          error: _ratingError,
                          onSelect:
                              (n) => setState(() => _pendingStars = n),
                          onSubmit: () => _submitRating(_pendingStars),
                        ),
                      ],
                      // ── Stolda AR ko'rish ──
                      //
                      // Faqat STOL buyurtmasida va faqat 3D modeli bor
                      // taom bo'lsa. Holat tepasida turadi: mijoz
                      // taomni kutayotgan paytda aynan shu qiziq.
                      if (_arDishes.isNotEmpty) ...[
                        const SizedBox(height: 16),
                        _ArCard(count: _arDishes.length, onOpen: _openAr),
                      ],
                      const SizedBox(height: 22),
                      _Timeline(order: o),
                      const SizedBox(height: 22),
                      _ItemsCard(order: o),
                      if (_receiptUrl != null) ...[
                        const SizedBox(height: 14),
                        _ReceiptCard(onOpen: _openReceipt),
                      ],
                      const SizedBox(height: 14),
                      _WhereCard(order: o),
                      // Kuryer biriktirilgach — xarita, "Yetkazib berish"
                      // blokining ostida. Yetkazilgandan keyin ham qoladi:
                      // A→B yo'li buyurtmaga biriktirilgan.
                      if (deliveryMapVisible(o)) ...[
                        const SizedBox(height: 14),
                        CourierTrackingMap(
                          orderStatus: (o['status'] as String?) ?? '',
                          courier: _courierPos,
                          destination: parseGeoPoint(
                            o['delivery_lat'],
                            o['delivery_lng'],
                          ),
                          tracking: _tracking,
                          courierName: (o['courier_name'] as String?) ?? '',
                        ),
                      ],
                      if (_isFinished(o)) ...[
                        const SizedBox(height: 26),
                        SizedBox(
                          height: 52,
                          child: FilledButton(
                            style: FilledButton.styleFrom(
                              backgroundColor: kBrand,
                              shape: RoundedRectangleBorder(
                                borderRadius: BorderRadius.circular(14),
                              ),
                            ),
                            // Buyurtma tugagan — bu ekranda qiladigan
                            // ish qolmadi. Vebda ham shu tugma bor.
                            onPressed:
                                () => Navigator.of(
                                  context,
                                ).popUntil((r) => r.isFirst),
                            child: const Text(
                              'Bosh sahifaga qaytish',
                              style: TextStyle(
                                fontSize: 16,
                                fontWeight: FontWeight.bold,
                              ),
                            ),
                          ),
                        ),
                      ],
                    ],
                  ),
                ),
      ),
    );
  }
}

// ═══════════════════════════════════════════════════════════════════

/// "Stolni kameraga tuting" taklifi — buyurtma berilgandan keyin
/// bir marta chiqadi.
class _ArPromptDialog extends StatelessWidget {
  const _ArPromptDialog({required this.count, required this.onOpen});

  final int count;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(18)),
      contentPadding: const EdgeInsets.fromLTRB(24, 26, 24, 8),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 64,
            height: 64,
            decoration: BoxDecoration(
              color: kBrand.withValues(alpha: 0.12),
              shape: BoxShape.circle,
            ),
            child: const Icon(
              Icons.photo_camera_rounded,
              color: kBrand,
              size: 30,
            ),
          ),
          const SizedBox(height: 16),
          const Text(
            'Stolni kameraga tuting',
            textAlign: TextAlign.center,
            style: TextStyle(fontSize: 19, fontWeight: FontWeight.bold),
          ),
          const SizedBox(height: 8),
          Text(
            count == 1
                ? 'Buyurtma qilgan taomingizni stol ustida, haqiqiy '
                    'o\'lchamda ko\'rishingiz mumkin.'
                : 'Buyurtma qilgan $count ta taomingizni stol ustida, '
                    'haqiqiy o\'lchamda ko\'rishingiz mumkin.',
            textAlign: TextAlign.center,
            style: const TextStyle(
              fontSize: 13.5,
              color: AppPalette.textMuted,
              height: 1.45,
            ),
          ),
        ],
      ),
      actionsPadding: const EdgeInsets.fromLTRB(16, 8, 16, 14),
      actions: [
        Column(
          children: [
            SizedBox(
              width: double.infinity,
              height: 46,
              child: FilledButton.icon(
                onPressed: onOpen,
                style: FilledButton.styleFrom(
                  backgroundColor: kBrand,
                  shape: RoundedRectangleBorder(
                    borderRadius: BorderRadius.circular(12),
                  ),
                ),
                icon: const Icon(Icons.view_in_ar_rounded, size: 19),
                label: const Text(
                  'Ko\'rish',
                  style: TextStyle(fontSize: 15, fontWeight: FontWeight.bold),
                ),
              ),
            ),
            TextButton(
              onPressed: () => Navigator.pop(context),
              style: TextButton.styleFrom(
                foregroundColor: AppPalette.textFaint,
              ),
              child: const Text('Keyinroq'),
            ),
          ],
        ),
      ],
    );
  }
}

/// Kuzatuv ekranidagi doimiy AR kartochkasi — taklif oynasi yopilgan
/// bo'lsa ham mijoz uni istalgan paytda ochishi kerak.
class _ArCard extends StatelessWidget {
  const _ArCard({required this.count, required this.onOpen});

  final int count;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: AppPalette.brandTint,
      borderRadius: BorderRadius.circular(14),
      child: InkWell(
        onTap: onOpen,
        borderRadius: BorderRadius.circular(14),
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: Row(
            children: [
              const Icon(Icons.view_in_ar_rounded, color: kBrand, size: 24),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    const Text(
                      'Stolda ko\'rish',
                      style: TextStyle(
                        fontSize: 14.5,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      count == 1
                          ? 'Taomni kamera orqali stol ustida ko\'ring'
                          : '$count ta taomni kamera orqali ko\'ring',
                      style: const TextStyle(
                        fontSize: 12.5,
                        color: AppPalette.textMuted,
                      ),
                    ),
                  ],
                ),
              ),
              const Icon(Icons.chevron_right, color: kBrand),
            ],
          ),
        ),
      ),
    );
  }
}

/// Buyurtma tugagan (yoki bekor bo'lgan) — bu ekranda qiladigan ish
/// qolmadi.
bool _isFinished(Map<String, dynamic> o) {
  final s = (o['status'] as String?) ?? '';
  return s == 'delivered' ||
      s == 'served' ||
      s == 'cancelled' ||
      s == 'rejected';
}

/// Baholash bloki faqat HAQIQATAN tugagan (yetkazilgan/stolga
/// berilgan) buyurtmada — bekor qilingan yoki rad etilgan buyurtmada
/// baholaydigan tajriba yo'q (`internal/httpapi/routes_ratings.go`
/// ham bunday buyurtmani 409 bilan rad etadi).
bool _canRate(Map<String, dynamic> o) {
  final s = (o['status'] as String?) ?? '';
  return s == 'delivered' || s == 'served';
}

/// Buyurtmadan keyingi baholash bloki — `image/reyting.png` namunasiga
/// mos: chapda OnDex maskoti, o'ngda sarlavha, izoh, oq quticha
/// ichidagi yulduzchalar va "Baholash" tugmasi.
///
/// ┌─ IKKI BOSQICH: TANLASH, KEYIN YUBORISH ────────────────────────────┐
/// Yulduzcha bosilganda DARHOL yuborilmaydi (oldingi versiyada shunday
/// edi) — endi namunadagi kabi avval tanlanadi (`pendingStars`,
/// `onSelect`), keyin "Baholash" tugmasi bilan tasdiqlanadi
/// (`onSubmit`). Bu xato bosishni tuzatish imkonini beradi.
/// └───────────────────────────────────────────────────────────────────┘
class _RatingCard extends StatelessWidget {
  final Map<String, dynamic>? rating;
  final int pendingStars;
  final bool loading;
  final String? error;
  final ValueChanged<int> onSelect;
  final VoidCallback onSubmit;

  const _RatingCard({
    required this.rating,
    required this.pendingStars,
    required this.loading,
    required this.error,
    required this.onSelect,
    required this.onSubmit,
  });

  @override
  Widget build(BuildContext context) {
    final given = (rating?['stars'] as num?)?.toInt() ?? 0;
    final rated = given > 0;
    // Ko'rsatiladigan yulduz soni: baholangan bo'lsa server qiymati
    // (o'zgarmas), aks holda hali yuborilmagan tanlov.
    final shown = rated ? given : pendingStars;

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.fromLTRB(12, 16, 14, 16),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(24),
        boxShadow: [
          BoxShadow(
            color: Colors.black.withValues(alpha: 0.06),
            blurRadius: 18,
            offset: const Offset(0, 6),
          ),
        ],
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.center,
        children: [
          Image.asset(
            'assets/illustrations/rating_mascot.png',
            width: 84,
            fit: BoxFit.contain,
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  rated ? 'Rahmat!' : 'Buyurtmani oldingizmi?',
                  style: const TextStyle(
                    fontSize: 17,
                    fontWeight: FontWeight.w800,
                    color: AppPalette.ink,
                  ),
                ),
                const SizedBox(height: 4),
                Text(
                  rated
                      ? 'Bahoyingiz qabul qilindi, rahmat!'
                      : 'Sizning fikringiz biz uchun juda muhim!',
                  style: const TextStyle(
                    fontSize: 12,
                    height: 1.35,
                    color: AppPalette.textFaint,
                  ),
                ),
                const SizedBox(height: 14),
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    for (var i = 1; i <= 5; i++) ...[
                      if (i > 1) const SizedBox(width: 5),
                      GestureDetector(
                        onTap:
                            rated || loading ? null : () => onSelect(i),
                        child: Container(
                          width: 28,
                          height: 28,
                          decoration: BoxDecoration(
                            color:
                                i <= shown
                                    ? AppPalette.warningTint
                                    : AppPalette.surfaceMuted,
                            borderRadius: BorderRadius.circular(8),
                          ),
                          child: Icon(
                            Icons.star_rounded,
                            size: 17,
                            color:
                                i <= shown
                                    ? AppPalette.rating
                                    : AppPalette.iconDisabled,
                          ),
                        ),
                      ),
                    ],
                  ],
                ),
                if (!rated) ...[
                  const SizedBox(height: 14),
                  SizedBox(
                    width: double.infinity,
                    height: 44,
                    child: FilledButton(
                      style: FilledButton.styleFrom(
                        backgroundColor:
                            pendingStars > 0
                                ? kBrand
                                : AppPalette.border,
                        shape: RoundedRectangleBorder(
                          borderRadius: BorderRadius.circular(14),
                        ),
                      ),
                      onPressed:
                          pendingStars > 0 && !loading ? onSubmit : null,
                      child:
                          loading
                              ? const SizedBox(
                                height: 18,
                                width: 18,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                  color: Colors.white,
                                ),
                              )
                              : Row(
                                mainAxisAlignment:
                                    MainAxisAlignment.center,
                                children: [
                                  Icon(
                                    Icons.star_rounded,
                                    size: 16,
                                    color:
                                        pendingStars > 0
                                            ? Colors.white
                                            : AppPalette.textFaint,
                                  ),
                                  const SizedBox(width: 6),
                                  Text(
                                    'Baholash',
                                    style: TextStyle(
                                      fontSize: 14,
                                      fontWeight: FontWeight.bold,
                                      color:
                                          pendingStars > 0
                                              ? Colors.white
                                              : AppPalette.textFaint,
                                    ),
                                  ),
                                  const SizedBox(width: 6),
                                  Icon(
                                    Icons.arrow_forward_rounded,
                                    size: 16,
                                    color:
                                        pendingStars > 0
                                            ? Colors.white
                                            : AppPalette.textFaint,
                                  ),
                                ],
                              ),
                    ),
                  ),
                ],
                if (error != null) ...[
                  const SizedBox(height: 8),
                  Text(
                    error!,
                    style: const TextStyle(
                      fontSize: 12,
                      color: AppPalette.danger,
                    ),
                  ),
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// "№ ... · 14:32 da joylandi" — vebdagi sarlavha ostidagi qator.
class _PlacedAt extends StatelessWidget {
  final Map<String, dynamic> order;
  const _PlacedAt({required this.order});

  @override
  Widget build(BuildContext context) {
    final number = (order['order_number'] as String?) ?? '';
    final at = DateTime.tryParse((order['created_at'] as String?) ?? '');
    if (number.isEmpty && at == null) return const SizedBox.shrink();

    final parts = <String>[
      if (number.isNotEmpty) number,
      if (at != null)
        '${at.toLocal().hour.toString().padLeft(2, '0')}:'
            '${at.toLocal().minute.toString().padLeft(2, '0')} da joylandi',
    ];
    return Text(
      parts.join('  ·  '),
      style: const TextStyle(fontSize: 13, color: AppPalette.textMuted),
    );
  }
}

/// Holat kartasi — MARKAZLASHGAN va holat rangida bo'yalgan.
///
/// Avval bu chapga tekislangan oddiy qator edi. Vebda esa u sahifaning
/// eng ko'zga tashlanadigan elementi (`rounded-2xl p-5 text-center`) —
/// mijoz ekranni ochganda birinchi navbatda "buyurtmam qay holatda?"
/// degan savolga javob izlaydi.
class _StatusHeader extends StatelessWidget {
  final Map<String, dynamic> order;
  /// Mijoz qo'ygan baho (1-5), hali baholanmagan bo'lsa `null`. Faqat
  /// yetkazilgan/stolga berilgan holatda ishlatiladi — boshqa
  /// holatlarda e'tiborga olinmaydi.
  final int? givenStars;
  const _StatusHeader({required this.order, this.givenStars});

  @override
  Widget build(BuildContext context) {
    final status = (order['status'] as String?) ?? '';
    final isDineIn = (order['type'] as String?) == 'dine_in';
    final isPickup = (order['type'] as String?) == 'pickup';
    // Ikonka endi ishlatilmaydi — maskot surati o'rniga qo'yildi
    // (pastga qarang), shuning uchun `_` bilan e'tiborsiz qoldiriladi.
    final (label, _, color) = statusStyleOf(status, dineIn: isDineIn, pickup: isPickup);
    final courierId = (order['courier_id'] as String?) ?? '';
    // Ism serverdan (`courier_name`, faqat ismi). Ichki ID (masalan
    // "staff-5f1c…") mijozga HECH QACHON ko'rsatilmaydi.
    final courierName = ((order['courier_name'] as String?) ?? '').trim();
    final table = (order['table_label'] as String?) ?? '';
    final partySize = (order['party_size'] as num?)?.toInt() ?? 0;

    // ┌─ YETKAZILGAN/STOLGA BERILGAN — MAXSUS KO'RINISH ──────────────────┐
    // `image/yetkazildi.png` namunasiga mos: maskot + sarlavha/izoh +
    // holat belgisi, pastida esa — FAQAT baho allaqachon qo'yilgan
    // bo'lsa — berilgan yulduzlar (o'qish rejimida, bosilmaydi; haqiqiy
    // baholash `_RatingCard` da, bu yerda faqat NATIJA ko'rsatiladi).
    // └────────────────────────────────────────────────────────────────────┘
    if (status == 'delivered' || status == 'served') {
      final title = isDineIn ? 'Stolga berildi!' : (isPickup ? 'Berildi!' : 'Yetkazildi!');
      final subtitle =
          isDineIn
              ? 'Taomingiz stolingizga olib kelindi.'
              : (isPickup
                  ? 'Buyurtmangizni oldingiz. Yoqimli ishtaha!'
                  : 'Buyurtmangiz muvaffaqiyatli yetkazib berildi.');
      return Container(
        width: double.infinity,
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          color: AppPalette.warningTint,
          borderRadius: BorderRadius.circular(18),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                Image.asset(
                  'assets/illustrations/delivered_mascot.png',
                  width: 62,
                  fit: BoxFit.contain,
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        title,
                        style: const TextStyle(
                          fontSize: 17,
                          fontWeight: FontWeight.w800,
                          color: AppPalette.ink,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        subtitle,
                        style: const TextStyle(
                          fontSize: 11.5,
                          height: 1.3,
                          color: AppPalette.textFaint,
                        ),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 6),
                // ┌─ BELGI + YULDUZLAR — BITTA O'NG USTUNDA ───────────────┐
                // Yulduzlar "Yetkazildi" belgisining AYNAN OSTIDA (yonida
                // emas) — `image/yetkazildi.png` namunasidagi kabi,
                // ikkalasi bitta ustunda, o'ngga tekislangan.
                // └──────────────────────────────────────────────────────┘
                Column(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 9,
                        vertical: 5,
                      ),
                      decoration: BoxDecoration(
                        color: AppPalette.successTint,
                        borderRadius: BorderRadius.circular(20),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          const Icon(
                            Icons.check_circle_rounded,
                            size: 13,
                            color: AppPalette.success,
                          ),
                          const SizedBox(width: 4),
                          Text(
                            label,
                            style: const TextStyle(
                              fontSize: 11,
                              fontWeight: FontWeight.w700,
                              color: AppPalette.success,
                            ),
                          ),
                        ],
                      ),
                    ),
                    // Baho allaqachon qo'yilgan bo'lsagina ko'rinadi —
                    // hali baholanmagan buyurtmada bu yerda HECH NARSA
                    // chiqmaydi (`_RatingCard` o'zi so'raydi).
                    if (givenStars != null && givenStars! > 0)
                      Padding(
                        padding: const EdgeInsets.only(top: 6),
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            for (var i = 1; i <= 5; i++)
                              Padding(
                                padding: EdgeInsets.only(left: i == 1 ? 0 : 1.5),
                                child: Icon(
                                  i <= givenStars!
                                      ? Icons.star_rounded
                                      : Icons.star_border_rounded,
                                  size: 14,
                                  color:
                                      i <= givenStars!
                                          ? AppPalette.rating
                                          : AppPalette.warningBorder,
                                ),
                              ),
                          ],
                        ),
                      ),
                  ],
                ),
              ],
            ),
            if (!isDineIn && courierId.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  courierName.isEmpty
                      ? 'Kuryer biriktirildi'
                      : 'Kuryer: $courierName',
                  style: const TextStyle(fontSize: 12.5, color: AppPalette.textFaint),
                ),
              ),
            if (isDineIn && table.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  partySize > 0
                      ? '${tableText(table)} · $partySize kishi'
                      : tableText(table),
                  style: const TextStyle(fontSize: 12.5, color: AppPalette.textFaint),
                ),
              ),
          ],
        ),
      );
    }

    // ┌─ QOLGAN HOLATLAR — "Yetkazildi!" BLOKI BILAN BIR XIL TIL ─────────┐
    // Maskot o'rniga rangli belgi (ikonka doirasi) — bu holatlar uchun
    // alohida chizilgan maskot surati yo'q, lekin karta tuzilishi
    // (belgi + sarlavha/izoh + holat belgisi, pastda ixtiyoriy
    // kuryer/stol qatori) AYNAN bir xil, shuning uchun butun kuzatuv
    // sahifasi bir uslubda ko'rinadi. Yulduz FAQAT yetkazilgan/stolga
    // berilgan holatda (yuqorida) — bu yerda hech qachon.
    // └────────────────────────────────────────────────────────────────────┘
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.10),
        borderRadius: BorderRadius.circular(18),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              // Ikonka doira o'rniga OnDex maskoti — "Yetkazildi!"
              // blokidagi bilan AYNAN bir xil surat, shunda butun
              // kuzatuv sahifasi (har qanday holatda) bir xil brend
              // belgisini ko'rsatadi.
              Image.asset(
                'assets/illustrations/delivered_mascot.png',
                width: 58,
                fit: BoxFit.contain,
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      label,
                      style: TextStyle(
                        fontSize: 17,
                        fontWeight: FontWeight.w800,
                        color: AppPalette.ink,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      _hint(status, isDineIn, pickup: isPickup),
                      style: const TextStyle(
                        fontSize: 11.5,
                        height: 1.3,
                        color: AppPalette.textFaint,
                      ),
                    ),
                  ],
                ),
              ),
            ],
          ),
          // Stol buyurtmasida kuryer yo'q; kuryer hali biriktirilmagan
          // bosqichda (`created`/`accepted`/`preparing`) ham bu qator
          // ko'rinmaydi — faqat haqiqatan biriktirilgach.
          if (!isDineIn && courierId.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                courierName.isEmpty
                    ? 'Kuryer biriktirildi'
                    : 'Kuryer: $courierName',
                style: const TextStyle(fontSize: 12.5, color: AppPalette.textFaint),
              ),
            ),
          if (isDineIn && table.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                // `tableText` — `ondex_core` da. Qo'lda "$table-stol"
                // deb yozilsa, restoran stolni "Stol-1" deb nomlaganda
                // "Stol-1-stol" chiqardi.
                partySize > 0
                    ? '${tableText(table)} · $partySize kishi'
                    : tableText(table),
                style: const TextStyle(fontSize: 12.5, color: AppPalette.textFaint),
              ),
            ),
        ],
      ),
    );
  }

  /// Har holat uchun mijoz NIMA KUTISHI kerakligi — zamonaviy, qisqa va
  /// tushunarli til bilan (eski versiya quruq edi, masalan "Restoran
  /// buyurtmani ko'rishini kutmoqdamiz").
  static String _hint(String status, bool dineIn, {bool pickup = false}) {
    if (pickup) {
      switch (status) {
        case 'ready':
          return 'Taomingiz tayyor — restoranga kelib olish kodini ayting';
        case 'not_picked_up':
          return 'Buyurtma 2 soat ichida olib ketilmadi va yopildi';
        case 'created':
        case 'accepted':
        case 'preparing':
          return 'Tayyor bo\'lishi bilan xabar beramiz — keyin restoranga boring';
      }
    }
    // Stolda `ready` — taom tayyor va AFFITSIANT olib kelmoqda. Kuryer
    // bu buyurtmaga umuman chaqirilmaydi (backend dispatch'ni ishga
    // tushirmaydi), shuning uchun "kuryer kutilmoqda" yozuvi mijozni
    // hech qachon sodir bo'lmaydigan narsani kutishga majbur qilardi.
    if (dineIn && status == 'ready') {
      return 'Taomingiz tayyor — afitsiant hoziroq stolingizga olib keladi';
    }
    return switch (status) {
      'created' => 'Bir zumda restoran buyurtmangizni qabul qiladi',
      'accepted' => 'Ajoyib! Restoran buyurtmangizni qabul qildi',
      'preparing' => 'Oshpazlarimiz taomingiz ustida mehr bilan ishlamoqda',
      'ready' => 'Taomingiz tayyor — kuryer uni olib ketishini kutmoqdamiz',
      'picked_up' => 'Kuryer taomingizni oldi, sizga yo\'l olmoqda',
      'delivered' => 'Yoqimli ishtaha!',
      'served' => 'Yoqimli ishtaha!',
      'rejected' => 'Afsuski, restoran bu safar buyurtmani qabul qila olmadi',
      'cancelled' => 'Buyurtma bekor qilindi',
      _ => '',
    };
  }
}

/// Bosqichlar chizig'i — buyurtma tarixidan quriladi.
class _Timeline extends StatelessWidget {
  final Map<String, dynamic> order;
  const _Timeline({required this.order});

  @override
  Widget build(BuildContext context) {
    final status = (order['status'] as String?) ?? '';
    final isDineIn = (order['type'] as String?) == 'dine_in';
    final isPickup = (order['type'] as String?) == 'pickup';

    // Bekor qilingan/rad etilgan buyurtmada bosqichlar ma'nosiz.
    if (status == 'rejected' || status == 'cancelled' || status == 'not_picked_up') {
      return const SizedBox.shrink();
    }

    // Stolda "yo'lda" bosqichi YO'Q — affitsiant stolga olib keladi.
    // Ro'yxat `widgets/order_status.dart` da (bitta manba): ilgari u shu
    // yerda qo'lda yozilgan edi va "Buyurtmalarim" kartochkasidagi
    // chiziq bilan mos kelmasdi.
    //
    // Bu TARIX chizig'i, shuning uchun `dineInTimelineLabels` — oxirgi
    // qadam "Stolga berildi" (vaqti bilan), qisqa chiziqdagi "Tayyor"
    // emas.
    if (isPickup) {
      const order4 = ['accepted', 'preparing', 'ready', 'delivered'];
      final reached = order4.indexOf(status);
      return Column(children: [
        for (var i = 0; i < pickupTimelineLabels.length; i++)
          _Step(
            label: pickupTimelineLabels[i],
            done: i <= reached,
            isLast: i == pickupTimelineLabels.length - 1,
            at: _timeOfStatus(order4[i]),
          ),
      ]);
    }
    final stages = isDineIn ? dineInTimelineLabels : stageLabels;
    final reached = _reachedIndex(status, isDineIn);

    return Column(
      children: [
        for (var i = 0; i < stages.length; i++)
          _Step(
            label: stages[i],
            done: i <= reached,
            isLast: i == stages.length - 1,
            at: _timeOf(i, isDineIn),
          ),
      ],
    );
  }

  /// Joriy holat qaysi bosqichga to'g'ri kelishi.
  static int _reachedIndex(String status, bool dineIn) {
    if (dineIn) {
      return switch (status) {
        'accepted' => 0,
        'preparing' => 1,
        'ready' => 1,
        'served' => 2,
        _ => -1,
      };
    }
    return switch (status) {
      'accepted' => 0,
      'preparing' => 1,
      'ready' => 1,
      'picked_up' => 2,
      'delivered' => 3,
      _ => -1,
    };
  }

  /// Holatga o'tilgan vaqt (olib ketish chizig'i uchun).
  String? _timeOfStatus(String target) {
    for (final h in (order['history'] as List?) ?? const []) {
      if (h is Map && h['to'] == target) {
        final at = DateTime.tryParse((h['at'] as String?) ?? '');
        if (at == null) return null;
        final l = at.toLocal();
        return '${l.hour.toString().padLeft(2, '0')}:${l.minute.toString().padLeft(2, '0')}';
      }
    }
    return null;
  }

  /// Bosqich vaqti — buyurtma tarixidan.
  String? _timeOf(int stage, bool dineIn) {
    final history = (order['history'] as List?) ?? const [];
    final target =
        dineIn
            ? ['accepted', 'preparing', 'served'][stage.clamp(0, 2)]
            : ['accepted', 'preparing', 'picked_up', 'delivered'][stage.clamp(
              0,
              3,
            )];

    for (final h in history) {
      if (h is Map && h['to'] == target) {
        final at = DateTime.tryParse((h['at'] as String?) ?? '');
        if (at == null) return null;
        final l = at.toLocal();
        return '${l.hour.toString().padLeft(2, '0')}:'
            '${l.minute.toString().padLeft(2, '0')}';
      }
    }
    return null;
  }
}

class _Step extends StatelessWidget {
  final String label;
  final bool done;
  final bool isLast;
  final String? at;

  const _Step({
    required this.label,
    required this.done,
    required this.isLast,
    required this.at,
  });

  @override
  Widget build(BuildContext context) {
    final color = done ? kBrand : AppPalette.iconDisabled;
    return IntrinsicHeight(
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Column(
            children: [
              Container(
                width: 18,
                height: 18,
                decoration: BoxDecoration(
                  color: done ? kBrand : Colors.white,
                  shape: BoxShape.circle,
                  border: Border.all(color: color, width: 2),
                ),
                child:
                    done
                        ? const Icon(Icons.check, size: 11, color: Colors.white)
                        : null,
              ),
              if (!isLast) Expanded(child: Container(width: 2, color: color)),
            ],
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Padding(
              padding: EdgeInsets.only(bottom: isLast ? 0 : 18),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      label,
                      style: TextStyle(
                        fontWeight: done ? FontWeight.w600 : FontWeight.normal,
                        color: done ? null : AppPalette.textFaint,
                      ),
                    ),
                  ),
                  if (at != null)
                    Text(
                      at!,
                      style: const TextStyle(
                        fontSize: 12.5,
                        color: AppPalette.textFaint,
                      ),
                    ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _ItemsCard extends StatelessWidget {
  final Map<String, dynamic> order;
  const _ItemsCard({required this.order});

  @override
  Widget build(BuildContext context) {
    final items = (order['items'] as List?) ?? const [];
    final total = (order['total_tiyin'] as num?)?.toInt() ?? 0;
    final discount = (order['discount_tiyin'] as num?)?.toInt() ?? 0;
    final subtotal = (order['subtotal_tiyin'] as num?)?.toInt() ?? 0;
    final promotionName = ((order['promotion_name'] as String?) ?? '').trim();
    final promotionDiscount =
        (order['promotion_discount_tiyin'] as num?)?.toInt() ?? 0;
    // Kuryer xizmati haqi — buyurtma vaqtida suratga olingan qiymat
    // (`delivery_fee_tiyin`, 0 bo'lsa JSON'da umuman bo'lmaydi).
    final deliveryFee = (order['delivery_fee_tiyin'] as num?)?.toInt() ?? 0;
    final isDineIn = (order['type'] as String?) == 'dine_in';
    final totalItems = items.fold<int>(
      0,
      (a, it) => a + (it is Map ? ((it['qty'] as num?)?.toInt() ?? 0) : 0),
    );
    // `dineIn` uzatiladi: hozir ikkala turda ham rang bir xil, lekin
    // stol uslubi keyin o'zgarsa bu chaqiruv jimgina eskirib qolmasin.
    final statusColor =
        statusStyleOf((order['status'] as String?) ?? '', dineIn: isDineIn).$3;
    // Tafsilot qatorlari FAQAT tushuntiradigan narsa bo'lganda chiqadi:
    // chegirma yoki yetkazib berish. Stol buyurtmasida (zalda) kuryer
    // yo'q, shuning uchun u yerda yetkazish qatori umuman ko'rsatilmaydi.
    final showDelivery = !isDineIn;
    final showBreakdown = discount > 0 || showDelivery;

    return _Panel(
      title: 'Buyurtma tarkibi',
      // Taom soni — vebdagi holat rangidagi belgi.
      trailing:
          totalItems > 0
              ? Container(
                padding: const EdgeInsets.symmetric(
                  horizontal: 10,
                  vertical: 4,
                ),
                decoration: BoxDecoration(
                  color: statusColor.withValues(alpha: 0.16),
                  borderRadius: BorderRadius.circular(20),
                ),
                child: Text(
                  '$totalItems ta taom',
                  style: TextStyle(
                    fontSize: 11.5,
                    fontWeight: FontWeight.w600,
                    color: statusColor,
                  ),
                ),
              )
              : null,
      child: Column(
        children: [
          for (final it in items)
            if (it is Map)
              Padding(
                padding: const EdgeInsets.only(bottom: 10),
                child: Row(
                  children: [
                    // Rasm o'lchami QAT'IY — turli o'lchamdagi rasmlar
                    // ro'yxatni notekis ko'rsatardi.
                    ClipRRect(
                      borderRadius: BorderRadius.circular(10),
                      child: SizedBox(
                        width: 56,
                        height: 56,
                        child: _ItemImage(
                          url: (it['image_url'] as String?) ?? '',
                        ),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            (it['name'] as String?) ?? '',
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(
                              fontSize: 14,
                              fontWeight: FontWeight.w500,
                            ),
                          ),
                          // Tanlangan qo'shimchalar (ONDEXECOSY-683).
                          if (it['modifiers'] is List &&
                              (it['modifiers'] as List).isNotEmpty)
                            Text(
                              (it['modifiers'] as List)
                                  .whereType<Map>()
                                  .map((m) => '${m['name'] ?? ''}')
                                  .join(', '),
                              maxLines: 2,
                              overflow: TextOverflow.ellipsis,
                              style: const TextStyle(
                                fontSize: 12,
                                color: AppPalette.textMuted,
                              ),
                            ),
                          const SizedBox(height: 2),
                          Text(
                            '${(it['qty'] as num?)?.toInt() ?? 1} × '
                            '${formatSum((it['price_tiyin'] as num?)?.toInt() ?? 0)}',
                            style: const TextStyle(
                              fontSize: 12,
                              color: AppPalette.textMuted,
                            ),
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(width: 8),
                    Text(
                      formatSum(
                        ((it['price_tiyin'] as num?)?.toInt() ?? 0) *
                            ((it['qty'] as num?)?.toInt() ?? 1),
                      ),
                      style: const TextStyle(
                        fontSize: 14,
                        fontWeight: FontWeight.bold,
                      ),
                    ),
                  ],
                ),
              ),
          const Divider(height: 20),
          if (showBreakdown) ...[
            _Line(label: 'Taomlar', value: formatSum(subtotal)),
            if (discount > 0)
              _Line(
                // Aksiya nomi FAQAT chegirmaning hammasi o'sha aksiyadan
                // bo'lganda ko'rsatiladi: savatga bir vaqtda bir nechta
                // aksiya va mahsulot chegirmasi tushishi mumkin (qoida
                // savat/checkout ekranlari bilan bitta manbadan —
                // `discountLineLabel`).
                label: discountLineLabel(
                  discountTiyin: discount,
                  promotionDiscountTiyin: promotionDiscount,
                  promotionName: promotionName,
                ),
                value: '− ${formatSum(discount)}',
                color: AppPalette.success,
              ),
            // ┌─ KURYER XIZMATI ALOHIDA QATOR ──────────────────────────┐
            // Haq `total_tiyin` ichida allaqachon bor edi, lekin hech
            // qayerda ko'rsatilmasdi — mijoz "Jami" nega taomlar
            // yig'indisidan katta ekanini tushunmasdi. Bepul bo'lgan
            // holat ham ataylab yoziladi: bu restoranning imtiyozi va
            // uni ko'rsatmaslik uni behuda yashirish bo'lardi.
            // └─────────────────────────────────────────────────────────┘
            if (showDelivery)
              _Line(
                label: 'Yetkazib berish',
                value: deliveryFee > 0 ? formatSum(deliveryFee) : 'Bepul',
                color: deliveryFee > 0 ? null : AppPalette.success,
              ),
            const SizedBox(height: 6),
          ],
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              const Text(
                'Jami',
                style: TextStyle(fontWeight: FontWeight.bold, fontSize: 16),
              ),
              Text(
                formatSum(total),
                style: const TextStyle(
                  fontWeight: FontWeight.bold,
                  fontSize: 17,
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _Line extends StatelessWidget {
  final String label;
  final String value;
  final Color? color;
  const _Line({required this.label, required this.value, this.color});

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Row(
        mainAxisAlignment: MainAxisAlignment.spaceBetween,
        children: [
          Text(label, style: const TextStyle(color: AppPalette.textMuted)),
          Text(value, style: TextStyle(color: color)),
        ],
      ),
    );
  }
}

/// Qayerga — stol yoki yetkazib berish manzili.
class _WhereCard extends StatelessWidget {
  final Map<String, dynamic> order;
  const _WhereCard({required this.order});

  @override
  Widget build(BuildContext context) {
    final isDineIn = (order['type'] as String?) == 'dine_in';
    final table = (order['table_label'] as String?) ?? '';
    final addr = order['delivery_address'];

    if (isDineIn) {
      return _Panel(
        title: 'Qayerda',
        child: Row(
          children: [
            const Icon(Icons.qr_code_2, size: 18, color: kBrand),
            const SizedBox(width: 8),
            Text(table.isEmpty ? 'Stolda' : tableText(table)),
          ],
        ),
      );
    }

    final text = (addr is Map ? (addr['text'] as String?) : null) ?? '';
    return _Panel(
      title: 'Yetkazib berish',
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Icon(Icons.place_outlined, size: 18, color: kBrand),
          const SizedBox(width: 8),
          Expanded(
            child: Text(text.isEmpty ? 'Xaritada tanlangan manzil' : text),
          ),
        ],
      ),
    );
  }
}

/// Buyurtma tarkibidagi taom rasmi.
class _ItemImage extends StatelessWidget {
  final String url;
  const _ItemImage({required this.url});

  static const _placeholder = ColoredBox(
    color: AppPalette.surfaceMuted,
    child: Center(
      child: Icon(Icons.restaurant_menu, size: 22, color: AppPalette.iconDisabled),
    ),
  );

  @override
  Widget build(BuildContext context) =>
      RemoteImage(url: url, placeholder: _placeholder);
}

/// Fiskal chek havolasi ishonchlimi: faqat https va shlyuz/soliq domenlari
/// (server `payments.ValidReceiptURL` bilan bir xil ro'yxat). Server allaqachon
/// tekshiradi — bu ikkinchi qatlam: ilova begona sahifani "chek" deb ochmaydi.
bool isReceiptUrl(String raw) {
  final u = Uri.tryParse(raw);
  if (u == null || u.scheme != 'https' || u.userInfo.isNotEmpty) return false;
  final h = u.host.toLowerCase();
  const hosts = ['multicard.uz', 'rhmt.uz', 'soliq.uz'];
  return hosts.any((a) => h == a || h.endsWith('.$a'));
}

/// "Fiskal chek" — soliq idorasida ro'yxatdan o'tgan elektron chek.
class _ReceiptCard extends StatelessWidget {
  final VoidCallback onOpen;
  const _ReceiptCard({required this.onOpen});

  @override
  Widget build(BuildContext context) {
    return _Panel(
      title: 'Fiskal chek',
      child: Row(
        children: [
          const Icon(Icons.receipt_long_outlined, color: AppPalette.textMuted),
          const SizedBox(width: 10),
          const Expanded(
            child: Text(
              'To\'lov uchun elektron chek (soliq QR kodi bilan)',
              style: TextStyle(fontSize: 14),
            ),
          ),
          TextButton(
            key: const ValueKey('open-receipt'),
            onPressed: onOpen,
            child: const Text('Ochish'),
          ),
        ],
      ),
    );
  }
}

class _Panel extends StatelessWidget {
  final String title;
  final Widget child;

  /// Sarlavha o'ng tomonidagi ixtiyoriy belgi (masalan taom soni).
  final Widget? trailing;

  const _Panel({required this.title, required this.child, this.trailing});

  @override
  Widget build(BuildContext context) {
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        border: Border.all(color: AppPalette.border),
        borderRadius: BorderRadius.circular(14),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  title,
                  style: const TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w600,
                    color: AppPalette.textMuted,
                  ),
                ),
              ),
              if (trailing != null) trailing!,
            ],
          ),
          const SizedBox(height: 10),
          child,
        ],
      ),
    );
  }
}

/// Olib ketish: 4 xonali OLISH KODI va restoranga yo'l (Plane 475).
///
/// Kod serverdan faqat egasiga beriladi (`GET /orders/{id}/pickup-code`) va
/// restoran xodimiga og'zaki aytiladi — xodim uni panelga kiritadi.
class _PickupCodeCard extends StatefulWidget {
  final Map<String, dynamic> order;
  const _PickupCodeCard({required this.order});

  @override
  State<_PickupCodeCard> createState() => _PickupCodeCardState();
}

class _PickupCodeCardState extends State<_PickupCodeCard> {
  String? _code;
  Map<String, dynamic>? _rest;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    final id = '${widget.order['id'] ?? ''}';
    final rid = '${widget.order['restaurant_id'] ?? ''}';
    try {
      final c = await api.pickupCode(id);
      if (mounted) setState(() => _code = c);
    } catch (_) {
      // Kod olinmasa karta kodsiz chiziladi; sahifa yangilanganda qayta urinadi.
    }
    if (rid.isEmpty) return;
    try {
      final r = await api.restaurant(rid);
      if (mounted) setState(() => _rest = r);
    } catch (_) {}
  }

  void _route() {
    final r = _rest;
    final lat = (r?['lat'] as num?)?.toDouble() ?? 0;
    final lng = (r?['lng'] as num?)?.toDouble() ?? 0;
    if (lat == 0 && lng == 0) return;
    Navigator.of(context).push(sheetRoute(OndexMapScreen(
      destination: (lat: lat, lng: lng, label: '${r?['name'] ?? 'Restoran'}'),
    )));
  }

  @override
  Widget build(BuildContext context) {
    final ready = widget.order['status'] == 'ready';
    final code = _code;
    final pickup = _rest?['pickup'] is Map ? _rest!['pickup'] as Map : const {};
    final note = '${pickup['note'] ?? ''}'.trim();
    return Container(
      key: const ValueKey('pickup-code-card'),
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        gradient: LinearGradient(
          colors: ready
              ? const [AppPalette.brandLight, kBrand]
              : const [AppPalette.brandTint, AppPalette.brandTintStrong],
        ),
        borderRadius: BorderRadius.circular(20),
      ),
      child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        Text(
          ready ? 'Tayyor! Restoranda shu kodni ayting' : 'Olish kodi',
          style: TextStyle(
            fontWeight: FontWeight.w800,
            color: ready ? Colors.white : AppPalette.warningInk,
          ),
        ),
        const SizedBox(height: 10),
        Center(
          child: Text(
            code == null ? '• • • •' : code.split('').join(' '),
            key: const ValueKey('pickup-code'),
            style: TextStyle(
              fontSize: 44,
              fontWeight: FontWeight.w900,
              letterSpacing: 4,
              color: ready ? Colors.white : AppPalette.ink,
            ),
          ),
        ),
        if (note.isNotEmpty) ...[
          const SizedBox(height: 6),
          Text(note,
              textAlign: TextAlign.center,
              style: TextStyle(fontSize: 12.5, color: ready ? Colors.white70 : AppPalette.textMuted)),
        ],
        const SizedBox(height: 12),
        FilledButton.icon(
          key: const ValueKey('pickup-route'),
          onPressed: _rest == null ? null : _route,
          style: FilledButton.styleFrom(
            backgroundColor: ready ? Colors.white : kBrand,
            foregroundColor: ready ? kBrand : Colors.white,
            minimumSize: const Size.fromHeight(46),
          ),
          icon: const Icon(Icons.directions),
          label: Text('Restoranga yo\'l${_rest == null ? '' : ' · ${_rest!['name'] ?? ''}'}'),
        ),
      ]),
    );
  }
}