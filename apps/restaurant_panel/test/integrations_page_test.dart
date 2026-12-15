import 'dart:convert';

import 'package:chust_restaurant/api.dart';
import 'package:chust_restaurant/pages/integrations_page.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

// "Integratsiyalar" markazi (ONDEXECOSY-699).
//
// ┌─ NIMA QULFLANADI ──────────────────────────────────────────────────┐
//  1. Har bir xizmat kartasi: logo, nom, holat — holat FAQAT serverdan;
//  2. Maketdagi "Qo'llanma", "Yangi integratsiya" va banner YO'Q;
//  3. Hali qurilmagan xizmat (Octo) "Tez orada" va bosilmaydi;
//  4. Payme/Click/Uzum shu yerda yoqiladi — butun `payment_methods`
//     yuboriladi, faqat bittasi o'zgaradi;
//  5. Rahmat ulanmagan bo'lsa to'lov ilovasini yoqib bo'lmaydi;
//  6. Rahmat ulash/uzish shu yerda (Moliya'dan ko'chdi).
// └────────────────────────────────────────────────────────────────────┘

http.Response _json(Object body, [int status = 200]) => http.Response.bytes(
      utf8.encode(jsonEncode(body)),
      status,
      headers: {'content-type': 'application/json; charset=utf-8'},
    );

Map<String, dynamic> _settings({
  String storeId = '6',
  String appId = 'bookcafe_app',
  bool online = true,
  bool payme = true,
  bool click = false,
  bool uzum = false,
  bool? fiscal,
}) =>
    {
      'id': 'rest-a',
      'name': 'Book Cafe',
      'payment_methods': {
        'cash': true,
        'card_terminal': false,
        'card_online': online,
        'payme': payme,
        'click': click,
        'uzum': uzum,
        'ondex_wallet': true,
      },
      'online_payments_available': storeId.isNotEmpty,
      'multicard_store_id': storeId,
      'multicard_app_id': appId,
      'fiscal_ready': fiscal ?? storeId.isNotEmpty,
    };

Map<String, dynamic> _finance({bool connected = true, bool fiscal = true}) => {
      'connected': connected,
      'fiscal_ready': connected && fiscal,
      'fiscal_mxik': connected && fiscal ? '10204001001000000' : '',
      'fiscal_package_code': connected && fiscal ? '1500169' : '',
      'available': true,
      'store_id': connected ? '6' : '',
      'own_credentials': connected,
      'app_id': connected ? 'bookcafe_app' : '',
      'store_title': connected ? 'Book Cafe kassasi' : '',
      'account_masked': connected ? '••••6789' : '',
      'from': '2026-12-15',
      'to': '2026-12-15',
      'daily': <Object>[],
      'by_method': <Object>[],
      'recent': <Object>[],
    };

Future<void> _run(
  WidgetTester tester, {
  Size size = const Size(1600, 1400),
  required http.Response Function(http.Request request) respond,
  required Future<void> Function() body,
  VoidCallback? onOpenFinance,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  api.rid = 'rest-a';
  await http.runWithClient(
    () async {
      await tester.pumpWidget(MaterialApp(
        home: Scaffold(body: IntegrationsPage(onOpenFinance: onOpenFinance)),
      ));
      await tester.pumpAndSettle();
      await body();
      await tester.pumpWidget(const SizedBox());
    },
    () => MockClient((request) async => respond(request)),
  );
}

/// Standart server: Poster ulangan, Rahmat ulangan, faqat Payme yoqilgan.
http.Response Function(http.Request) _server({
  Map<String, dynamic>? settings,
  bool posterConnected = true,
  bool posterDisabled = false,
  List<http.Request>? log,
}) {
  var s = settings ?? _settings();
  return (r) {
    log?.add(r);
    final p = r.url.path;
    if (p == '/restaurants/rest-a/settings') {
      if (r.method == 'PATCH') {
        final patch = jsonDecode(r.body) as Map<String, dynamic>;
        s = {...s, ...patch};
      }
      return _json(s);
    }
    if (p == '/v2/kassa/poster') {
      if (posterDisabled) return _json({'error': 'topilmadi'}, 404);
      return _json({'available': true, 'connected': posterConnected});
    }
    if (p == '/restaurants/rest-a/finance') {
      return _json(_finance(
          connected: (s['multicard_store_id'] as String).isNotEmpty,
          fiscal: s['fiscal_ready'] == true));
    }
    return _json({'error': 'kutilmagan so\'rov $p'}, 404);
  };
}

Finder _tile(String id) => find.byKey(ValueKey('integration-$id'));

Finder _chipIn(String id, String label) =>
    find.descendant(of: _tile(id), matching: find.text(label));

void main() {
  for (final size in const [Size(1600, 1400), Size(1000, 1600), Size(700, 2000), Size(420, 2400)]) {
    testWidgets('kartalar ${size.width.toInt()}px kenglikda xatosiz', (tester) async {
      await _run(tester, size: size, respond: _server(), body: () async {
        expect(tester.takeException(), isNull);
        expect(find.text('Integratsiyalar'), findsOneWidget);
        for (final id in ['poster', 'rahmat', 'payme', 'click', 'uzum', 'octo']) {
          expect(_tile(id), findsOneWidget, reason: id);
        }
      });
    });
  }

  testWidgets('maketdagi ortiqcha bloklar yo\'q', (tester) async {
    await _run(tester, respond: _server(), body: () async {
      expect(find.text('Qo\'llanma'), findsNothing);
      expect(find.text('Yangi integratsiya'), findsNothing);
      expect(find.text('OnDex Ecosystem'), findsNothing);
    });
  });

  testWidgets('holat serverdan: ulangan / ulanmagan / tez orada', (tester) async {
    await _run(tester, respond: _server(), body: () async {
      expect(_chipIn('poster', 'Ulangan'), findsOneWidget);
      expect(_chipIn('rahmat', 'Ulangan'), findsOneWidget);
      expect(_chipIn('payme', 'Ulangan'), findsOneWidget);
      expect(_chipIn('click', 'Ulanmagan'), findsOneWidget);
      expect(_chipIn('uzum', 'Ulanmagan'), findsOneWidget);
      expect(_chipIn('octo', 'Tez orada'), findsOneWidget);
    });
  });

  testWidgets('Rahmat ulanmagan: Payme yoqilgan bo\'lsa ham "Ulangan" emas', (tester) async {
    await _run(
      tester,
      respond: _server(settings: _settings(storeId: '', appId: '', payme: true)),
      body: () async {
        expect(_chipIn('rahmat', 'Ulanmagan'), findsOneWidget);
        expect(_chipIn('payme', 'Ulanmagan'), findsOneWidget);
      },
    );
  });

  // ONDEXECOSY-703: kassa ulangan, lekin fiskal kodlar yo'q — onlayn to'lov
  // mijozga ko'rinmaydi, shuning uchun "Ulangan" deyish yolg'on bo'lardi.
  testWidgets('fiskal kodlarsiz: Rahmat va Payme "Sozlash kerak", tafsilotda ko\'rsatma', (tester) async {
    await _run(
      tester,
      respond: _server(settings: _settings(fiscal: false)),
      body: () async {
        expect(_chipIn('rahmat', 'Sozlash kerak'), findsOneWidget);
        expect(_chipIn('payme', 'Sozlash kerak'), findsOneWidget);
        expect(_chipIn('click', 'Ulanmagan'), findsOneWidget);

        await tester.tap(_tile('payme'));
        await tester.pumpAndSettle();
        expect(find.textContaining('fiskal chek kodlari yo\'q'), findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('open-rahmat-fiscal')));
        await tester.pumpAndSettle();

        final fiscal = find.byKey(const ValueKey('rahmat-fiscal'));
        expect(fiscal, findsOneWidget);
        expect(find.descendant(of: fiscal, matching: find.text('Sozlash kerak')), findsOneWidget);
        expect(find.byKey(const ValueKey('fiscal-recheck')), findsOneWidget);
      },
    );
  });

  testWidgets('fiskal tayyor: Rahmat tafsilotida standart kodlar', (tester) async {
    await _run(tester, respond: _server(), body: () async {
      await tester.tap(_tile('rahmat'));
      await tester.pumpAndSettle();
      final fiscal = find.byKey(const ValueKey('rahmat-fiscal'));
      expect(find.descendant(of: fiscal, matching: find.text('Ulangan')), findsOneWidget);
      expect(find.text('10204001001000000'), findsOneWidget);
      expect(find.byKey(const ValueKey('fiscal-recheck')), findsNothing);
    });
  });

  testWidgets('kassa integratsiyasi yoqilmagan (404): sahifa baribir ishlaydi', (tester) async {
    await _run(tester, respond: _server(posterDisabled: true), body: () async {
      expect(tester.takeException(), isNull);
      expect(_chipIn('poster', 'Ulanmagan'), findsOneWidget);
      expect(_chipIn('rahmat', 'Ulangan'), findsOneWidget);
    });
  });

  testWidgets('Octo bosilmaydi', (tester) async {
    await _run(tester, respond: _server(), body: () async {
      await tester.tap(_tile('octo'));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('integrations-back')), findsNothing);
    });
  });

  testWidgets('Click: yoqilganda butun payment_methods, faqat click o\'zgaradi', (tester) async {
    final log = <http.Request>[];
    await _run(tester, respond: _server(log: log), body: () async {
      await tester.tap(_tile('click'));
      await tester.pumpAndSettle();
      expect(find.text('Click orqali to\'lovni qabul qilish'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('pay-method-switch')));
      await tester.pumpAndSettle();

      final patch = log.where((r) => r.method == 'PATCH').single;
      expect(jsonDecode(patch.body), {
        'payment_methods': {
          'cash': true,
          'card_terminal': false,
          'card_online': true,
          'payme': true,
          'click': true,
          'uzum': false,
          'ondex_wallet': true,
        },
      });
      // Orqaga — kartada holat yangilangan.
      await tester.tap(find.byKey(const ValueKey('integrations-back')));
      await tester.pumpAndSettle();
      expect(_chipIn('click', 'Ulangan'), findsOneWidget);
    });
  });

  testWidgets('Rahmat ulanmagan: Uzum yoqib bo\'lmaydi, Rahmat\'ga o\'tish bor', (tester) async {
    await _run(
      tester,
      respond: _server(settings: _settings(storeId: '', appId: '', payme: false)),
      body: () async {
        await tester.tap(_tile('uzum'));
        await tester.pumpAndSettle();
        final sw = tester.widget<SwitchListTile>(find.byKey(const ValueKey('pay-method-switch')));
        expect(sw.onChanged, isNull);
        expect(find.textContaining('Avval Rahmat'), findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('open-rahmat')));
        await tester.pumpAndSettle();
        expect(find.text('Rahmat (Multicard)'), findsOneWidget);
        expect(find.byKey(const ValueKey('rahmat-connect')), findsOneWidget);
      },
    );
  });

  // Rahmat ulash Moliya'dan shu yerga ko'chdi: kalitlar yuboriladi, oyna
  // darhol yopilmaydi — avval pul qayerga tushishi ko'rsatiladi.
  testWidgets('Rahmat: kalitlar yuboriladi va rekvizitlar tasdiqlanadi', (tester) async {
    Map<String, dynamic>? sent;
    var s = _settings(storeId: '', appId: '', payme: false);
    final base = _server(settings: s);
    await _run(
      tester,
      respond: (r) {
        if (r.url.path.endsWith('/finance/connect')) {
          sent = jsonDecode(r.body) as Map<String, dynamic>;
          s = _settings();
          return _json({
            'store_id': '6',
            'store_title': 'Book Cafe kassasi',
            'merchant_name': 'Book Cafe MChJ',
            'account_masked': '••••6789',
            'fee_percent': '1.5',
          });
        }
        if (sent != null && r.url.path == '/restaurants/rest-a/settings') return _json(s);
        if (sent != null && r.url.path == '/restaurants/rest-a/finance') return _json(_finance());
        return base(r);
      },
      body: () async {
        await tester.tap(_tile('rahmat'));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('rahmat-connect')));
        await tester.pumpAndSettle();
        await tester.enterText(find.widgetWithText(TextField, 'application_id'), 'bookcafe_app');
        await tester.enterText(find.widgetWithText(TextField, 'secret'), 's3cr3t');
        await tester.enterText(find.widgetWithText(TextField, 'Kassa raqami (store_id)'), '6');
        await tester.tap(find.text('Tekshirib ulash'));
        await tester.pumpAndSettle();

        expect(sent, {'application_id': 'bookcafe_app', 'secret': 's3cr3t', 'store_id': '6'});
        expect(find.text('Ulandi'), findsOneWidget);
        expect(find.text('Book Cafe MChJ'), findsOneWidget);
        expect(find.text('1.5%'), findsOneWidget);

        await tester.tap(find.text('Yopish'));
        await tester.pumpAndSettle();
        // Tafsilot ulangan holatga o'tdi.
        expect(find.textContaining('Book Cafe kassasi'), findsOneWidget);
        expect(find.byKey(const ValueKey('rahmat-disconnect')), findsOneWidget);
      },
    );
  });

  testWidgets('Rahmat uzish: tasdiqsiz bajarilmaydi', (tester) async {
    var deleted = false;
    final base = _server();
    await _run(
      tester,
      respond: (r) {
        if (r.method == 'DELETE' && r.url.path.endsWith('/finance/connect')) {
          deleted = true;
          return _json({}, 204);
        }
        return base(r);
      },
      body: () async {
        await tester.tap(_tile('rahmat'));
        await tester.pumpAndSettle();
        expect(find.textContaining('••••6789'), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('rahmat-disconnect')));
        await tester.pumpAndSettle();
        expect(find.textContaining('onlayn to\'lovlar'), findsOneWidget);
        expect(deleted, isFalse);
        await tester.tap(find.text('Bekor qilish'));
        await tester.pumpAndSettle();
        expect(deleted, isFalse);

        await tester.tap(find.byKey(const ValueKey('rahmat-disconnect')));
        await tester.pumpAndSettle();
        await tester.tap(find.widgetWithText(FilledButton, 'Uzish'));
        await tester.pumpAndSettle();
        expect(deleted, isTrue);
      },
    );
  });

  testWidgets('Rahmat: "Tushumlarni ko\'rish" Moliya\'ga o\'tkazadi', (tester) async {
    var opened = 0;
    await _run(
      tester,
      respond: _server(),
      onOpenFinance: () => opened++,
      body: () async {
        await tester.tap(_tile('rahmat'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('Tushumlarni ko\'rish'));
        await tester.pumpAndSettle();
        expect(opened, 1);
      },
    );
  });
}
