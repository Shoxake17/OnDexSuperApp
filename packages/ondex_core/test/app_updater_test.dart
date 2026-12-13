import 'dart:convert';

import 'package:cryptography/cryptography.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ondex_core/ondex_core.dart';

// Ilova o'zini yangilashi (ONDEXECOSY-663): imzosiz, begona yoki buzilgan
// reliz hech qachon o'rnatilmasligi shu yerda qulflangan.
void main() {
  const prefix = 'https://cdn.ondex.uz/releases/ondexgo/';
  final apk = utf8.encode('soxta-apk-baytlari' * 100);
  late SimpleKeyPair keys;
  late String pubB64;
  late String sha;

  setUpAll(() async {
    keys = await Ed25519().newKeyPair();
    pubB64 = base64.encode((await keys.extractPublicKey()).bytes);
    sha = (await Sha256().hash(apk)).bytes.map((b) => b.toRadixString(16).padLeft(2, '0')).join();
  });

  Future<Map<String, Object?>> manifest({int build = 9, int minBuild = 0, String? url, bool sign = true}) async {
    final sig = await Ed25519().sign(AppUpdater.signedMessage('ondexgo', '0.1.9+$build', sha, minBuild), keyPair: keys);
    return {
      'version': '0.1.9',
      'build': build,
      'url': url ?? '${prefix}ondexgo-0.1.9-$build.apk',
      'size_bytes': apk.length,
      'sha256': sha,
      if (sign) 'signature': base64.encode(sig.bytes),
      'min_build': minBuild,
    };
  }

  AppUpdater updater(Map<String, Object?> m, {String current = '0.1.8+8', List<int>? body}) => AppUpdater(
        channel: 'ondexgo',
        currentVersion: current,
        publicKeyB64: pubB64,
        client: MockClient((req) async {
          if (req.url.toString() == '${prefix}latest.json') return http.Response(jsonEncode(m), 200);
          return http.Response.bytes(body ?? apk, 200);
        }),
      );

  test('xabar shakli Go bilan bir xil (panelupdate.AppMessage)', () {
    const good = '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef';
    expect(utf8.decode(AppUpdater.signedMessage('ondexgo', '0.1.9+9', good, 8)),
        'ondex-app-update/v1\nondexgo\n0.1.9+9\n$good\n8');
  });

  test('yangi imzoli reliz topiladi, majburiy emas', () async {
    final u = updater(await manifest());
    final info = await u.check();
    expect(info?.build, 9);
    expect(u.isMandatory(info!), isFalse);
  });

  test('min_build joriydan katta - majburiy', () async {
    final u = updater(await manifest(minBuild: 9));
    expect(u.isMandatory((await u.check())!), isTrue);
  });

  test('eski yoki teng build va dev build - taklif yo\'q', () async {
    expect(await updater(await manifest(build: 8)).check(), isNull);
    expect(await updater(await manifest(), current: '0.1.8-dev+8').check(), isNull);
    expect(await updater(await manifest(), current: 'dev').check(), isNull);
  });

  test('imzosiz, soxta imzo, begona manzil - rad etiladi', () async {
    await expectLater(updater(await manifest(sign: false)).check(), throwsException);
    final forged = await manifest()..['min_build'] = 9; // imzodan keyin o'zgartirilgan
    await expectLater(updater(forged).check(), throwsException);
    await expectLater(updater(await manifest(url: 'https://evil.example/x.apk')).check(), throwsException);
    await expectLater(
        updater(await manifest(url: 'https://cdn.ondex.uz/releases/ondexgo.evil/x.apk')).check(), throwsException);
  });

  test('ilovaga joylangan kalit bilan begona imzo o\'tmaydi', () async {
    final u = AppUpdater(
      channel: 'ondexgo',
      currentVersion: '0.1.8+8',
      client: MockClient((_) async => http.Response(jsonEncode(await manifest()), 200)),
    );
    await expectLater(u.check(), throwsException);
  });

  test("yuklash: to'g'ri fayl o'tadi, buzilgan yoki qisqa fayl rad etiladi", () async {
    final m = await manifest();
    final ok = updater(m);
    final got = <int>[];
    double last = 0;
    await ok.download((await ok.check())!, write: got.addAll, onProgress: (p) => last = p);
    expect(got, apk);
    expect(last, 1);

    final broken = List<int>.from(apk)..[0] ^= 1;
    final b = updater(m, body: broken);
    await expectLater(b.download((await b.check())!, write: (_) {}), throwsException);

    final short = updater(m, body: apk.sublist(1));
    await expectLater(short.download((await short.check())!, write: (_) {}), throwsException);
  });
}
