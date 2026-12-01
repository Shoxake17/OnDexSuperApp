import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:cryptography/cryptography.dart';
import 'package:flutter/material.dart';
import 'package:http/http.dart' as http;

import 'panel_update_key.dart';
import 'panel_update_stub.dart' if (dart.library.io) 'panel_update_io.dart' as platform;

/// ┌─ WINDOWS PANEL O'ZINI YANGILASHI (FF-5, ONDEXECOSY-547) ─────────────┐
/// Avval har yangi Admin/Restoran versiyasi zip qilib QO'LDA tarqatilardi
/// va eski .exe'lar oylab ishlab qolardi (eski Admin 24 soatda 3972 ta 401).
/// Endi panel `cdn.ondex.uz/releases/<kanal>/latest.json` ni ochilganda va
/// har 6 soatda tekshiradi, yangisi bo'lsa tepada taklif ko'rsatadi.
///
/// Xavfsizlik zanjiri (hammasi o'tmasa O'RNATILMAYDI):
///   1. manifest va zip faqat https://cdn.ondex.uz/releases/<kanal>/ dan;
///   2. zip'ning SHA-256 i manifestdagiga teng;
///   3. Ed25519 imzo panel ichidagi ochiq kalit bilan to'g'ri - xabar
///      kanal + versiya + xeshni bog'laydi (`internal/panelupdate`).
/// CDN yoki R2 kaliti buzilsa ham soxta zip o'rnatilmaydi: imzo uchun
/// yopiq kalit faqat reliz qiluvchi kompyuterda.
/// └──────────────────────────────────────────────────────────────────────┘

const _cdn = 'https://cdn.ondex.uz';
const _maxZipBytes = 300 * 1024 * 1024;

class PanelUpdateInfo {
  PanelUpdateInfo({
    required this.version,
    required this.build,
    required this.url,
    required this.sha256,
    required this.signature,
    required this.sizeBytes,
  });

  final String version;
  final int build;
  final String url;
  final String sha256;
  final String signature;
  final int sizeBytes;

  String get fullVersion => '$version+$build';

  static PanelUpdateInfo? tryParse(Map<String, dynamic> j) {
    final v = j['version'], b = j['build'], u = j['url'], s = j['sha256'], g = j['signature'];
    final size = j['size_bytes'];
    if (v is! String || b is! int || u is! String || s is! String || g is! String || size is! int) {
      return null;
    }
    return PanelUpdateInfo(version: v, build: b, url: u, sha256: s.toLowerCase(), signature: g, sizeBytes: size);
  }
}

/// Yangilash mantig'i (UI'siz - testlanadi).
class PanelUpdater {
  PanelUpdater({required this.channel, required this.currentVersion, http.Client? client})
      : _client = client ?? http.Client();

  /// `admin-win` yoki `restoran-win`.
  final String channel;

  /// Ilovaning `ONDEX_APP_VERSION` i (masalan `0.1.17+17`).
  final String currentVersion;
  final http.Client _client;

  /// Joriy build raqami; dev yoki tanilmagan versiyada `null` - bunday
  /// build'lar (qo'lda yig'ilgan) avtomatik yangilanmaydi.
  int? get currentBuild {
    final m = RegExp(r'^\d+\.\d+\.\d+\+(\d+)$').firstMatch(currentVersion.trim());
    return m == null ? null : int.tryParse(m.group(1)!);
  }

  String get _prefix => '$_cdn/releases/$channel/';

  /// Yangi versiya bo'lsa - uning ma'lumoti, aks holda `null`.
  Future<PanelUpdateInfo?> check() async {
    final cur = currentBuild;
    if (cur == null) return null;
    final res = await _client
        .get(Uri.parse('${_prefix}latest.json'), headers: {'Cache-Control': 'no-cache'})
        .timeout(const Duration(seconds: 15));
    if (res.statusCode == 404) return null; // hali reliz joylanmagan
    if (res.statusCode != 200) throw Exception('manifest HTTP ${res.statusCode}');
    final info = PanelUpdateInfo.tryParse(jsonDecode(res.body) as Map<String, dynamic>);
    if (info == null) throw Exception('manifest shakli noto\'g\'ri');
    if (info.build <= cur) return null;
    if (!info.url.startsWith(_prefix)) throw Exception('manifest begona manzilga ishora qilyapti');
    if (info.sizeBytes <= 0 || info.sizeBytes > _maxZipBytes) throw Exception('reliz hajmi g\'alati');
    return info;
  }

  /// Imzolangan xabar - Go'dagi `panelupdate.Message` bilan AYNAN bir xil.
  static List<int> signedMessage(String channel, String fullVersion, String sha256hex) =>
      utf8.encode('ondex-panel-update/v1\n$channel\n$fullVersion\n${sha256hex.toLowerCase()}');

  /// Imzo panel ichidagi ochiq kalit bilan to'g'rimi.
  Future<bool> verifySignature(PanelUpdateInfo info) async {
    try {
      final sig = base64.decode(info.signature);
      final pub = base64.decode(kPanelUpdatePublicKey);
      return await Ed25519().verify(
        signedMessage(channel, info.fullVersion, info.sha256),
        signature: Signature(sig, publicKey: SimplePublicKey(pub, type: KeyPairType.ed25519)),
      );
    } catch (_) {
      return false;
    }
  }

  /// Zip'ni yuklaydi va SHA-256 ni tekshiradi. `onProgress` 0..1.
  Future<Uint8List> download(PanelUpdateInfo info, {void Function(double)? onProgress}) async {
    final req = http.Request('GET', Uri.parse(info.url));
    final res = await _client.send(req).timeout(const Duration(seconds: 30));
    if (res.statusCode != 200) throw Exception('yuklash HTTP ${res.statusCode}');
    final out = BytesBuilder(copy: false);
    await for (final chunk in res.stream.timeout(const Duration(minutes: 2))) {
      out.add(chunk);
      if (out.length > _maxZipBytes) throw Exception('fayl kutilganidan katta');
      onProgress?.call(out.length / info.sizeBytes);
    }
    final bytes = out.takeBytes();
    if (bytes.length != info.sizeBytes) throw Exception('fayl to\'liq yuklanmadi');
    final digest = await Sha256().hash(bytes);
    final hex = digest.bytes.map((b) => b.toRadixString(16).padLeft(2, '0')).join();
    if (hex != info.sha256) throw Exception('fayl buzilgan (SHA-256 mos emas)');
    return bytes;
  }
}

/// Panel tepasidagi yangilanish taklifi. Windows'dan boshqa joyda (web)
/// hech narsa ko'rsatmaydi. `MaterialApp.builder` ichida ishlatiladi.
class PanelUpdateBanner extends StatefulWidget {
  const PanelUpdateBanner({
    super.key,
    required this.channel,
    required this.currentVersion,
    required this.exeName,
    required this.navigatorKey,
    required this.child,
  });

  final String channel;
  final String currentVersion;
  final String exeName;
  final GlobalKey<NavigatorState> navigatorKey;
  final Widget child;

  @override
  State<PanelUpdateBanner> createState() => _PanelUpdateBannerState();
}

class _PanelUpdateBannerState extends State<PanelUpdateBanner> {
  late final PanelUpdater _updater =
      PanelUpdater(channel: widget.channel, currentVersion: widget.currentVersion);
  Timer? _timer;
  PanelUpdateInfo? _info;
  bool _hidden = false;
  bool _busy = false;
  double? _progress;
  String? _error;

  @override
  void initState() {
    super.initState();
    if (!platform.panelSelfUpdateSupported) return;
    // Ochilishda darhol emas: kirish va birinchi so'rovlar xalaqit ko'rmasin.
    _timer = Timer(const Duration(seconds: 10), () {
      _check();
      _timer = Timer.periodic(const Duration(hours: 6), (_) => _check());
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  Future<void> _check() async {
    if (_busy) return;
    try {
      final info = await _updater.check();
      if (!mounted) return;
      setState(() {
        if (info != null && info.build != _info?.build) _hidden = false;
        _info = info;
      });
    } catch (e) {
      // Tarmoq yo'q - jim: keyingi tekshiruvda qayta uriniladi.
      debugPrint('[panel-update] tekshiruv: $e');
    }
  }

  Future<void> _install() async {
    final info = _info;
    final ctx = widget.navigatorKey.currentContext;
    if (info == null || ctx == null) return;
    if (!await platform.panelDirWritable()) {
      setState(() => _error = 'Panel papkasiga yozib bo\'lmadi. Panelni yozish huquqi bor papkadan '
          '(masalan F:\\OndexProd) ishga tushiring yoki administrator sifatida oching.');
      return;
    }
    if (!ctx.mounted) return;
    final ok = await showDialog<bool>(
      context: ctx,
      builder: (c) => AlertDialog(
        title: Text('Yangi versiya ${info.version} (${info.build})'),
        content: const Text('Panel yopiladi, yangilanadi va o\'zi qayta ochiladi (taxminan 10-30 soniya). '
            'Saqlanmagan o\'zgarishlar bo\'lsa, avval saqlang.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(c, false), child: const Text('Bekor')),
          FilledButton(onPressed: () => Navigator.pop(c, true), child: const Text('Yangilash')),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    setState(() {
      _busy = true;
      _error = null;
      _progress = 0;
    });
    try {
      if (!await _updater.verifySignature(info)) {
        throw Exception('imzo noto\'g\'ri - yangilanish rad etildi');
      }
      final zip = await _updater.download(info, onProgress: (p) {
        if (mounted) setState(() => _progress = p.clamp(0, 1).toDouble());
      });
      await platform.installPanelUpdate(zip, widget.exeName); // jarayon shu yerda tugaydi
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _progress = null;
        _error = 'Yangilanmadi: $e';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final info = _info;
    final show = info != null && !_hidden;
    return Column(
      children: [
        if (show)
          Material(
            color: Theme.of(context).colorScheme.primaryContainer,
            child: SafeArea(
              bottom: false,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
                child: Row(
                  children: [
                    const Icon(Icons.system_update_alt, size: 20),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Text(
                        _error ??
                            (_busy
                                ? 'Yuklanmoqda... ${((_progress ?? 0) * 100).round()}%'
                                : 'Yangi versiya ${info.version} (${info.build}) tayyor.'),
                      ),
                    ),
                    if (!_busy) ...[
                      TextButton(
                        onPressed: () => setState(() {
                          _hidden = true;
                          _error = null;
                        }),
                        child: const Text('Keyinroq'),
                      ),
                      const SizedBox(width: 8),
                      FilledButton(onPressed: _install, child: const Text('Yangilash')),
                    ] else
                      const SizedBox(
                        width: 20,
                        height: 20,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      ),
                  ],
                ),
              ),
            ),
          ),
        Expanded(child: widget.child),
      ],
    );
  }
}
