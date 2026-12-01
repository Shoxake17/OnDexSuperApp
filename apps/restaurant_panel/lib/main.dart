import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:ondex_core/ondex_core.dart' show appVersion;
import 'package:ondex_support/ondex_support.dart' show PanelUpdateBanner;
import 'package:shared_preferences/shared_preferences.dart';

import 'api.dart';
import 'live.dart';
import 'notification_center.dart';
import 'support_center.dart';
import 'panel_prefs.dart';
import 'printing/receipt_printer.dart';
import 'screens/login_screen.dart';
import 'screens/shell.dart';
import 'merchant_route.dart';
import 'merchant_session.dart';
import 'theme.dart';

void main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // Web: semantika (DOM'dagi tugma/maydon nomlari) DOIM yoqiq — ekran
  // o'quvchi va Shaddiy QA (Android Chrome accessibility daraxti) sahifani
  // ko'radi. Aks holda Flutter uni yashirin 0x0 "Enable accessibility"
  // tugmasi ortida ushlaydi (ONDEXECOSY-521).
  if (kIsWeb) SemanticsBinding.instance.ensureSemantics();

  // Mahsulot tahlili. Kalit (ONDEX_POSTHOG_KEY) berilmagan bo'lsa
  // hech narsa yuborilmaydi va hech qanday kechikish qo'shilmaydi.
  //
  // Xatolik ilovani TO'XTATMAYDI: tahlil hech qachon ishga tushishga
  // to'sqinlik qilmasligi kerak.
  await Analytics.bootstrap();

  // Shu kompyuterdagi bildirishnoma sozlamalari (ovoz, xabarlar) —
  // birinchi buyurtma kelishidan OLDIN o'qilishi kerak.
  await PanelPrefs.load();
  // Chek printeri sozlamalari (RS-8) — shu kompyuterda.
  await ReceiptPrefs.load();

  // Markaziy sessiya (A4b): access + refresh shifrlangan omborda.
  api.attachStore(restTokenStore);
  // Sessiya tugasa (refresh ham rad etilsa) — BITTA joyda avtomatik chiqish.
  api.onUnauthorized = _onSessionExpired;

  runApp(const RestaurantApp());
}

/// Ilova navigatori — sessiya tugaganda kirish ekraniga qaytarish uchun.
final restaurantNavigatorKey = GlobalKey<NavigatorState>();

bool _expiring = false;

/// Avval `onUnauthorized` ULANMAGAN edi: token tugagach har sahifa o'zicha
/// 401 ko'rsatardi, panel chiqmasdi (admin panelda ham shunday edi, 2026-11-18).
Future<void> _onSessionExpired() async {
  if (_expiring) return;
  _expiring = true;
  try {
    await restaurantLive.stop();
    await notificationCenter.stop();
    await supportCenter.stop();
    await api.clearSession();
    restaurantNavigatorKey.currentState?.pushAndRemoveUntil(
      MaterialPageRoute(builder: (_) => const RestaurantLoginScreen()),
      (_) => false,
    );
    final ctx = restaurantNavigatorKey.currentContext;
    if (ctx != null && ctx.mounted) {
      ScaffoldMessenger.of(ctx).showSnackBar(const SnackBar(
        content: Text('Sessiya tugadi — xavfsizlik uchun qaytadan kiring'),
      ));
    }
  } finally {
    _expiring = false;
  }
}

/// Mahalliy ishlab chiqish rejimimi (API shu kompyuterda). Production
/// build'da `false`.
bool isLocalDevApi([String url = baseUrl]) {
  final host = Uri.tryParse(url)?.host ?? '';
  return host == 'localhost' ||
      host == '127.0.0.1' ||
      host == '[::1]' ||
      host == '::1';
}

class RestaurantApp extends StatelessWidget {
  const RestaurantApp({super.key, this.selectableText});

  /// `null` — avtomatik: faqat mahalliy dev rejimida matnni belgilab
  /// nusxalash mumkin (xato matni, ID, summa va h.k.). Production'da
  /// yoqilmaydi.
  final bool? selectableText;

  @override
  Widget build(BuildContext context) {
    final selectable = selectableText ?? isLocalDevApi();
    return MaterialApp(
      navigatorKey: restaurantNavigatorKey,
      title: 'OnDex — Restoran paneli',
      debugShowCheckedModeBanner: false,
      theme: buildOnDexTheme(),
      builder: (context, child) {
        Widget body = child ?? const SizedBox.shrink();
        if (selectable) {
          final inner = body;
          body = Overlay(
            // `SelectionArea` Overlay talab qiladi, `builder` esa
            // Navigator (va uning Overlay'i) ustida turadi.
            initialEntries: [
              OverlayEntry(builder: (_) => SelectionArea(child: inner)),
            ],
          );
        }
        // FF-5: Windows'da yangi versiya chiqsa tepada taklif (web'da yo'q).
        return PanelUpdateBanner(
          channel: 'restoran-win',
          currentVersion: appVersion,
          exeName: 'chust_restaurant.exe',
          navigatorKey: restaurantNavigatorKey,
          child: body,
        );
      },
      home: const _Root(),
    );
  }
}

class _Root extends StatefulWidget {
  const _Root();

  @override
  State<_Root> createState() => _RootState();
}

class _RootState extends State<_Root> {
  bool _loading = true;
  bool _loggedIn = false;

  /// Biznes sessiyasi ochildi (`MerchantSession.instance.home()`).
  bool _session = false;

  @override
  void initState() {
    super.initState();
    _restore();
  }

  Future<void> _restore() async {
    // Token — shifrlangan ombordan (bug.md 2-band). `rest_rid` sir
    // emas (oddiy restoran ID'si) va `SharedPreferences` da qoladi —
    // lekin u endi FAQAT zaxira: haqiqiy manba `me()` javobi.
    if (!await api.restoreSession()) {
      if (mounted) setState(() => _loading = false);
      return;
    }
    // ┌─ TUZATILGAN NOSOZLIK (bug.md 63-band) ────────────────────────┐
    // Panel AVVAL tokenni ham, `rid` ni ham tekshirmasdan ichkariga
    // kiritardi (sabab admin panelidagi bir xil izohda).
    //
    // `rid` endi `me()` javobidagi `entity_id` dan olinadi — YAGONA
    // HAQIQAT MANBAI. Avval u `SharedPreferences` dan kelardi va
    // Windows'da o'sha fayl tahrirlanishi mumkin edi: xavfsizlik
    // xavfi yo'q (server `claims.EntityID` ni tekshiradi va 403
    // beradi), lekin panel tushunarsiz xatolar bilan to'lardi.
    // └───────────────────────────────────────────────────────────────┘
    try {
      api.businessId =
          null; // `/me` — akkauntning o'zi (saqlangan biznes eskirgan bo'lishi mumkin)
      final user = await api.me();
      // ONDEXECOSY-507: egasining bizneslari (restoran, do'kon...) — faoli
      // oxirgi tanlangani. Katalog javob bermasa — akkaunt roli (merchantHomeFor).
      if (await MerchantSession.instance.start(api, user)) {
        _session = true;
      } else if (merchantHomeFor(user) == MerchantHome.none) {
        await api.clearSession();
      }
    } on ApiException catch (e) {
      // Faqat 401 da chiqaramiz — tarmoq xatosida emas (60-band):
      // restoran zaif tarmoqda ham panelni ocha olishi kerak.
      if (e.isUnauthorized) {
        await api.clearSession();
        _loggedIn = false;
      } else {
        _loggedIn = await _resumeFromCache();
      }
    } catch (_) {
      _loggedIn = await _resumeFromCache();
    }
    if (!mounted) return;
    setState(() => _loading = false);
  }

  /// Server javob bermaganda — keshdagi `rid` bilan davom etish.
  /// `rid` bo'lmasa ichkariga kirishning ma'nosi yo'q: panelning
  /// deyarli har bir so'rovi unga tayanadi.
  Future<bool> _resumeFromCache() async {
    final prefs = await SharedPreferences.getInstance();
    final rid = prefs.getString('rest_rid') ?? '';
    if (rid.isEmpty) return false;
    api.rid = rid;
    return true;
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    if (_session) {
      return MerchantSession.instance.home();
    }
    return _loggedIn ? const RestaurantShell() : const RestaurantLoginScreen();
  }
}
