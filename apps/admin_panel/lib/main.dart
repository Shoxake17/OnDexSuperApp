import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:ondex_core/ondex_core.dart' show appVersion;
import 'package:ondex_support/ondex_support.dart' show PanelUpdateBanner;

import 'api.dart';
import 'live.dart';
import 'support_inbox.dart';
import 'screens/login_screen.dart';
import 'screens/shell.dart';
import 'widgets/admin_action_dialog.dart';

/// Ilova navigatori — api qatlamidan tasdiq oynasini ochish uchun (CC-0.4).
final adminNavigatorKey = GlobalKey<NavigatorState>();

void main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // Web: semantika DOIM yoqiq — ekran o'quvchi va Shaddiy QA sahifani
  // ko'radi (aks holda yashirin "Enable accessibility" ortida; ONDEXECOSY-521).
  if (kIsWeb) SemanticsBinding.instance.ensureSemantics();

  // Mahsulot tahlili. Kalit (ONDEX_POSTHOG_KEY) berilmagan bo'lsa
  // hech narsa yuborilmaydi va hech qanday kechikish qo'shilmaydi.
  //
  // Xatolik ilovani TO'XTATMAYDI: tahlil hech qachon ishga tushishga
  // to'sqinlik qilmasligi kerak.
  await Analytics.bootstrap();

  // Markaziy sessiya (A6): access + refresh shu omborda; 401 da ApiClient
  // o'zi BIR MARTA refresh qiladi. Eski (bitta token) format ham o'qiladi.
  api.attachStore(adminTokenStore);
  // CC-0.4: server xavfli amalda sabab/Authenticator kodini so'rasa — oyna.
  api.actionPrompt = ({required needReason, required needCode, error}) async {
    final ctx = adminNavigatorKey.currentContext;
    if (ctx == null) return null;
    return showAdminActionDialog(ctx,
        needReason: needReason, needCode: needCode, error: error);
  };

  // ┌─ SESSIYA BITTA, TUGASA — AVTOMATIK CHIQISH (2026-11-18) ─────────────┐
  // Avval `onUnauthorized` ULANMAGAN edi: token (refresh ham) tugagach har
  // sahifa o'zicha 401 xatosini ko'rsatardi, panel esa chiqmasdi — egasi
  // "bir sahifa chiqib ketgan, qolganlari yo'q" deb ko'rdi. Endi 401 (refresh
  // ham rad etilgach) BITTA joyda ushlanadi: soket/inbox to'xtaydi, sessiya
  // tozalanadi, ochiq oynalar yopiladi va kirish ekrani ochiladi.
  // └──────────────────────────────────────────────────────────────────────┘
  api.onUnauthorized = _onSessionExpired;

  runApp(const AdminApp());
}

bool _expiring = false;

Future<void> _onSessionExpired() async {
  if (_expiring) return; // parallel 401 lar — bitta chiqish
  _expiring = true;
  try {
    await adminLive.stop();
    await supportInbox.stop();
    await api.clearSession();
    final nav = adminNavigatorKey.currentState;
    if (nav == null) return;
    nav.pushAndRemoveUntil(
      MaterialPageRoute(builder: (_) => const AdminLoginScreen()),
      (_) => false,
    );
    final ctx = adminNavigatorKey.currentContext;
    if (ctx != null && ctx.mounted) {
      ScaffoldMessenger.of(ctx).showSnackBar(const SnackBar(
        content: Text('Sessiya tugadi — xavfsizlik uchun qaytadan kiring'),
      ));
    }
  } finally {
    _expiring = false;
  }
}

class AdminApp extends StatelessWidget {
  const AdminApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      navigatorKey: adminNavigatorKey,
      title: 'OnDex Admin',
      debugShowCheckedModeBanner: false,
      theme: ThemeData(
        colorScheme: ColorScheme.fromSeed(seedColor: const Color(0xFF0B5D1E)),
        useMaterial3: true,
      ),
      // FF-5: Windows'da yangi versiya chiqsa tepada taklif (web'da yo'q).
      builder: (context, child) => PanelUpdateBanner(
        channel: 'admin-win',
        currentVersion: appVersion,
        exeName: 'chust_admin.exe',
        navigatorKey: adminNavigatorKey,
        child: child ?? const SizedBox.shrink(),
      ),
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

  @override
  void initState() {
    super.initState();
    _restore();
  }

  Future<void> _restore() async {
    // Shifrlangan ombordan (`ondex_core.TokenStore`) — bug.md 2-band.
    if (!await api.restoreSession()) {
      if (mounted) setState(() => _loading = false);
      return;
    }
    // ┌─ TUZATILGAN NOSOZLIK (bug.md 63-band) ────────────────────────┐
    // Panel AVVAL tokenni HECH TEKSHIRMASDAN ichkariga kiritardi.
    // Muddati o'tgan yoki bekor qilingan token bilan ham panel
    // ochilardi va har bir so'rovda 401 bilan qulardi — login
    // ekraniga qaytish yo'li esa yo'q edi (`onUnauthorized` ham
    // ulanmagan edi).
    //
    // Admin panelida bu jiddiyroq: 56-bandga ko'ra o'sha token
    // WebView'ga har bir hujjatga kiritiladi, ya'ni yaroqsiz token
    // baribir tarqalardi.
    //
    // Affitsiant va kuryer ilovalaridagi naqsh takrorlandi:
    // `me()` bilan tekshirish + ROL tekshiruvi.
    // └───────────────────────────────────────────────────────────────┘
    try {
      final user = await api.me();
      _loggedIn = (user['role'] as String? ?? '') == 'admin';
      if (!_loggedIn) {
        await api.clearSession();
      }
    } on ApiException catch (e) {
      // Faqat 401 da chiqaramiz — tarmoq xatosida emas (60-band).
      if (e.isUnauthorized) {
        await api.clearSession();
        _loggedIn = false;
      } else {
        _loggedIn = true;
      }
    } catch (_) {
      _loggedIn = true;
    }
    if (!mounted) return;
    setState(() => _loading = false);
  }

  @override
  Widget build(BuildContext context) {
    if (_loading) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    return _loggedIn ? const AdminShell() : const AdminLoginScreen();
  }
}
