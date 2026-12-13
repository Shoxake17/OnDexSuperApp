import 'dart:async';
import 'dart:convert';

import 'package:cryptography/cryptography.dart';
import 'package:http/http.dart' as http;

import 'app_update_key.dart';

/// ┌─ MOBIL ILOVA O'ZINI YANGILASHI (ONDEXECOSY-663) ─────────────────────┐
/// OnDexFlow yamog'i faqat Dart kodini almashtiradi. Plagin yoki Android
/// sozlamasi o'zgarsa yangi APK kerak - avval u saytdan QO'LDA yuklanardi
/// va telefonlar eski versiyada qolib ketardi (0.1.6 dagi telefon 0.1.8
/// yamoqlarini hech qachon olmasdi).
///
/// Endi ilova `cdn.ondex.uz/releases/<kanal>/latest.json` ni tekshiradi,
/// APK'ni o'zi yuklaydi va Android o'rnatish oynasini ochadi.
///
/// Xavfsizlik zanjiri (hammasi o'tmasa O'RNATILMAYDI):
///   1. manifest va APK faqat https://cdn.ondex.uz/releases/<kanal>/ dan;
///   2. Ed25519 imzo ilova ichidagi ochiq kalit bilan to'g'ri - xabar
///      kanal + versiya + SHA-256 + min_build ni bog'laydi;
///   3. yuklangan faylning SHA-256 i va hajmi manifestdagiga teng;
///   4. Android o'zi APK imzo sertifikati o'rnatilgan ilovaniki bilan bir
///      xilligini tekshiradi.
/// └──────────────────────────────────────────────────────────────────────┘

const _cdn = 'https://cdn.ondex.uz';
const maxApkBytes = 300 * 1024 * 1024;

class AppUpdateInfo {
  AppUpdateInfo({
    required this.version,
    required this.build,
    required this.url,
    required this.sha256,
    required this.signature,
    required this.sizeBytes,
    required this.minBuild,
  });

  final String version;
  final int build;
  final String url;
  final String sha256;
  final String signature;
  final int sizeBytes;

  /// Shundan eski build'lar majburiy yangilanadi (0 - majburiy emas).
  final int minBuild;

  String get fullVersion => '$version+$build';

  static AppUpdateInfo? tryParse(Object? raw) {
    if (raw is! Map) return null;
    final v = raw['version'], b = raw['build'], u = raw['url'], s = raw['sha256'];
    final g = raw['signature'], size = raw['size_bytes'], min = raw['min_build'] ?? 0;
    if (v is! String || b is! int || u is! String || s is! String || g is! String || size is! int || min is! int) {
      return null;
    }
    return AppUpdateInfo(
      version: v,
      build: b,
      url: u,
      sha256: s.toLowerCase(),
      signature: g,
      sizeBytes: size,
      minBuild: min,
    );
  }
}

/// Yangilash mantig'i (UI va platformasiz - testlanadi).
class AppUpdater {
  AppUpdater({
    required this.channel,
    required this.currentVersion,
    http.Client? client,
    String? publicKeyB64,
  })  : _client = client ?? http.Client(),
        _publicKey = publicKeyB64 ?? kAppUpdatePublicKey;

  /// `ondexgo`, `android` (mijoz) yoki `ondexpro` (ofitsiant).
  final String channel;

  /// Ilovaning `ONDEX_APP_VERSION` i (masalan `0.1.8+8`).
  final String currentVersion;
  final http.Client _client;
  final String _publicKey;

  /// Joriy build raqami; dev yoki tanilmagan versiyada `null` - qo'lda
  /// yig'ilgan build'lar avtomatik yangilanmaydi.
  int? get currentBuild {
    final m = RegExp(r'^\d+\.\d+\.\d+\+(\d+)$').firstMatch(currentVersion.trim());
    return m == null ? null : int.tryParse(m.group(1)!);
  }

  String get _prefix => '$_cdn/releases/$channel/';

  /// Majburiymi: joriy build manifestdagi `min_build` dan eski.
  bool isMandatory(AppUpdateInfo info) {
    final cur = currentBuild;
    return cur != null && cur < info.minBuild;
  }

  /// Yangi, imzosi to'g'ri reliz bo'lsa - uning ma'lumoti, aks holda `null`.
  /// Manifest buzilgan yoki imzosiz bo'lsa xato tashlaydi.
  Future<AppUpdateInfo?> check() async {
    final cur = currentBuild;
    if (cur == null) return null;
    final res = await _client
        .get(Uri.parse('${_prefix}latest.json'), headers: {'Cache-Control': 'no-cache'})
        .timeout(const Duration(seconds: 15));
    if (res.statusCode == 404) return null; // hali reliz joylanmagan
    if (res.statusCode != 200) throw Exception('manifest HTTP ${res.statusCode}');
    final info = AppUpdateInfo.tryParse(jsonDecode(res.body));
    if (info == null) throw Exception('manifest shakli noto\'g\'ri yoki imzosiz');
    if (info.build <= cur) return null;
    if (!info.url.startsWith(_prefix)) throw Exception('manifest begona manzilga ishora qilyapti');
    if (info.sizeBytes <= 0 || info.sizeBytes > maxApkBytes) throw Exception('reliz hajmi g\'alati');
    if (!await verifySignature(info)) throw Exception('reliz imzosi noto\'g\'ri');
    return info;
  }

  /// Imzolangan xabar - Go'dagi `panelupdate.AppMessage` bilan AYNAN bir xil.
  static List<int> signedMessage(String channel, String fullVersion, String sha256hex, int minBuild) =>
      utf8.encode('ondex-app-update/v1\n$channel\n$fullVersion\n${sha256hex.toLowerCase()}\n$minBuild');

  Future<bool> verifySignature(AppUpdateInfo info) async {
    try {
      final sig = base64.decode(info.signature);
      final pub = base64.decode(_publicKey);
      return await Ed25519().verify(
        signedMessage(channel, info.fullVersion, info.sha256, info.minBuild),
        signature: Signature(sig, publicKey: SimplePublicKey(pub, type: KeyPairType.ed25519)),
      );
    } catch (_) {
      return false;
    }
  }

  /// APK'ni bo'laklab `write` ga beradi (100 MB xotiraga yig'ilmaydi) va
  /// oxirida hajm hamda SHA-256 ni tekshiradi. Mos kelmasa xato - chaqiruvchi
  /// faylni o'chiradi. `onProgress` 0..1.
  Future<void> download(
    AppUpdateInfo info, {
    required FutureOr<void> Function(List<int> chunk) write,
    void Function(double)? onProgress,
  }) async {
    final res = await _client.send(http.Request('GET', Uri.parse(info.url))).timeout(const Duration(seconds: 30));
    if (res.statusCode != 200) throw Exception('yuklash HTTP ${res.statusCode}');
    final sink = Sha256().newHashSink();
    var got = 0;
    await for (final chunk in res.stream.timeout(const Duration(minutes: 2))) {
      got += chunk.length;
      if (got > info.sizeBytes) throw Exception('fayl kutilganidan katta');
      sink.add(chunk);
      await write(chunk);
      onProgress?.call(got / info.sizeBytes);
    }
    sink.close();
    if (got != info.sizeBytes) throw Exception('fayl to\'liq yuklanmadi');
    final hex = (await sink.hash()).bytes.map((b) => b.toRadixString(16).padLeft(2, '0')).join();
    if (hex != info.sha256) throw Exception('fayl buzilgan (SHA-256 mos emas)');
  }
}
