import 'dart:math' as math;
import 'dart:typed_data';

import 'package:google_maps_flutter/google_maps_flutter.dart' show LatLng;

import 'route_throttle.dart' show metersBetween;

/// Ovozli yo'l ko'rsatish — QAYSI ibora QACHON aytilishini hal qiladi.
///
/// ┌─ QOIDALAR (2026-09-15) ────────────────────────────────────────────┐
/// Har bir manevr (Google Directions `steps`) uchun kuryer yaqinlashgan sari:
/// 1 km, 500 m, 200 m qolganda va manevr oldidan ("Hozir ...") — har biri
/// BIR MARTA. Uzoqdan boshlanmagan yo'lda eng yaqin bosqich aytiladi (200 m
/// qolganda "1 km dan keyin" deyilmaydi). Manzilga 40 m qolganda —
/// "Siz ... yetib keldingiz" bir marta. Iboralar orasi kamida 4 soniya.
///
/// Marshrut yangilanganda (har 90 s / 300 m) aytilganlar manevr NUQTASI
/// bo'yicha eslab qolinadi — o'sha burilish qayta aytilmaydi.
///
/// OVOZ VA PANEL BIR XIL (ONDEXECOSY-665, 2026-12-13): kuryer panelda
/// "110 m · Chapga" ni ko'rib, "200 metrdan keyin o'ngga" ni eshitardi:
///   * masofa bo'lagi faqat haqiqiy masofa unga yaqin bo'lsa aytiladi
///     ("200 metrdan keyin" - 150..260 m). Yaqinroqdan ko'rilgan burilishda
///     masofasiz: "Chapga buriling" (panelda aniq metr turadi);
///   * yangi burilish va "Hozir ..." 4 soniya kutmaydi - eskirgan ibora to'xtatilib,
///     o'rniga hozirgisi aytiladi; ilova ham chalishdan oldin ibora hali
///     paneldagi burilishga tegishli ekanini tekshiradi ([NavCue.stepPoint]);
///   * ketma-ket yaqin burilishlar (150 m ichida) birga: "Hozir o'ngga
///     buriling. Chapga buriling".
///
/// Ibora BO'LAKLARDAN iborat (masofa + manevr, ketma-ket chalinadi): Gemini
/// TTS bepul tarifi kuniga 10 so'rov, 46 ta yaxlit ibora o'rniga 17 ta bo'lak
/// (egasining qarori). Kalitlar serverdagi `internal/voice` bilan bir xil:
/// fayl `assets/voice/<kalit>.wav`.
/// └────────────────────────────────────────────────────────────────────┘

enum NavTarget { restaurant, customer }

/// Serverdagi `voice.Maneuvers` bilan bir xil.
const kNavManeuvers = [
  'right', 'left', 'slight_right', 'slight_left', 'sharp_right', 'sharp_left', //
  'uturn', 'roundabout', 'keep_right', 'keep_left', 'straight',
];

/// Serverdagi `voice.Buckets` bilan bir xil (uzoqdan yaqinga).
const kNavBuckets = ['km1', 'm500', 'm200', 'now'];

const kArrivedRestaurantKey = 'arrived_restaurant';
const kArrivedCustomerKey = 'arrived_customer';

String distanceAssetKey(String bucket) => 'dist_$bucket';
String maneuverAssetKey(String maneuver) => 'man_$maneuver';

/// Ilovaga joylangan barcha ovoz bo'laklarining kalitlari.
List<String> allVoiceAssetKeys() => [
      for (final b in kNavBuckets) distanceAssetKey(b),
      for (final m in kNavManeuvers) maneuverAssetKey(m),
      kArrivedRestaurantKey,
      kArrivedCustomerKey,
    ];

class NavStep {
  final String maneuver;
  final LatLng point;

  /// Burilishdan keyingi ko'cha (OnDexMap/OSRM); bo'sh bo'lishi mumkin.
  final String name;

  /// Aylanma yo'ldagi chiqish raqami (0 — noma'lum).
  final int exit;
  const NavStep(this.maneuver, this.point, {this.name = '', this.exit = 0});
}

/// Bir xil formatdagi (PCM WAV) bo'laklarni BITTA WAV faylga qo'shadi.
///
/// Bo'laklar ketma-ket alohida chalinganda ikkinchisi ("O'ngga buriling")
/// ba'zi qurilmalarda jim qolardi — kuryer faqat "200 metrdan keyin"ni
/// eshitardi. Bitta fayl bitta chalinadi, bo'linmaydi. Format mos kelmasa
/// yoki fayl buzuq bo'lsa — `null` (chaqiruvchi ketma-ket chalishga o'tadi).
Uint8List? joinWav(List<Uint8List> parts) {
  if (parts.isEmpty) return null;
  Uint8List? fmt;
  final pcm = <Uint8List>[];
  for (final b in parts) {
    if (b.length < 12) return null;
    final d = ByteData.sublistView(b);
    if (String.fromCharCodes(b, 0, 4) != 'RIFF' || String.fromCharCodes(b, 8, 12) != 'WAVE') return null;
    Uint8List? f;
    Uint8List? data;
    var off = 12;
    while (off + 8 <= b.length) {
      final id = String.fromCharCodes(b, off, off + 4);
      final size = d.getUint32(off + 4, Endian.little);
      final end = math.min(off + 8 + size, b.length);
      if (id == 'fmt ') f = Uint8List.sublistView(b, off + 8, end);
      if (id == 'data') data = Uint8List.sublistView(b, off + 8, end);
      off = off + 8 + size + (size & 1);
    }
    if (f == null || data == null || f.length < 16) return null;
    if (fmt == null) {
      fmt = f;
    } else if (!_sameBytes(fmt.sublist(0, 16), f.sublist(0, 16))) {
      return null;
    }
    pcm.add(data);
  }
  final dataLen = pcm.fold<int>(0, (s, p) => s + p.length);
  final out = BytesBuilder(copy: false);
  final h = ByteData(12 + 8 + fmt!.length + 8);
  void tag(int at, String s) {
    for (var i = 0; i < 4; i++) {
      h.setUint8(at + i, s.codeUnitAt(i));
    }
  }

  tag(0, 'RIFF');
  h.setUint32(4, 4 + 8 + fmt.length + 8 + dataLen, Endian.little);
  tag(8, 'WAVE');
  tag(12, 'fmt ');
  h.setUint32(16, fmt.length, Endian.little);
  out.add(h.buffer.asUint8List(0, 20));
  out.add(fmt);
  final tail = ByteData(8);
  for (var i = 0; i < 4; i++) {
    tail.setUint8(i, 'data'.codeUnitAt(i));
  }
  tail.setUint32(4, dataLen, Endian.little);
  out.add(tail.buffer.asUint8List());
  for (final p in pcm) {
    out.add(p);
  }
  return out.toBytes();
}

bool _sameBytes(List<int> a, List<int> b) {
  if (a.length != b.length) return false;
  for (var i = 0; i < a.length; i++) {
    if (a[i] != b[i]) return false;
  }
  return true;
}

/// Ekrandagi "keyingi burilish" paneli uchun: manevr va ungacha masofa.
class NavUpcoming {
  final NavStep step;
  final double meters;
  const NavUpcoming(this.step, this.meters);
}

class NavCue {
  /// Ketma-ket chalinadigan bo'laklar: `assets/voice/<kalit>.wav`.
  final List<String> assetKeys;

  /// Restoranga yetib kelindi — restoran nomi bor ibora bo'lsa o'sha aytiladi.
  final bool arrivedAtRestaurant;

  /// Ibora qaysi burilish haqida (yetib kelishda `null`). Chalishdan oldin
  /// panel hali shu burilishni ko'rsatmasa - ibora eskirgan, aytilmaydi.
  final LatLng? stepPoint;

  const NavCue(this.assetKeys, {this.arrivedAtRestaurant = false, this.stepPoint});
}

class VoiceNavigator {
  static const arrivalMeters = 40.0;

  /// Bo'lakli ibora ~3 soniya — keyingisi uni bo'lib yubormasin.
  static const minGap = Duration(seconds: 4);

  /// Bosqich chegaralari (km1, m500, m200, now) — GPS xatosi uchun zaxira bilan.
  static const _levelMeters = [1200.0, 600.0, 260.0, 60.0];

  /// Masofa bo'lagi ("1 km", "500 m", "200 m") shundan yaqinda aytilMAYDI -
  /// haqiqiy masofaga mos kelmaydi; o'rniga faqat yo'nalish.
  static const _phraseMinMeters = [750.0, 375.0, 150.0, 0.0];

  /// Shundan yaqin keyingi burilish "Hozir ..." iborasiga qo'shib aytiladi.
  static const followMeters = 150.0;

  /// Manevr nuqtasiga shuncha yaqinlashsa — bajarildi.
  static const _passMeters = 25.0;

  List<NavStep> _steps = const [];
  int _next = 0;
  double _closest = double.infinity;
  final List<({LatLng point, int level})> _announced = [];
  LatLng? _destination;
  NavTarget? _target;
  bool _arrived = false;
  DateTime? _lastCueAt;
  LatLng? _lastCuePoint;

  /// Keyingi bajariladigan manevr va ungacha masofa (oxirgi `update` bo'yicha).
  NavUpcoming? upcoming;

  void reset() {
    upcoming = null;
    _steps = const [];
    _next = 0;
    _closest = double.infinity;
    _announced.clear();
    _destination = null;
    _target = null;
    _arrived = false;
    _lastCueAt = null;
    _lastCuePoint = null;
  }

  /// Yangi (yoki yangilangan) marshrut.
  void setRoute({required List<NavStep> steps, required LatLng destination, required NavTarget target}) {
    final prev = _destination;
    if (_target != target || prev == null || metersBetween(prev, destination) > 30) {
      _arrived = false;
      _announced.clear();
    }
    _destination = destination;
    _target = target;
    _steps = [
      for (final s in steps)
        if (kNavManeuvers.contains(s.maneuver)) s,
    ];
    _next = 0;
    _closest = double.infinity;
  }

  /// Joriy joylashuv bo'yicha aytiladigan ibora yoki `null`.
  NavCue? update(LatLng position, DateTime now) {
    final dest = _destination;
    final target = _target;
    if (dest == null || target == null || _arrived) {
      upcoming = null;
      return null;
    }

    if (metersBetween(position, dest) <= arrivalMeters) {
      _arrived = true;
      upcoming = null;
      _lastCueAt = now;
      return target == NavTarget.restaurant
          ? const NavCue([kArrivedRestaurantKey], arrivedAtRestaurant: true)
          : const NavCue([kArrivedCustomerKey]);
    }

    // Bajarilgan manevrlar: nuqtaga juda yaqinlashdi yoki yaqinlashib,
    // keyin uzoqlasha boshladi (keng chorraha).
    while (_next < _steps.length) {
      final d = metersBetween(position, _steps[_next].point);
      if (d < _closest) _closest = d;
      final passed = d <= _passMeters || (_closest <= _levelMeters.last && d > _closest + 20);
      if (!passed) break;
      _remember(_steps[_next].point, kNavBuckets.length);
      _next++;
      _closest = double.infinity;
    }
    if (_next >= _steps.length) {
      upcoming = null;
      return null;
    }

    final step = _steps[_next];
    final d = metersBetween(position, step.point);
    upcoming = NavUpcoming(step, d);
    var level = 0;
    for (var i = 0; i < _levelMeters.length; i++) {
      if (d <= _levelMeters[i]) level = i + 1;
    }
    if (level == 0 || level <= _levelOf(step.point)) return null;
    // 4 soniya oralig'i faqat BIR burilishning oldindan ogohlantirishlari
    // orasida. Yangi burilish va "Hozir ..." kutmaydi - oldingi ibora endi
    // eskirgan (ilova uni to'xtatib, buni aytadi).
    final last = _lastCueAt, lastPoint = _lastCuePoint;
    final sameStep = lastPoint != null && metersBetween(lastPoint, step.point) <= 15;
    final isNow = level == kNavBuckets.length;
    if (last != null && sameStep && !isNow && now.difference(last) < minGap) return null;
    _remember(step.point, level);
    _lastCueAt = now;
    _lastCuePoint = step.point;
    final keys = <String>[
      if (d >= _phraseMinMeters[level - 1]) distanceAssetKey(kNavBuckets[level - 1]),
      maneuverAssetKey(step.maneuver),
    ];
    // "Hozir o'ngga buriling. Chapga buriling" - keyingisi juda yaqin bo'lsa
    // (uning "200 m" iborasi endi aytilmaydi, "Hozir" i aytiladi).
    if (isNow && _next + 1 < _steps.length) {
      final follow = _steps[_next + 1];
      if (metersBetween(step.point, follow.point) <= followMeters) {
        keys.add(maneuverAssetKey(follow.maneuver));
        _remember(follow.point, kNavBuckets.length - 1);
      }
    }
    return NavCue(keys, stepPoint: step.point);
  }

  int _levelOf(LatLng point) {
    for (final a in _announced) {
      if (metersBetween(a.point, point) <= 15) return a.level;
    }
    return 0;
  }

  void _remember(LatLng point, int level) {
    for (var i = 0; i < _announced.length; i++) {
      if (metersBetween(_announced[i].point, point) <= 15) {
        if (level > _announced[i].level) _announced[i] = (point: _announced[i].point, level: level);
        return;
      }
    }
    if (_announced.length >= 300) _announced.removeAt(0);
    _announced.add((point: point, level: level));
  }
}
