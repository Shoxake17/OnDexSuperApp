import 'dart:math' as math;

import 'package:google_maps_flutter/google_maps_flutter.dart' show LatLng;

import 'route_throttle.dart' show metersBetween;

/// "Sinov yurishi" (ONDEXECOSY-664): virtual kuryer marshrut chizig'i
/// bo'ylab yuradi - egasi joyidan qimirlamay ovozli yo'l ko'rsatish va
/// burilish panelini sinaydi.
///
/// Faqat ilova ichida: serverga soxta joylashuv YUBORILMAYDI (haqiqiy GPS
/// avvalgidek yuboriladi), buyurtma holati esa odatdagidek tugmalar bilan.
class NavSimulator {
  NavSimulator(List<LatLng> path, {this.speedMs = defaultSpeedMs})
      : _path = List.unmodifiable(path),
        _cumulative = _cumulativeMeters(path);

  /// Shahar ichida moped tezligi - 40 km/soat.
  static const defaultSpeedMs = 40 / 3.6;

  final List<LatLng> _path;
  final List<double> _cumulative;
  double speedMs;
  double _traveled = 0;

  double get totalMeters => _cumulative.isEmpty ? 0 : _cumulative.last;
  double get traveledMeters => _traveled;
  bool get finished => _path.length < 2 || _traveled >= totalMeters;

  /// Hozirgi virtual joy.
  LatLng get position => pointAt(_traveled);

  /// [dt] vaqt o'tdi: tezlik x vaqt qadar oldinga, oxirida to'xtaydi.
  LatLng advance(Duration dt) {
    _traveled = math.min(totalMeters, _traveled + speedMs * dt.inMilliseconds / 1000);
    return position;
  }

  /// Chiziq boshidan [meters] masofadagi nuqta.
  LatLng pointAt(double meters) {
    if (_path.isEmpty) throw StateError('marshrut bo\'sh');
    if (_path.length == 1 || meters <= 0) return _path.first;
    if (meters >= totalMeters) return _path.last;
    var i = 1;
    while (_cumulative[i] < meters) {
      i++;
    }
    final a = _path[i - 1], b = _path[i];
    final seg = _cumulative[i] - _cumulative[i - 1];
    final t = seg <= 0 ? 0.0 : (meters - _cumulative[i - 1]) / seg;
    return LatLng(a.latitude + (b.latitude - a.latitude) * t, a.longitude + (b.longitude - a.longitude) * t);
  }

  static List<double> _cumulativeMeters(List<LatLng> path) {
    final out = <double>[];
    var sum = 0.0;
    for (var i = 0; i < path.length; i++) {
      if (i > 0) sum += metersBetween(path[i - 1], path[i]);
      out.add(sum);
    }
    return out;
  }
}
