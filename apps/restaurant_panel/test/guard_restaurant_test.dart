import 'package:chust_restaurant/api.dart';
import 'package:chust_restaurant/merchant_route.dart';
import 'package:chust_restaurant/merchant_session.dart';
import 'package:chust_restaurant/theme.dart';
import 'package:chust_restaurant/widgets/charts.dart';
import 'package:chust_restaurant/widgets/service_switcher.dart';
import 'package:chust_restaurant/widgets/sidebar.dart';
import 'dart:convert';

import 'package:chust_restaurant/shop/store_shell.dart';
import 'package:flutter/material.dart';
import 'package:http/http.dart' as http;
import 'package:http/testing.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:flutter_test/flutter_test.dart';

// ┌─ QO'RIQCHI TESTLAR: RESTORAN TOMONI (ONDEXECOSY-498) ─────────────────┐
// Do'kon (POS) kodi `lib/shop/` da alohida, lekin restoran bilan 6 ta
// umumiy faylni ishlatadi: api.dart, printing/*, theme.dart,
// widgets/charts.dart, login_screen/main (kirish yo'nalishi),
// widgets/service_switcher.dart. Do'kon uchun shu fayllardan biri
// o'zgartirilsa va RESTORAN xatti-harakati buzilsa — shu testlar qizil.
//
// Chek printeri: `receipt_test.dart` (oshxona/mijoz cheki, 58/80 mm PDF,
// avto-chop) — o'sha fayl ham qo'riqchi.
// └──────────────────────────────────────────────────────────────────────┘

const _rest = MerchantBusiness(
    id: 'b-rest', type: 'restaurant', name: 'Chust Osh', legacyId: 'r1');
const _store = MerchantBusiness(
    id: 'b-store',
    type: 'store',
    name: 'Book Market',
    legacyId: 's1',
    category: 'store');

Future<void> _pumpSidebar(WidgetTester tester,
    {required VoidCallback onLogout, int selected = 0}) async {
  tester.view.physicalSize = const Size(1200, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(MaterialApp(
    home: Scaffold(
      body: Row(children: [
        Sidebar(
          selectedIndex: selected,
          onSelect: (_) {},
          restaurantName: 'Chust Osh',
          restaurantAddress: 'Chust, Navoiy 5',
          restaurantLogoUrl: '',
          newOrdersCount: 3,
          notificationsCount: 2,
          supportCount: 1,
          onLogout: onLogout,
        ),
        const Expanded(child: SizedBox()),
      ]),
    ),
  ));
  await tester.pumpAndSettle();
}

void main() {
  group('kirish yo\'nalishi (main.dart + login_screen.dart)', () {
    test('restoran egasi -> restoran paneli', () {
      expect(merchantHomeFor({'role': 'restaurant', 'entity_id': 'r1'}),
          MerchantHome.restaurant);
    });
    test('restoran, lekin entity_id yo\'q -> kiritilmaydi', () {
      expect(merchantHomeFor({'role': 'restaurant'}), MerchantHome.none);
      expect(merchantHomeFor({'role': 'restaurant', 'entity_id': ''}),
          MerchantHome.none);
    });
    test('do\'kon -> do\'kon paneli', () {
      expect(merchantHomeFor({'role': 'store', 'entity_id': 's1'}),
          MerchantHome.store);
    });
    test('boshqa rollar -> kiritilmaydi', () {
      for (final r in ['', 'customer', 'courier', 'waiter', 'admin']) {
        expect(
            merchantHomeFor({'role': r, 'entity_id': 'x'}), MerchantHome.none,
            reason: r);
      }
    });
  });

  group('restoran sidebar', () {
    testWidgets('13 ta bo\'lim aynan shu tartibda', (tester) async {
      await _pumpSidebar(tester, onLogout: () {});
      const labels = [
        'Bosh sahifa',
        'Buyurtmalar',
        'Menyu',
        'Aksiyalar',
        'Stollar (QR)',
        'Bronlar',
        'Statistika',
        'Moliya',
        'Restoran sozlamalari',
        'Xodimlar',
        'Bildirishnomalar',
        'Yordam markazi',
        'Chat markazi',
      ];
      double lastY = -1;
      for (final l in labels) {
        expect(find.text(l), findsOneWidget, reason: l);
        final y = tester.getTopLeft(find.text(l)).dy;
        expect(y, greaterThan(lastY), reason: 'tartib: $l');
        lastY = y;
      }
      expect(find.text('Restoran paneli'), findsOneWidget);
      expect(find.text('Chust Osh'), findsOneWidget);
    });

    testWidgets('rozetkalar: buyurtmalar, bildirishnomalar, chat',
        (tester) async {
      await _pumpSidebar(tester, onLogout: () {});
      expect(find.text('3'), findsOneWidget);
      expect(find.text('2'), findsOneWidget);
      expect(find.text('1'), findsOneWidget);
    });

    testWidgets(
        'profil kartasi menyusi: faqat MAVJUD bizneslar, faoli belgili, Chiqish ishlaydi',
        (tester) async {
      // Bitta biznesli restoran egasi: menyuda faqat restoran va Chiqish
      // (ulanmagan do'kon KO'RSATILMAYDI — ONDEXECOSY-507).
      MerchantSession.instance.setForTest(const [_rest]);
      addTearDown(() => MerchantSession.instance.setForTest(const []));
      var loggedOut = 0;
      await _pumpSidebar(tester, onLogout: () => loggedOut++);
      await tester.tap(find.byKey(const ValueKey('account-menu')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('business-b-rest')), findsOneWidget);
      expect(find.byKey(const ValueKey('business-b-store')), findsNothing);
      expect(find.byIcon(Icons.lock_outline_rounded), findsNothing);
      expect(find.text('Ulanmagan'), findsNothing);
      expect(find.byIcon(Icons.check_rounded), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('menu-logout')));
      await tester.pumpAndSettle();
      expect(loggedOut, 1);
    });

    testWidgets('ikki biznesli egasi: ikkalasi ham menyuda', (tester) async {
      MerchantSession.instance.setForTest(const [_rest, _store]);
      addTearDown(() => MerchantSession.instance.setForTest(const []));
      await _pumpSidebar(tester, onLogout: () {});
      await tester.tap(find.byKey(const ValueKey('account-menu')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('business-b-rest')), findsOneWidget);
      expect(find.byKey(const ValueKey('business-b-store')), findsOneWidget);
      expect(find.text('Book Market'), findsOneWidget);
      expect(find.byIcon(Icons.check_rounded), findsOneWidget); // faqat faoli
    });
  });

  group('xizmat menyusi (service_switcher.dart)', () {
    test('qiymatlar: bizneslar + chiqish; bizneslar bo\'lmasa faqat chiqish',
        () {
      final items = merchantMenuItems(
              businesses: const [_rest, _store], activeKey: 'b-rest')
          .whereType<PopupMenuItem<String>>();
      expect(
          items.map((i) => i.value), ['biz:b-rest', 'biz:b-store', 'logout']);
      final none = merchantMenuItems(businesses: const [], activeKey: '')
          .whereType<PopupMenuItem<String>>();
      expect(none.map((i) => i.value), ['logout']);
    });

    testWidgets(
        'boshqa biznesga o\'tadi, faolini qayta tanlash hech narsa qilmaydi',
        (tester) async {
      MerchantSession.instance.setForTest(const [_rest, _store]);
      addTearDown(() => MerchantSession.instance.setForTest(const []));
      late BuildContext ctx;
      await tester
          .pumpWidget(MaterialApp(home: Scaffold(body: Builder(builder: (c) {
        ctx = c;
        return const SizedBox();
      }))));
      final switched = <String>[];
      var out = 0;
      void run(String v) => handleMerchantMenu(ctx, v,
          onLogout: () => out++, onSwitch: (k) async => switched.add(k));
      run('biz:b-rest');
      run('biz:b-store');
      run('boshqa');
      run('logout');
      expect(switched, ['b-store']);
      expect(out, 1);
    });
  });

  group('bizneslar katalogi (merchant_session.dart)', () {
    test('faqat faol, egasi, panelga ruxsatli restoran/do\'kon', () {
      Map<String, dynamic> b(String id, String type,
              {String status = 'active',
              bool owner = true,
              List<String> apps = const ['panel', 'pro', 'go'],
              String legacy = 'x'}) =>
          {
            'id': id,
            'type': type,
            'name': id,
            'status': status,
            'is_owner': owner,
            'apps': apps,
            'legacy_entity_id': legacy,
            'category': type == 'store' ? 'pharmacy' : ''
          };
      final list = parseMerchantBusinesses({
        'businesses': [
          b('r', 'restaurant'),
          b('s', 'store'),
          b('closed', 'store', status: 'closed'),
          b('staff', 'restaurant', owner: false, apps: ['panel']),
          b('noPanel', 'restaurant', apps: ['pro']),
          b('club', 'club'),
          b('nolegacy', 'store', legacy: ''),
        ],
      });
      expect(list.map((x) => x.id), ['r', 's']);
      expect(list[1].kindLabel, 'Dorixona');
      expect(list[1].isStore, isTrue);
    });

    test('katalogsiz eski akkaunt: o\'z roli bo\'yicha bitta biznes', () {
      final r = legacyBusinessOf(
          {'role': 'restaurant', 'entity_id': 'r1', 'name': 'Osh'});
      expect(r!.type, 'restaurant');
      expect(r.id, '');
      expect(r.key, 'legacy-restaurant');
      final s = legacyBusinessOf(
          {'role': 'store', 'entity_id': 's1', 'store_category': 'qurt'});
      expect(s!.kindLabel, 'Qurt do\'koni');
      expect(legacyBusinessOf({'role': 'courier', 'entity_id': 'c1'}), isNull);
      expect(legacyBusinessOf({'role': 'restaurant'}), isNull);
    });
  });
  group('biznes sessiyasi: tanlash va sarlavha', () {
    Map<String, dynamic> biz(String id, String type, String legacy) => {
          'id': id, 'type': type, 'name': id, 'status': 'active', 'is_owner': true,
          'apps': ['panel', 'pro', 'go'], 'legacy_entity_id': legacy, 'category': type == 'store' ? 'store' : '',
        };
    Future<RestaurantApi> run(Map<String, Object> prefs, Map<String, dynamic> user,
        {bool catalogDown = false}) async {
      SharedPreferences.setMockInitialValues(prefs);
      final client = RestaurantApi();
      await http.runWithClient(() async {
        await MerchantSession.instance.start(client, user);
      }, () => MockClient((r) async {
            if (catalogDown) return http.Response('{"error":"x"}', 503);
            return http.Response(
                jsonEncode({
                  'businesses': [biz('b-rest', 'restaurant', 'r1'), biz('b-store', 'store', 's1')]
                }),
                200,
                headers: {'content-type': 'application/json'});
          }));
      return client;
    }

    final owner = {'role': 'restaurant', 'entity_id': 'r1', 'name': 'Chust Osh', 'phone': '+998901112233'};

    test('birinchi kirish: akkauntning o\'z biznesi faol, restoran ID o\'rnatiladi', () async {
      final c = await run({}, owner);
      expect(MerchantSession.instance.businesses.length, 2);
      expect(MerchantSession.instance.active!.id, 'b-rest');
      expect(c.businessId, 'b-rest');
      expect(c.rid, 'r1');
    });

    test('oxirgi tanlangan biznes eslab qolinadi', () async {
      final c = await run({'merchant_active_business': 'b-store'}, owner);
      expect(MerchantSession.instance.active!.id, 'b-store');
      expect(c.businessId, 'b-store');
      expect(MerchantSession.instance.home(), isA<StoreShell>());
    });

    test('katalog javob bermasa: eski yo\'l, sarlavhasiz', () async {
      final c = await run({}, owner, catalogDown: true);
      expect(MerchantSession.instance.businesses.single.key, 'legacy-restaurant');
      expect(c.businessId, isNull);
      expect(c.rid, 'r1');
    });

    test('biznesi yo\'q akkaunt kiritilmaydi', () async {
      SharedPreferences.setMockInitialValues({});
      final client = RestaurantApi();
      late bool ok;
      await http.runWithClient(() async {
        ok = await MerchantSession.instance.start(client, {'role': 'customer'});
      }, () => MockClient((r) async => http.Response('{"businesses":[]}', 200)));
      expect(ok, isFalse);
    });
  });
  group('umumiy yadro', () {
    test(
        'rasm manzili: to\'liq URL o\'zgarmaydi, nisbiy yo\'lga server qo\'shiladi',
        () {
      expect(fullImageUrl('https://cdn.ondex.uz/logos/a.webp'),
          'https://cdn.ondex.uz/logos/a.webp');
      expect(fullImageUrl('/uploads/a.jpg'), '$apiBaseUrl/uploads/a.jpg');
      expect(fullImageUrl(''), '');
      expect(fullImageUrl(null), '');
    });

    test('pul formati', () {
      expect(formatSum(4500000 ~/ 100), isNotEmpty);
    });

    test('restoran brend ranglari (OnDex Merchant, binafsha emas)', () {
      expect(OnDexColors.primary, const Color(0xFFF2650F));
      expect(OnDexColors.sidebarBg, const Color(0xFF1B140F));
      expect(OnDexColors.sidebarBgActive, const Color(0xFF2A2018));
      expect(OnDexColors.pageBg, const Color(0xFFF7F1E7));
      expect(OnDexColors.danger, const Color(0xFFE5484D));
    });
  });

  group('statistika grafigi (charts.dart)', () {
    Future<void> pump(WidgetTester t, List<ChartPoint> pts) =>
        t.pumpWidget(MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 600,
              height: 300,
              child: OnDexLineChart(
                points: pts,
                color: OnDexColors.primary,
                axisLabel: (v) => v.toStringAsFixed(0),
                emptyText: 'Ma\'lumot yo\'q',
                integerAxis: true,
              ),
            ),
          ),
        ));

    testWidgets('hammasi nol -> bo\'sh matn', (t) async {
      await pump(t, [
        for (var i = 0; i < 7; i++)
          ChartPoint(
              axisLabel: 'D$i',
              value: 0,
              tooltipTitle: 'D$i',
              tooltipValue: '0')
      ]);
      expect(find.text('Ma\'lumot yo\'q'), findsOneWidget);
    });

    testWidgets('qiymat bor -> chiziladi, xato yo\'q', (t) async {
      await pump(t, [
        for (var i = 0; i < 7; i++)
          ChartPoint(
              axisLabel: 'D$i',
              value: i * 3.0,
              tooltipTitle: 'D$i',
              tooltipValue: '$i')
      ]);
      expect(find.text('Ma\'lumot yo\'q'), findsNothing);
      expect(find.byType(CustomPaint), findsWidgets);
      expect(t.takeException(), isNull);
    });
  });
}
