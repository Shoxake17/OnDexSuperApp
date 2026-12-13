import 'dart:io';

import 'dart:typed_data';

import 'package:chust_courier/voice_navigation.dart';
import 'package:chust_courier/widgets/nav_banner.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:google_maps_flutter/google_maps_flutter.dart' show LatLng;

void main() {
  const start = LatLng(41.0, 71.23);
  // Shimolga `m` metr.
  LatLng north(double m) => LatLng(start.latitude + m / 111320, start.longitude);
  final t0 = DateTime(2026, 9, 15, 12);
  DateTime at(int s) => t0.add(Duration(seconds: s));

  final turn = north(1500);
  final dest = north(2500);

  VoiceNavigator nav({NavTarget target = NavTarget.restaurant}) => VoiceNavigator()
    ..setRoute(steps: [NavStep('right', turn)], destination: dest, target: target);

  test('yaqinlashgan sari 1 km, 500 m, 200 m va "hozir" — masofa + manevr bo\'laklari, har biri bir marta', () {
    final n = nav();
    expect(n.update(north(100), at(0)), isNull); // 1400 m
    expect(n.update(north(400), at(10))?.assetKeys, ['dist_km1', 'man_right']); // 1100 m
    expect(n.update(north(500), at(20)), isNull); // hali 1 km bosqichi
    expect(n.update(north(950), at(30))?.assetKeys, ['dist_m500', 'man_right']);
    expect(n.update(north(1250), at(40))?.assetKeys, ['dist_m200', 'man_right']);
    expect(n.update(north(1450), at(50))?.assetKeys, ['dist_now', 'man_right']);
    expect(n.update(north(1480), at(55)), isNull); // bajarildi
  });

  test('yaqindan boshlangan yo\'lda eng yaqin bosqich, uzoqlari aytilmaydi', () {
    final n = nav();
    expect(n.update(north(1300), at(0))?.assetKeys, ['dist_m200', 'man_right']);
    expect(n.update(north(1310), at(10)), isNull);
  });

  test('iboralar orasi kamida 4 soniya — keyinroq aytiladi, yo\'qolmaydi', () {
    final n = VoiceNavigator()
      ..setRoute(
        steps: [NavStep('left', north(200)), NavStep('right', north(260))],
        destination: dest,
        target: NavTarget.customer,
      );
    expect(n.update(north(160), at(0))?.assetKeys, ['dist_now', 'man_left']);
    // Chap burilish bajarildi; o'ng burilishgacha 80 m ("200 m" bosqichi),
    // lekin oldingi iboradan 4 s o'tmagan — aytilmaydi.
    expect(n.update(north(180), at(1)), isNull);
    // 4 s o'tdi, burilishgacha 55 m — eng yaqin bosqich ("hozir") aytiladi.
    expect(n.update(north(205), at(4))?.assetKeys, ['dist_now', 'man_right']);
  });

  test('marshrut yangilansa o\'sha burilish qayta aytilmaydi', () {
    final n = nav();
    expect(n.update(north(400), at(0))?.assetKeys, ['dist_km1', 'man_right']);
    n.setRoute(steps: [NavStep('right', north(1505))], destination: dest, target: NavTarget.restaurant);
    expect(n.update(north(420), at(10)), isNull);
    expect(n.update(north(950), at(20))?.assetKeys, ['dist_m500', 'man_right']);
  });

  test('yetib kelish — bir marta; restoran bo\'lsa restoran nomi uchun belgi', () {
    final n = nav();
    final cue = n.update(north(2480), at(0));
    expect(cue?.assetKeys, [kArrivedRestaurantKey]);
    expect(cue?.arrivedAtRestaurant, isTrue);
    expect(n.update(north(2490), at(10)), isNull);

    // Taom olindi — yangi manzil: yetib kelish yana ishlaydi.
    n.setRoute(steps: const [], destination: north(4000), target: NavTarget.customer);
    final c2 = n.update(north(3990), at(20));
    expect(c2?.assetKeys, [kArrivedCustomerKey]);
    expect(c2?.arrivedAtRestaurant, isFalse);
  });

  test('noma\'lum manevr e\'tiborsiz; marshrut yo\'q — hech narsa', () {
    final n = VoiceNavigator()
      ..setRoute(steps: [NavStep('ferry', north(300))], destination: dest, target: NavTarget.customer);
    expect(n.update(north(250), at(0)), isNull);
    expect(VoiceNavigator().update(north(0), at(0)), isNull);
  });

  test('har bir bo\'lak uchun ovoz fayli ilovaga joylangan', () {
    expect(allVoiceAssetKeys().length, kNavBuckets.length + kNavManeuvers.length + 2);
    final missing = [
      for (final k in allVoiceAssetKeys())
        if (!File('assets/voice/$k.wav').existsSync()) k,
    ];
    expect(missing, isEmpty, reason: 'go run ./cmd/voicegen -delay 25s bilan yasang');
  });

  group('joinWav — masofa + manevr bitta faylda', () {
    Uint8List wav(String key) => File('assets/voice/$key.wav').readAsBytesSync();
    int dataLen(Uint8List b) => ByteData.sublistView(b).getUint32(40, Endian.little);

    test('haqiqiy bo\'laklar: bitta RIFF, PCM uzunligi yig\'indiga teng', () {
      final a = wav('dist_m200'), b = wav('man_right');
      final j = joinWav([a, b])!;
      expect(String.fromCharCodes(j, 0, 4), 'RIFF');
      expect(String.fromCharCodes(j, 36, 40), 'data');
      expect(dataLen(j), dataLen(a) + dataLen(b));
      expect(j.length, 44 + dataLen(a) + dataLen(b));
      expect(ByteData.sublistView(j).getUint32(4, Endian.little), j.length - 8);
      // Ikkinchi bo'lakning PCM'i oxirida aynan turadi.
      expect(j.sublist(j.length - 10), b.sublist(b.length - 10));
    });

    test('format farq qilsa yoki buzuq bo\'lsa — null (ketma-ket zaxira)', () {
      final a = wav('dist_now');
      final other = Uint8List.fromList(wav('man_left'));
      ByteData.sublistView(other).setUint32(24, 16000, Endian.little); // boshqa chastota
      expect(joinWav([a, other]), isNull);
      expect(joinWav([a, Uint8List.fromList([1, 2, 3])]), isNull);
      expect(joinWav([]), isNull);
    });

    test('barcha masofa x manevr juftliklari qo\'shiladi', () {
      for (final b in kNavBuckets) {
        for (final m in kNavManeuvers) {
          expect(joinWav([wav(distanceAssetKey(b)), wav(maneuverAssetKey(m))]), isNotNull, reason: '$b+$m');
        }
      }
    });
  });

  test('upcoming: keyingi manevr va masofa; bajarilgach keyingisi, oxirida null', () {
    final n = VoiceNavigator()
      ..setRoute(
        steps: [NavStep('right', north(300), name: 'Navoiy'), NavStep('roundabout', north(800), exit: 2)],
        destination: north(1200),
        target: NavTarget.customer,
      );
    n.update(north(0), at(0));
    expect(n.upcoming?.step.name, 'Navoiy');
    expect(n.upcoming!.meters, closeTo(300, 2));
    n.update(north(295), at(10)); // bajarildi
    n.update(north(400), at(20));
    expect(n.upcoming?.step.maneuver, 'roundabout');
    expect(n.upcoming!.step.exit, 2);
    n.update(north(1190), at(60)); // yetib keldi
    expect(n.upcoming, isNull);
  });

  test('masofa navigator uslubida', () {
    expect(formatNavDistance(1234), '1,2 km');
    expect(formatNavDistance(347), '350 m');
    expect(formatNavDistance(23), '25 m');
    expect(formatNavDistance(997), '1,0 km');
  });

  testWidgets('panel: strelka, masofa, ibora, chiqish va ko\'cha', (tester) async {
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: NavBanner(upcoming: NavUpcoming(NavStep('roundabout', start, name: 'Bobur', exit: 2), 180)),
      ),
    ));
    expect(find.text('180 m'), findsOneWidget);
    expect(find.text('Aylanma yo\'lga kiring'), findsOneWidget);
    expect(find.text('2-chiqish · Bobur'), findsOneWidget);
    expect(find.byIcon(Icons.roundabout_right), findsOneWidget);
  });
}