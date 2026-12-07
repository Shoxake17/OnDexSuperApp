import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ondex_admin/pages/flags_page.dart';

// Admin panel > Feature flag'lar (AS-1.2): ro'yxat, kimga yoqiqligi va
// "O'chirish" — TO'LIQ holatni enabled=false bilan yuboradi (foiz va
// ro'yxatlar yo'qolmasin, keyin qayta yoqish mumkin bo'lsin).

http.Response _json(Object body, [int status = 200]) => http.Response(
    jsonEncode(body), status,
    headers: {'content-type': 'application/json; charset=utf-8'});

void main() {
  testWidgets('ro\'yxat va o\'chirish tugmasi to\'liq holatni saqlaydi', (tester) async {
    tester.view.physicalSize = const Size(1400, 1000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    var club = <String, dynamic>{
      'key': 'club.enabled',
      'description': 'Computer Club',
      'enabled': true,
      'rollout_percent': 30,
      'allow_businesses': ['b1'],
      'deny_businesses': ['b9'],
      'allow_users': <String>[],
      'public': true,
      'updated_by': 'admin-1',
      'updated_at': '2026-12-07T05:00:00Z',
    };
    final off = <String, dynamic>{
      'key': 'srv.internal',
      'description': '',
      'enabled': false,
      'rollout_percent': 0,
      'allow_businesses': <String>[],
      'deny_businesses': <String>[],
      'allow_users': <String>[],
      'public': false,
    };
    Map<String, dynamic>? putBody;
    String? putPath;

    await http.runWithClient(() async {
      await tester.pumpWidget(const MaterialApp(home: FlagsPage()));
      await tester.pumpAndSettle();

      expect(find.text('club.enabled'), findsOneWidget);
      expect(find.text('srv.internal'), findsOneWidget);
      expect(find.textContaining('30% + ruxsat ro\'yxati (1)'), findsOneWidget);
      expect(find.textContaining('Hech kimga'), findsOneWidget);
      expect(find.text('taqiq: 1'), findsOneWidget);
      // O'chiq flag'da "O'chirish" tugmasi yo'q.
      expect(find.byKey(const ValueKey('flag-kill-srv.internal')), findsNothing);

      await tester.tap(find.byKey(const ValueKey('flag-kill-club.enabled')));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, 'O\'chirish').last);
      await tester.pumpAndSettle();

      expect(putPath, '/admin/flags/club.enabled');
      expect(putBody!['enabled'], false);
      expect(putBody!['rollout_percent'], 30);
      expect(putBody!['allow_businesses'], ['b1']);
      expect(putBody!['deny_businesses'], ['b9']);
      expect(putBody!['public'], true);
      expect(putBody!['description'], 'Computer Club');
      // Ro'yxat qayta yuklandi — endi o'chiq.
      expect(find.byKey(const ValueKey('flag-kill-club.enabled')), findsNothing);
    }, () => MockClient((req) async {
          if (req.method == 'PUT' && req.url.path.startsWith('/admin/flags/')) {
            putPath = req.url.path;
            putBody = Map<String, dynamic>.from(jsonDecode(req.body) as Map);
            club = {...club, ...putBody!};
            return _json(club);
          }
          if (req.url.path == '/admin/flags') {
            return _json({'flags': [club, off]});
          }
          return _json({'error': 'kutilmagan ${req.method} ${req.url}'}, 404);
        }));
  });

  testWidgets('yangi flag: noto\'g\'ri kalit yuborilmaydi', (tester) async {
    tester.view.physicalSize = const Size(1400, 1000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    var puts = 0;

    await http.runWithClient(() async {
      await tester.pumpWidget(const MaterialApp(home: FlagsPage()));
      await tester.pumpAndSettle();
      expect(find.text('Hali flag yo\'q'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('flags-new')));
      await tester.pumpAndSettle();
      await tester.enterText(find.byKey(const ValueKey('flag-key')), 'Club!');
      await tester.tap(find.byKey(const ValueKey('flag-save')));
      await tester.pumpAndSettle();
      expect(find.textContaining('Kalit: kichik lotin harfi'), findsOneWidget);
      expect(puts, 0);
    }, () => MockClient((req) async {
          if (req.method == 'PUT') puts++;
          return _json({'flags': <Object>[]});
        }));
  });
}
