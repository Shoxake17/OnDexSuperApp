import 'package:flutter/material.dart';

import '../theme.dart';
import '../voice_navigation.dart';

/// Navigatordagi kabi "keyingi burilish" paneli: strelka, ungacha masofa,
/// nima qilish kerakligi va (bo'lsa) ko'cha nomi / aylanma chiqishi.
/// Ovoz o'chirilgan bo'lsa ham ko'rinadi.
class NavBanner extends StatelessWidget {
  const NavBanner({super.key, required this.upcoming});

  final NavUpcoming upcoming;

  @override
  Widget build(BuildContext context) {
    final step = upcoming.step;
    final detail = [
      if (step.exit > 0) '${step.exit}-chiqish',
      if (step.name.isNotEmpty) step.name,
    ].join(' · ');
    return Material(
      color: kInk,
      elevation: 6,
      borderRadius: BorderRadius.circular(14),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        child: Row(
          children: [
            Icon(maneuverIcon(step.maneuver), color: kSurface, size: 40),
            const SizedBox(width: 12),
            Text(
              formatNavDistance(upcoming.meters),
              style: const TextStyle(color: kSurface, fontSize: 24, fontWeight: FontWeight.w800),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    maneuverLabel(step.maneuver),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: const TextStyle(color: kSurface, fontSize: 16, fontWeight: FontWeight.w700),
                  ),
                  if (detail.isNotEmpty)
                    Text(
                      detail,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(color: kInkFaint, fontSize: 13),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Masofa navigator uslubida: 1 km dan kichik — 10 m ga yaxlitlangan metr
/// (50 m dan kichik — 5 m), undan katta — bitta kasr bilan km.
String formatNavDistance(double meters) {
  final step = meters < 50 ? 5 : 10;
  final m = (meters / step).round() * step;
  if (m >= 1000) {
    return '${(meters / 1000).toStringAsFixed(1).replaceAll('.', ',')} km';
  }
  return '${m < 0 ? 0 : m} m';
}

String maneuverLabel(String m) => switch (m) {
      'right' => 'O\'ngga buriling',
      'left' => 'Chapga buriling',
      'slight_right' => 'Biroz o\'ngga',
      'slight_left' => 'Biroz chapga',
      'sharp_right' => 'Keskin o\'ngga',
      'sharp_left' => 'Keskin chapga',
      'uturn' => 'Ortga qayriling',
      'roundabout' => 'Aylanma yo\'lga kiring',
      'keep_right' => 'O\'ng tomonda qoling',
      'keep_left' => 'Chap tomonda qoling',
      _ => 'To\'g\'riga',
    };

/// Ibora bo'laklari - o'qiladigan matn (sinov yurishi paneli, ONDEXECOSY-664).
String cueLabel(NavCue cue) => cue.assetKeys
    .map((k) => switch (k) {
          'dist_km1' => '1 km dan keyin',
          'dist_m500' => '500 m dan keyin',
          'dist_m200' => '200 m dan keyin',
          'dist_now' => 'Hozir',
          kArrivedRestaurantKey => 'Restoranga yetib keldingiz',
          kArrivedCustomerKey => 'Mijozga yetib keldingiz',
          _ when k.startsWith('man_') => maneuverLabel(k.substring(4)).toLowerCase(),
          _ => k,
        })
    .join(' ');

IconData maneuverIcon(String m) => switch (m) {
      'right' => Icons.turn_right,
      'left' => Icons.turn_left,
      'slight_right' => Icons.turn_slight_right,
      'slight_left' => Icons.turn_slight_left,
      'sharp_right' => Icons.turn_sharp_right,
      'sharp_left' => Icons.turn_sharp_left,
      'uturn' => Icons.u_turn_left,
      'roundabout' => Icons.roundabout_right,
      'keep_right' => Icons.fork_right,
      'keep_left' => Icons.fork_left,
      _ => Icons.straight,
    };
