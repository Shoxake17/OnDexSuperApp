import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:ondex_admin/pages/flow_page.dart';

// Admin panel > OnDexFlow (ONDEXECOSY-662): yamoq qancha qurilmaga yetgani —
// relizdagi qurilmalar, har yamoq bo'yicha foiz, kutilmoqda va yiqildi.

http.Response _json(Object body, [int status = 200]) => http.Response(
    jsonEncode(body), status,
    headers: {'content-type': 'application/json; charset=utf-8'});

void main() {
  testWidgets('yamoq tarqalishi: foiz, kutilmoqda, yiqildi va qurilmalar soni', (tester) async {
    tester.view.physicalSize = const Size(1500, 1000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    await http.runWithClient(() async {
      await tester.pumpWidget(const MaterialApp(home: Scaffold(body: FlowPage())));
      await tester.pumpAndSettle();

      expect(find.text('Shu relizdagi qurilmalar: 4'), findsOneWidget);
      expect(find.text('24 soatda faol: 3'), findsOneWidget);
      expect(find.text('50%'), findsOneWidget);
      expect(find.byKey(const ValueKey('flow-reach-2')), findsOneWidget);
      expect(find.text('qurilmada ishlayapti (2 / 4)'), findsOneWidget);
      expect(find.textContaining('Kutilmoqda: 1'), findsOneWidget);
      expect(find.textContaining('Yiqildi: 1'), findsWidgets);
      // Qoralama yamoqda tarqalish ko'rsatilmaydi.
      expect(find.byKey(const ValueKey('flow-reach-3')), findsNothing);

      await tester.pumpWidget(const SizedBox()); // taymer to'xtaydi
    }, () => MockClient((req) async {
          switch (req.url.path) {
            case '/admin/flow/apps':
              return _json({
                'apps': [
                  {'id': 'app1', 'name': 'OnDex GO', 'platform': 'android', 'key_id': 'k1'}
                ]
              });
            case '/admin/flow/apps/app1/releases':
              return _json({
                'releases': [
                  {'id': 'r1', 'version': '0.1.8+8', 'created_at': '2026-12-01T10:00:00Z'}
                ]
              });
            case '/admin/flow/releases/r1/patches':
              return _json({
                'patches': [
                  {
                    'id': 'p3', 'number': 3, 'status': 'draft', 'rollout_percent': 0, 'channel': 'stable',
                    'note': '', 'rev': 1, 'created_at': '2026-12-13T12:00:00Z',
                    'stats': {'downloads': 0, 'installs': 0, 'failures': 0},
                  },
                  {
                    'id': 'p2', 'number': 2, 'status': 'active', 'rollout_percent': 100, 'channel': 'stable',
                    'note': 'Ovoz', 'rev': 3, 'created_at': '2026-12-13T11:00:00Z',
                    'stats': {'downloads': 3, 'installs': 2, 'failures': 1},
                  },
                ]
              });
            case '/admin/flow/releases/r1/devices':
              return _json({
                'total': 4,
                'active_24h': 3,
                'on_release': 2,
                'last_seen': '2026-12-13T12:30:00Z',
                'patches': {
                  '2': {'running': 2, 'pending': 1, 'failed': 1}
                },
              });
          }
          return _json({'error': 'topilmadi'}, 404);
        }));
  });
}
