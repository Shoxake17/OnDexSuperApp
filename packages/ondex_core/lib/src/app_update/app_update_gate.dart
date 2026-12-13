import 'dart:async';

import 'package:flutter/material.dart';

import '../config.dart';
import 'app_update_platform_stub.dart' if (dart.library.io) 'app_update_platform_io.dart' as platform;
import 'app_updater.dart';

/// Ilova tepasidagi "Yangi versiya" taklifi va majburiy yangilash ekrani
/// (ONDEXECOSY-663). `MaterialApp.builder` ichida ishlatiladi:
///
/// ```dart
/// builder: (context, child) => AppUpdateGate(channel: 'ondexgo', child: child!),
/// ```
///
/// Android'dan boshqa joyda yoki native kanal ulanmagan ilovada hech narsa
/// ko'rsatmaydi.
class AppUpdateGate extends StatefulWidget {
  const AppUpdateGate({
    super.key,
    required this.channel,
    required this.child,
    this.currentVersion = appVersion,
    this.updater,
  });

  final String channel;
  final String currentVersion;
  final Widget child;

  /// Testlar uchun.
  final AppUpdater? updater;

  @override
  State<AppUpdateGate> createState() => _AppUpdateGateState();
}

class _AppUpdateGateState extends State<AppUpdateGate> with WidgetsBindingObserver {
  late final AppUpdater _updater =
      widget.updater ?? AppUpdater(channel: widget.channel, currentVersion: widget.currentVersion);
  Timer? _timer;
  DateTime? _lastCheck;
  AppUpdateInfo? _info;
  bool _hidden = false;
  bool _busy = false;
  bool _waitingPermission = false;
  double? _progress;
  String? _error;

  /// Yuklangan va tekshirilgan APK - o'rnatish oynasi yopilsa qayta
  /// yuklamaslik uchun.
  String? _readyPath;
  int? _readyBuild;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    // Ochilishda darhol emas: kirish va birinchi so'rovlar xalaqit ko'rmasin.
    _timer = Timer(const Duration(seconds: 10), () async {
      if (!await platform.appSelfUpdateSupported()) return;
      await _check();
      _timer = Timer.periodic(const Duration(hours: 6), (_) => _check());
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _timer?.cancel();
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state != AppLifecycleState.resumed) return;
    if (_waitingPermission) {
      // Foydalanuvchi sozlamalardan qaytdi - ruxsat berilgan bo'lsa davom.
      _waitingPermission = false;
      unawaited(_install());
      return;
    }
    final last = _lastCheck;
    if (last != null && DateTime.now().difference(last) > const Duration(minutes: 30)) {
      unawaited(_check());
    }
  }

  Future<void> _check() async {
    if (_busy) return;
    _lastCheck = DateTime.now();
    try {
      final info = await _updater.check();
      if (!mounted) return;
      setState(() {
        if (info != null && info.build != _info?.build) _hidden = false;
        _info = info;
      });
    } catch (e) {
      // Tarmoq yo'q yoki manifest yaroqsiz - jim, keyingi tekshiruvda qayta.
      debugPrint('[app-update] tekshiruv: $e');
    }
  }

  Future<void> _install() async {
    final info = _info;
    if (info == null || _busy) return;
    if (!await platform.canInstallPackages()) {
      // Bir martalik Android ruxsati. Dialog yo'q: gate `MaterialApp.builder`
      // ichida, Navigator'dan YUQORIDA turadi - xabar shu yerning o'zida.
      if (!mounted) return;
      setState(() => _error = 'Bir martalik ruxsat: ochilgan oynada "Ruxsat berish" ni yoqing va '
          'orqaga qayting - yangilanish o\'zi davom etadi.');
      _waitingPermission = true;
      await platform.openInstallSettings();
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
      _progress = 0;
    });
    try {
      var path = _readyBuild == info.build ? _readyPath : null;
      path ??= await platform.downloadApk(_updater, info, onProgress: (p) {
        if (mounted) setState(() => _progress = p.clamp(0, 1).toDouble());
      });
      _readyPath = path;
      _readyBuild = info.build;
      await platform.installApk(path);
      if (mounted) setState(() => _busy = false);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = 'Yangilanmadi: $e';
      });
    }
    if (mounted) setState(() => _progress = null);
  }

  String _status(AppUpdateInfo info) {
    if (_error != null) return _error!;
    if (_busy) {
      final p = _progress;
      return p == null || p >= 1 ? 'O\'rnatish oynasi ochilmoqda...' : 'Yuklanmoqda... ${(p * 100).round()}%';
    }
    return 'Yangi versiya ${info.version} (${info.build}) tayyor.';
  }

  @override
  Widget build(BuildContext context) {
    final info = _info;
    if (info == null) return widget.child;
    if (_updater.isMandatory(info)) return _mandatory(context, info);
    if (_hidden) return widget.child;
    final scheme = Theme.of(context).colorScheme;
    return Column(
      children: [
        Material(
          color: scheme.primaryContainer,
          child: SafeArea(
            bottom: false,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
              child: Row(
                children: [
                  Icon(Icons.system_update, size: 20, color: scheme.onPrimaryContainer),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Text(_status(info),
                        key: const Key('app-update-status'), style: TextStyle(color: scheme.onPrimaryContainer)),
                  ),
                  if (_busy)
                    const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(strokeWidth: 2))
                  else ...[
                    TextButton(
                      onPressed: () => setState(() {
                        _hidden = true;
                        _error = null;
                      }),
                      child: const Text('Keyinroq'),
                    ),
                    const SizedBox(width: 4),
                    FilledButton(onPressed: _install, child: const Text('Yangilash')),
                  ],
                ],
              ),
            ),
          ),
        ),
        Expanded(
          child: MediaQuery.removePadding(context: context, removeTop: true, child: widget.child),
        ),
      ],
    );
  }

  Widget _mandatory(BuildContext context, AppUpdateInfo info) {
    final scheme = Theme.of(context).colorScheme;
    return Material(
      color: scheme.surface,
      child: SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(32),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              Icon(Icons.system_update, size: 64, color: scheme.primary),
              const SizedBox(height: 24),
              Text('Ilovani yangilang',
                  style: Theme.of(context).textTheme.headlineSmall, textAlign: TextAlign.center),
              const SizedBox(height: 12),
              Text(
                'Bu versiya endi ishlamaydi. Davom etish uchun ${info.version} (${info.build}) '
                'versiyasini o\'rnating - ma\'lumotlaringiz saqlanadi.',
                textAlign: TextAlign.center,
              ),
              const SizedBox(height: 24),
              if (_busy) ...[
                LinearProgressIndicator(value: _progress),
                const SizedBox(height: 12),
              ],
              Text(_busy || _error != null ? _status(info) : '',
                  key: const Key('app-update-status'), textAlign: TextAlign.center),
              const SizedBox(height: 12),
              FilledButton.icon(
                onPressed: _busy ? null : _install,
                icon: const Icon(Icons.download),
                label: const Text('Yangilash'),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
