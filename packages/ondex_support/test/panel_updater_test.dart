import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ondex_support/src/panel_updater.dart';

// Test vektori: `go run ./cmd/panelsign -channel admin-win -version 0.1.0+1`
// bilan "ondex-panel-test-vector" baytlariga HAQIQIY kalit bilan qo'yilgan
// imzo. Go (panelsign/r2upload) va Dart bir xil xabar shaklini ishlatishini
// shu test isbotlaydi.
const _payload = 'ondex-panel-test-vector';
const _sha = 'c31bd9bd0626b597145d66ac9c7df8ebd381e2b66987e503be8ec57be4d89325';
const _sig = 'szjQdNnMvvYSjJurILvW0dkoocWiEMBmJyEgx8X3LH10VAAt16g0W1tPAPHOzJxxoEgfVxeKIYyoIM0t6uo+DA==';
const _base = 'https://cdn.ondex.uz/releases/admin-win/';

PanelUpdateInfo _info({String version = '0.1.0', int build = 1, String sig = _sig, String sha = _sha}) =>
    PanelUpdateInfo(
      version: version,
      build: build,
      url: '${_base}ondex-admin-win-$version-$build.zip',
      sha256: sha,
      signature: sig,
      sizeBytes: _payload.length,
    );

PanelUpdater _updater(String current, MockClient client) =>
    PanelUpdater(channel: 'admin-win', currentVersion: current, client: client);

void main() {
  final noNet = MockClient((_) async => http.Response('', 500));

  test('haqiqiy imzo qabul qilinadi', () async {
    expect(await _updater('0.0.9+0', noNet).verifySignature(_info()), isTrue);
  });

  test('versiya, kanal yoki xesh almashtirilsa imzo rad etiladi', () async {
    expect(await _updater('0.0.9+0', noNet).verifySignature(_info(build: 2)), isFalse);
    expect(await _updater('0.0.9+0', noNet).verifySignature(_info(sha: 'a' * 64)), isFalse);
    final other = PanelUpdater(channel: 'restoran-win', currentVersion: '0.0.9+0', client: noNet);
    expect(await other.verifySignature(_info()), isFalse);
    expect(await _updater('0.0.9+0', noNet).verifySignature(_info(sig: 'AAAA')), isFalse);
  });

  MockClient manifest(Map<String, Object?> body) => MockClient((req) async {
        if (req.url.path.endsWith('latest.json')) return http.Response(jsonEncode(body), 200);
        return http.Response.bytes(utf8.encode(_payload), 200);
      });

  Map<String, Object?> m({int build = 5, String? url}) => {
        'version': '0.1.0',
        'build': build,
        'url': url ?? '${_base}x.zip',
        'size_bytes': _payload.length,
        'sha256': _sha,
        'signature': _sig,
      };

  test('yangi build bo`lsa taklif, eski yoki teng bo`lsa yo`q', () async {
    expect(await _updater('0.1.0+4', manifest(m())).check(), isNotNull);
    expect(await _updater('0.1.0+5', manifest(m())).check(), isNull);
    expect(await _updater('0.1.0+9', manifest(m())).check(), isNull);
  });

  test('dev build avtomatik yangilanmaydi', () async {
    expect(await _updater('dev', manifest(m())).check(), isNull);
    expect(await _updater('0.1.0-dev+3', manifest(m())).check(), isNull);
  });

  test('begona manzilga ishora qilgan manifest rad etiladi', () async {
    expect(_updater('0.1.0+1', manifest(m(url: 'https://evil.example/x.zip'))).check(), throwsException);
    expect(_updater('0.1.0+1', manifest(m(url: 'https://cdn.ondex.uz/releases/restoran-win/x.zip'))).check(),
        throwsException);
  });

  test('yuklangan fayl xeshi tekshiriladi', () async {
    final ok = await _updater('0.0.1+0', manifest(m())).download(_info());
    expect(utf8.decode(ok), _payload);
    final bad = MockClient((_) async => http.Response.bytes(utf8.encode('ondex-panel-test-vectoX'), 200));
    expect(_updater('0.0.1+0', bad).download(_info()), throwsException);
  });

  test('signedMessage Go bilan bir xil shaklda', () {
    expect(utf8.decode(PanelUpdater.signedMessage('admin-win', '0.1.0+1', _sha.toUpperCase())),
        'ondex-panel-update/v1\nadmin-win\n0.1.0+1\n$_sha');
  });
}
