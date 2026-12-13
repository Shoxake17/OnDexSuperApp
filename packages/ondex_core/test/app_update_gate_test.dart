import 'dart:convert';

import 'package:cryptography/cryptography.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ondex_core/ondex_core.dart';

// Ilova ichidagi yangilash taklifi (ONDEXECOSY-663): oddiy reliz - tepada
// banner, `min_build` dan eski - ilova yopiladigan majburiy ekran.
void main() {
  const channel = MethodChannel('com.ondex/app_update');
  final android = TargetPlatformVariant.only(TargetPlatform.android);
  final calls = <String>[];
  var canInstall = false;
  late SimpleKeyPair keys;
  late String pubB64;

  setUpAll(() async {
    keys = await Ed25519().newKeyPair();
    pubB64 = base64.encode((await keys.extractPublicKey()).bytes);
  });

  setUp(() {
    calls.clear();
    canInstall = false;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (c) async {
      calls.add(c.method);
      return switch (c.method) {
        'cacheDir' => '/tmp/updates',
        'canInstall' => canInstall,
        _ => null,
      };
    });
  });

  tearDown(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, null);
  });

  Future<AppUpdater> updater({required int minBuild}) async {
    const sha = '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef';
    final sig = await Ed25519().sign(AppUpdater.signedMessage('ondexgo', '0.1.9+9', sha, minBuild), keyPair: keys);
    final body = jsonEncode({
      'version': '0.1.9',
      'build': 9,
      'url': 'https://cdn.ondex.uz/releases/ondexgo/ondexgo-0.1.9-9.apk',
      'size_bytes': 100,
      'sha256': sha,
      'signature': base64.encode(sig.bytes),
      'min_build': minBuild,
    });
    return AppUpdater(
      channel: 'ondexgo',
      currentVersion: '0.1.8+8',
      publicKeyB64: pubB64,
      client: MockClient((_) async => http.Response(body, 200)),
    );
  }

  Future<void> pumpGate(WidgetTester tester, AppUpdater u) async {
    await tester.pumpWidget(MaterialApp(
      builder: (context, child) => AppUpdateGate(channel: 'ondexgo', updater: u, child: child!),
      home: const Scaffold(body: Text('ilova')),
    ));
    await tester.runAsync(() => Future<void>.delayed(Duration.zero));
    await tester.pump(const Duration(seconds: 11));
    for (var i = 0; i < 5; i++) {
      await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 50)));
      await tester.pump();
    }
  }

  testWidgets('oddiy reliz: banner, "Keyinroq" yashiradi', (tester) async {
    await pumpGate(tester, await tester.runAsync(() => updater(minBuild: 0)) as AppUpdater);
    expect(find.textContaining('Yangi versiya 0.1.9 (9)'), findsOneWidget);
    expect(find.text('ilova'), findsOneWidget);
    await tester.tap(find.text('Keyinroq'));
    await tester.pump();
    expect(find.textContaining('Yangi versiya'), findsNothing);
    expect(find.text('ilova'), findsOneWidget);
  }, variant: android);

  testWidgets('min_build: majburiy ekran ilovani yopadi', (tester) async {
    await pumpGate(tester, await tester.runAsync(() => updater(minBuild: 9)) as AppUpdater);
    expect(find.text('Ilovani yangilang'), findsOneWidget);
    expect(find.text('ilova'), findsNothing);
  }, variant: android);

  testWidgets('ruxsat yo\'q: sozlamalar ochiladi, yuklash boshlanmaydi', (tester) async {
    await pumpGate(tester, await tester.runAsync(() => updater(minBuild: 0)) as AppUpdater);
    await tester.tap(find.text('Yangilash'));
    for (var i = 0; i < 3; i++) {
      await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 20)));
      await tester.pump();
    }
    expect(calls, containsAllInOrder(['cacheDir', 'canInstall', 'openInstallSettings']));
    expect(calls, isNot(contains('install')));
    expect(find.textContaining('Bir martalik ruxsat'), findsOneWidget);
  }, variant: android);
}
