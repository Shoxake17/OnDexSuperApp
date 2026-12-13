import 'dart:convert';
import 'dart:io';

import 'package:chust_courier/nav_simulator.dart';
import 'package:chust_courier/route_throttle.dart' show metersBetween;
import 'package:chust_courier/voice_navigation.dart';
import 'package:chust_courier/widgets/nav_banner.dart' show cueLabel;
import 'package:flutter_test/flutter_test.dart';
import 'package:google_maps_flutter/google_maps_flutter.dart' show LatLng;

// Sinov yurishi (ONDEXECOSY-664): virtual kuryer HAQIQIY marshrut bo'ylab
// yurganda qaysi ibora aytilishi qulflangan. Marshrut - prod buyurtma
// 131226-4113960 (restoran -> mijoz, 3.8 km, 6 burilish), OnDexMap javobi.
void main() {
  final fixture = jsonDecode(File('test/fixtures/route_bektemir.json').readAsStringSync()) as Map<String, dynamic>;
  final path = [
    for (final c in fixture['coordinates'] as List) LatLng((c[1] as num).toDouble(), (c[0] as num).toDouble()),
  ];

  // Serverdagi `voice.ManeuverFromOSRM` bilan bir xil (shu marshrutdagi turlar).
  String? maneuver(String type, String modifier) => switch (type) {
        'turn' || 'end of road' => switch (modifier) {
            'right' => 'right',
            'left' => 'left',
            _ => null,
          },
        _ => null, // depart, arrive - aytilmaydi
      };
  final steps = <NavStep>[
    for (final s in fixture['steps'] as List)
      if (maneuver(s['type'] as String, s['modifier'] as String) case final m?)
        NavStep(m, LatLng((s['lat'] as num).toDouble(), (s['lng'] as num).toDouble()), name: (s['name'] ?? '') as String),
  ];

  test('virtual kuryer chiziq bo\'ylab tezlik x vaqt qadar yuradi va oxirida to\'xtaydi', () {
    final sim = NavSimulator(path);
    expect(sim.totalMeters, closeTo((fixture['distance_m'] as num).toDouble(), 60));
    expect(sim.position, path.first);
    sim.advance(const Duration(seconds: 10));
    expect(sim.traveledMeters, closeTo(111.1, 0.5));
    expect(metersBetween(path.first, sim.position), lessThanOrEqualTo(112));
    sim.speedMs *= 4;
    for (var i = 0; i < 200; i++) {
      sim.advance(const Duration(seconds: 1));
    }
    expect(sim.finished, isTrue);
    expect(sim.position, path.last);
  });

  test('qisqa yoki bo\'sh chiziq yiqitmaydi', () {
    final one = NavSimulator([path.first]);
    expect(one.finished, isTrue);
    expect(one.advance(const Duration(seconds: 5)), path.first);
  });

  test('haqiqiy marshrut: har burilish masofa + yo\'nalish bilan aytiladi, oxirida "yetib keldingiz"', () {
    expect(steps.map((s) => s.maneuver), ['right', 'right', 'left', 'right', 'left', 'right']);
    final nav = VoiceNavigator()..setRoute(steps: steps, destination: path.last, target: NavTarget.customer);
    final sim = NavSimulator(path);
    final start = DateTime(2026, 12, 13, 15);
    final cues = <List<String>>[];
    for (var t = 0; t < 600 && !sim.finished; t++) {
      final pos = sim.advance(const Duration(seconds: 1));
      final cue = nav.update(pos, start.add(Duration(seconds: t)));
      if (cue != null) cues.add(cue.assetKeys);
    }
    final said = cues.map((c) => c.join('+')).toList();

    // Burilish iborasida DOIM yo'nalish bor (yo'nalishsiz "200 metrdan keyin"
    // yolg'iz aytilmaydi); masofa bo'lagi bo'lsa - birinchi.
    for (final c in cues.where((c) => c.first != kArrivedCustomerKey)) {
      expect(c.where((k) => k.startsWith('man_')), isNotEmpty, reason: said.join('\n'));
      expect(c.skip(1).every((k) => k.startsWith('man_')), isTrue, reason: said.join('\n'));
    }
    // Har burilish oldidan "Hozir ..." aytiladi: o'ng, o'ng, chap, o'ng, chap,
    // o'ng (yaqin ikkinchisi birinchisiga qo'shilishi mumkin).
    expect(said.where((s) => s.startsWith('dist_now+')).map((s) => s.split('+')[1]).toList(),
        ['man_right', 'man_right', 'man_left', 'man_right', 'man_left', 'man_right'],
        reason: said.join('\n'));
    expect(said.where((s) => s.contains('man_left')), isNotEmpty);
    expect(said.last, kArrivedCustomerKey, reason: said.join('\n'));
  });

  test('panel matni: ibora bo\'laklari o\'qiladigan matnga', () {
    expect(cueLabel(const NavCue(['dist_m200', 'man_right'])), '200 m dan keyin o\'ngga buriling');
    expect(cueLabel(const NavCue(['dist_now', 'man_left'])), 'Hozir chapga buriling');
    expect(cueLabel(const NavCue([kArrivedCustomerKey])), 'Mijozga yetib keldingiz');
  });

  // ONDEXECOSY-665: panelda "110 m chapga", ovozda "200 metrdan keyin
  // o'ngga" bo'lmasligi - har tezlikda, yarim soniyalik qadam bilan.
  for (final speed in [1, 2, 4]) {
    test('x$speed: ibora aytilgan paytda panel bilan bir xil burilish va mos masofa', () {
      final nav = VoiceNavigator()..setRoute(steps: steps, destination: path.last, target: NavTarget.customer);
      final sim = NavSimulator(path);
      final t0 = DateTime(2026, 12, 13);
      const ranges = {'dist_km1': (750.0, 1200.0), 'dist_m500': (375.0, 600.0), 'dist_m200': (150.0, 260.0)};
      final turnsSaid = <String>[];
      var arrived = false;
      for (var i = 0; i < 4000 && !arrived; i++) {
        final pos = sim.advance(Duration(milliseconds: 500 * speed));
        final cue = nav.update(pos, t0.add(Duration(milliseconds: 500 * i)));
        if (cue == null) continue;
        if (cue.assetKeys.first == kArrivedCustomerKey) {
          arrived = true;
          continue;
        }
        final up = nav.upcoming!;
        expect(metersBetween(up.step.point, cue.stepPoint!), lessThan(1));
        final man = cue.assetKeys.firstWhere((k) => k.startsWith('man_'));
        expect(man, 'man_${up.step.maneuver}', reason: 'ovoz va panel boshqa burilish');
        final range = ranges[cue.assetKeys.first];
        if (range != null) {
          expect(up.meters, inInclusiveRange(range.$1, range.$2), reason: '${cue.assetKeys} ${up.meters.round()} m');
        }
        if (cue.assetKeys.first == 'dist_now') turnsSaid.addAll(cue.assetKeys.skip(1));
      }
      expect(arrived, isTrue);
      // Oltita burilishning har biri "Hozir ..." da (yolg'iz yoki qo'shib) aytiladi.
      expect(turnsSaid.where((k) => k == 'man_left').length, 2, reason: '$turnsSaid');
      expect(turnsSaid.where((k) => k == 'man_right').length, greaterThanOrEqualTo(4), reason: '$turnsSaid');
    });
  }
}