import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ondex_core/ondex_core.dart';

/// Markaziy sessiya (A4a): kirish, 401 -> bitta refresh -> qayta yuborish,
/// parallel 401'lar BITTA refresh, rad etilgan refresh -> chiqish, tarmoq
/// xatosida sessiya saqlanadi.
void main() {
  http.Response json(int code, Object body) => http.Response(
    jsonEncode(body),
    code,
    headers: {'content-type': 'application/json'},
  );

  late int refreshCalls;
  late String validAccess;
  late Future<http.Response> Function(http.Request) refreshReply;

  MockClient server() => MockClient((req) async {
    switch (req.url.path) {
      case '/v2/auth/merchant/otp/verify':
        final b = jsonDecode(req.body) as Map;
        if (b['code'] == 'owner') {
          return json(200, {
            'mfa_required': true,
            'mfa_token': 'omfa_x',
            'method': 'totp',
          });
        }
        return json(200, {'access_token': 'a1', 'refresh_token': 'ort_1'});
      case '/v2/auth/merchant/password':
        final b = jsonDecode(req.body) as Map;
        if (b['password'] != 'togri')
          return json(401, {'error': 'login yoki parol noto\'g\'ri'});
        return json(200, {
          'mfa_required': true,
          'mfa_token': 'omfa_1',
          'method': 'otp',
        });
      case '/v2/auth/mfa/factor':
        return json(200, {
          'mfa_required': true,
          'mfa_token': 'omfa_2',
          'method': 'totp_enroll',
        });
      case '/v2/auth/mfa/totp/enroll':
        return json(200, {
          'secret': 'ABCDEF',
          'otpauth_uri': 'otpauth://totp/OnDex:x?secret=ABCDEF',
        });
      case '/v2/auth/mfa/totp/confirm':
        final b = jsonDecode(req.body) as Map;
        if (b['code'] != '123456')
          return json(401, {'error': 'tasdiqlash kodi noto\'g\'ri'});
        return json(200, {
          'tokens': {'access_token': 'aE', 'refresh_token': 'ort_E'},
          'recovery_codes': List.generate(10, (i) => 'AAAAA-BBBB$i'),
        });
      case '/v2/auth/mfa/verify':
        return json(200, {'access_token': 'aT', 'refresh_token': 'ort_T'});
      case '/v2/auth/token/refresh':
        refreshCalls++;
        await Future<void>.delayed(const Duration(milliseconds: 20));
        return refreshReply(req);
      case '/me':
        if (req.headers['Authorization'] == 'Bearer $validAccess') {
          return json(200, {'id': 'u1', 'role': 'waiter'});
        }
        return json(401, {'error': 'sessiya tugagan'});
    }
    return json(404, {'error': 'yoq'});
  });

  setUp(() {
    refreshCalls = 0;
    validAccess = 'a1';
    refreshReply = (_) async =>
        json(200, {'access_token': 'a2', 'refresh_token': 'ort_2'});
  });

  Future<T> run<T>(Future<T> Function() body) =>
      http.runWithClient(body, server);

  test(
    'kirish access va refresh tokenni o\'rnatadi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      await api.merchantVerify(
        '+998900000000',
        '123456',
        clientId: 'ondex-pro',
      );
      expect(api.token, 'a1');
      expect(api.refreshToken, 'ort_1');
      expect(api.isCentralSession, isTrue);
    }),
  );

  test(
    'egasi (mfa_required) — aniq xato, token o\'rnatilmaydi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      await expectLater(
        api.merchantVerify('+998900000000', 'owner', clientId: 'ondex-pro'),
        throwsA(isA<ApiException>()),
      );
      expect(api.token, isNull);
    }),
  );

  test(
    '401 -> refresh -> so\'rov qayta yuboriladi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      await api.merchantVerify('+998900000000', '1', clientId: 'ondex-go');
      validAccess = 'a2'; // a1 eskirdi
      final me = await api.send('GET', '/me');
      expect(me['id'], 'u1');
      expect(api.token, 'a2');
      expect(api.refreshToken, 'ort_2');
      expect(refreshCalls, 1);
    }),
  );

  // ONDEXECOSY-562: fonda refresh yuborilmaydi — ilova old planga chiqquncha
  // kutadi (muzlatilgan jarayonda javob yo'qolib sessiya yopilardi).
  test(
    'deferRefreshInBackground: refresh old planni kutadi, keyin bitta yuboriladi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      await api.merchantVerify('+998900000000', '1', clientId: 'ondex-go');
      final foreground = Completer<void>();
      api
        ..deferRefreshInBackground = true
        ..foregroundGate = () => foreground.future;
      validAccess = 'a2';
      var done = false;
      final f = Future.wait(List.generate(3, (_) => api.send('GET', '/me')))
          .then((r) {
            done = true;
            return r;
          });
      await Future<void>.delayed(const Duration(milliseconds: 80));
      expect(refreshCalls, 0, reason: 'fonda refresh yuborilmasligi kerak');
      expect(done, isFalse);
      foreground.complete();
      final res = await f;
      expect(res.every((m) => m['id'] == 'u1'), isTrue);
      expect(refreshCalls, 1);
      expect(api.refreshToken, 'ort_2');
    }),
  );

  // ONDEXECOSY-550: javob yo'qolsa (jarayon o'ldi) qayta ishga tushgan ilova
  // xuddi shu eski token + SHU kalit bilan qayta so'raydi; muvaffaqiyatdan
  // keyin kalit o'chadi.
  test(
    'retry_key: javob yo\'qolsa kalit saqlanadi va takrorda qayta ishlatiladi',
    () async {
      final store = _MemTokenStore();
      final bodies = <Map<String, dynamic>>[];
      var lose = true;
      final mock = MockClient((req) async {
        if (req.url.path == '/v2/auth/token/refresh') {
          bodies.add(jsonDecode(req.body) as Map<String, dynamic>);
          if (lose) throw http.ClientException('javob yo\'qoldi');
          return json(200, {'access_token': 'a2', 'refresh_token': 'ort_2'});
        }
        if (req.url.path == '/me') {
          return req.headers['Authorization'] == 'Bearer a2'
              ? json(200, {'id': 'u1'})
              : json(401, {'error': 'eskirgan'});
        }
        return json(404, {});
      });
      await http.runWithClient(() async {
        final api = ApiClient(baseUrl: 'http://x')..attachStore(store);
        await api.adoptLogin({'access_token': 'a1', 'refresh_token': 'ort_1'});
        await expectLater(api.send('GET', '/me'), throwsA(anything));
        expect(bodies.single['refresh_token'], 'ort_1');
        final key = bodies.single['retry_key'] as String;
        expect(key, hasLength(64));
        expect(
          (jsonDecode(store.value!) as Map)['k'],
          key,
          reason: 'kalit so\'rovdan OLDIN saqlanishi shart',
        );

        // "Qayta ishga tushish": yangi klient diskdan tiklaydi.
        lose = false;
        final api2 = ApiClient(baseUrl: 'http://x')..attachStore(store);
        expect(await api2.restoreSession(), isTrue);
        expect((await api2.send('GET', '/me'))['id'], 'u1');
        expect(bodies[1]['refresh_token'], 'ort_1');
        expect(bodies[1]['retry_key'], key, reason: 'takror xuddi shu kalit');
        expect(api2.pendingRetryKey, isNull);
        expect((jsonDecode(store.value!) as Map).containsKey('k'), isFalse);
        expect(api2.refreshToken, 'ort_2');

        // Keyingi (yangi) refresh — YANGI kalit.
        expect(bodies.length, 2);
      }, () => mock);
    },
  );

  test(
    'bayroq o\'chiq (kuryer ilovasi) — eshik chaqirilmaydi, refresh darhol',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      await api.merchantVerify('+998900000000', '1', clientId: 'ondex-go');
      var gated = false;
      api.foregroundGate = () async => gated = true;
      validAccess = 'a2';
      expect((await api.send('GET', '/me'))['id'], 'u1');
      expect(gated, isFalse);
      expect(refreshCalls, 1);
    }),
  );

  test(
    'parallel 401 lar BITTA refresh ni kutadi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      await api.merchantVerify('+998900000000', '1', clientId: 'ondex-go');
      validAccess = 'a2';
      final res = await Future.wait(
        List.generate(5, (_) => api.send('GET', '/me')),
      );
      expect(res.every((m) => m['id'] == 'u1'), isTrue);
      expect(refreshCalls, 1);
    }),
  );

  test(
    'refresh rad etilsa — sessiya o\'chadi, onUnauthorized chaqiriladi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      var lost = 0;
      api.onUnauthorized = () => lost++;
      await api.merchantVerify('+998900000000', '1', clientId: 'ondex-pro');
      validAccess = 'boshqa';
      refreshReply = (_) async =>
          json(401, {'error': 'sessiya xavfsizlik sababli yopildi'});
      await expectLater(
        api.send('GET', '/me'),
        throwsA(
          isA<ApiException>().having(
            (e) => e.isUnauthorized,
            'isUnauthorized',
            isTrue,
          ),
        ),
      );
      expect(lost, 1);
      expect(api.refreshToken, isNull);
      // access token ilova handleri uchun qoladi ("token null" = login xatosi)
      expect(api.token, isNotNull);
    }),
  );

  test(
    'refresh paytida tarmoq xatosi — sessiya SAQLANADI, chiqarilmaydi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      var lost = 0;
      api.onUnauthorized = () => lost++;
      await api.merchantVerify('+998900000000', '1', clientId: 'ondex-pro');
      validAccess = 'boshqa';
      refreshReply = (_) async => throw http.ClientException('tarmoq yo\'q');
      await expectLater(
        api.send('GET', '/me'),
        throwsA(
          isA<ApiException>().having((e) => e.isNetwork, 'isNetwork', isTrue),
        ),
      );
      expect(lost, 0);
      expect(api.refreshToken, 'ort_1');
    }),
  );

  test(
    'egasi: parol -> kod -> TOTP ulash -> sessiya + 10 tiklash kodi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      var lost = 0;
      api.onUnauthorized = () => lost++;
      await expectLater(
        api.merchantLoginPassword(
          '+998900000000',
          'xato',
          clientId: 'merchant-desktop',
        ),
        throwsA(isA<ApiException>().having((e) => e.statusCode, 'status', 401)),
      );
      expect(
        lost,
        0,
        reason:
            "noto'g'ri parol sessiya tugashi emas — onUnauthorized chaqirilmaydi",
      );
      var s = await api.merchantLoginPassword(
        '+998900000000',
        'togri',
        clientId: 'merchant-desktop',
      );
      expect(s.done, isFalse);
      expect(s.method, 'otp');
      expect(api.token, isNull);
      s = await api.mfaFactor(s.mfaToken!, code: '424242');
      expect(s.method, 'totp_enroll');
      final en = await api.mfaEnroll(s.mfaToken!);
      expect(en.uri, startsWith('otpauth://totp/'));
      await expectLater(
        api.mfaConfirm(s.mfaToken!, '000000'),
        throwsA(isA<ApiException>()),
      );
      expect(lost, 0);
      final codes = await api.mfaConfirm(s.mfaToken!, '123456');
      expect(codes, hasLength(10));
      expect(api.token, 'aE');
      expect(api.refreshToken, 'ort_E');
    }),
  );

  test(
    'egasi: TOTP bilan kirish sessiyani o\'rnatadi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x');
      final s = await api.mfaVerify('omfa_t', '654321');
      expect(s.done, isTrue);
      expect(api.token, 'aT');
      expect(api.isCentralSession, isTrue);
    }),
  );

  test(
    'eski (HS256) sessiyada refresh urinilmaydi',
    () => run(() async {
      final api = ApiClient(baseUrl: 'http://x')..token = 'eski';
      var lost = 0;
      api.onUnauthorized = () => lost++;
      await expectLater(api.send('GET', '/me'), throwsA(isA<ApiException>()));
      expect(refreshCalls, 0);
      expect(lost, 1);
    }),
  );
}

class _MemTokenStore extends TokenStore {
  _MemTokenStore() : super('test');
  String? value;
  @override
  Future<String?> read() async => value;
  @override
  Future<void> write(String token) async => value = token;
  @override
  Future<void> clear() async => value = null;
}
