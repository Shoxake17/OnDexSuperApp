import 'dart:convert';

import 'package:chust_restaurant/api.dart';
import 'package:chust_restaurant/pages/integrations/poster_integration.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

// ONDEXECOSY-704: "Naqd chekni kassir yopadi" — holat serverdan o'qiladi,
// bosilganda faqat `enabled` yuboriladi va holat qayta o'qiladi.
void main() {
  testWidgets('naqd chekni kassir yopadi: yoqish va holat', (tester) async {
    tester.view.physicalSize = const Size(1000, 3000);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    api.rid = 'rest-a';

    var cashByCashier = false;
    final puts = <Map<String, dynamic>>[];
    http.Response respond(http.Request r) {
      final p = r.url.path;
      if (p == '/v2/kassa/poster' && r.method == 'GET') {
        return http.Response(
          jsonEncode({
            'available': true,
            'connected': true,
            'orders_enabled': false,
            'connection': {
              'spot_id': '1',
              'spot_name': 'Chust',
              'menu_master': 'poster',
              'accept_in': 'poster',
              'cash_by_cashier': cashByCashier,
            },
          }),
          200,
          headers: {'content-type': 'application/json'},
        );
      }
      if (p == '/v2/kassa/poster/cash-by-cashier' && r.method == 'PUT') {
        final body = jsonDecode(r.body) as Map<String, dynamic>;
        puts.add(body);
        cashByCashier = body['enabled'] == true;
        return http.Response('', 204);
      }
      return http.Response(jsonEncode({'error': 'kutilmagan so\'rov $p'}), 404,
          headers: {'content-type': 'application/json'});
    }

    await http.runWithClient(
      () async {
        await tester.pumpWidget(const MaterialApp(
          home: Scaffold(body: SingleChildScrollView(child: PosterIntegration())),
        ));
        await tester.pumpAndSettle();
        expect(tester.takeException(), isNull);

        final sw = find.byKey(const Key('poster-cash-by-cashier'));
        expect(sw, findsOneWidget);
        expect(tester.widget<SwitchListTile>(sw).value, isFalse);

        await tester.ensureVisible(sw);
        await tester.tap(sw);
        await tester.pumpAndSettle();

        expect(puts, [
          {'enabled': true},
        ]);
        expect(tester.widget<SwitchListTile>(sw).value, isTrue);
        await tester.pumpWidget(const SizedBox());
      },
      () => MockClient((request) async => respond(request)),
    );
  });
}
