import 'dart:convert';

import 'package:chust_restaurant/api.dart';
import 'package:chust_restaurant/pages/menu_page.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';

// "3D model yaratish" faqat server 3D xizmati yoqilgan deb aytsa ko'rinadi
// (ONDEXECOSY-545). 2026-12-01: prod'da Tripo kaliti yo'q edi, tugma esa
// ko'rinardi — restoran bosib faqat xato olardi.

http.Response _json(Object body) => http.Response.bytes(utf8.encode(jsonEncode(body)), 200,
    headers: {'content-type': 'application/json; charset=utf-8'});

final _product = {
  'id': 'p1',
  'name': 'Osh',
  'price_tiyin': 3000000,
  'available': true,
  'category': 'Taomlar',
  'image_url': 'https://cdn.ondex.uz/osh.jpg',
};

Future<void> _openMenu(WidgetTester tester, {required bool model3d}) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  api.rid = 'rest-a';
  await http.runWithClient(
    () async {
      await tester.pumpWidget(const MaterialApp(home: Scaffold(body: MenuPage())));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.pump(const Duration(milliseconds: 300));
      await tester.tap(find.byTooltip('Ko\'proq').first);
      await tester.pump(const Duration(milliseconds: 500));
    },
    () => MockClient((r) async {
      switch (r.url.path) {
        case '/config/features':
          return _json({'model3d': model3d});
        case '/restaurants/rest-a/products':
          return _json([_product]);
        case '/restaurants/rest-a/orders':
          return _json([]);
        case '/categories':
          return _json(['Taomlar']);
      }
      return http.Response('{}', 404);
    }),
  );
}

void main() {
  testWidgets('3D xizmati o\'chiq — menyuda "3D model yaratish" yo\'q', (tester) async {
    await _openMenu(tester, model3d: false);
    expect(find.text('3D model yaratish'), findsNothing);
    expect(find.text('O\'chirish'), findsOneWidget); // menyu haqiqatan ochilgan
  });

  testWidgets('3D xizmati yoqiq — "3D model yaratish" bor', (tester) async {
    await _openMenu(tester, model3d: true);
    expect(find.text('3D model yaratish'), findsOneWidget);
  });
}
