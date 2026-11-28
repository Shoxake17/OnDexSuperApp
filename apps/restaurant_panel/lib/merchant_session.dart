import 'package:flutter/material.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'api.dart';
import 'screens/shell.dart';
import 'shop/store_shell.dart';

/// Egasining bitta bizneslari (ONDEXECOSY-507): restoran, do'kon (qurt,
/// dorixona) — BITTA akkaunt, bitta panel.
///
/// ┌─ QANDAY ISHLAYDI ─────────────────────────────────────────────────────┐
/// Kirgandan keyin `/v2/merchant/me` bizneslar ro'yxatini beradi. Faqat
/// MAVJUD bizneslar menyuda ko'rinadi (ulanmagan xizmat ko'rsatilmaydi).
/// Tanlangan biznes har so'rovda `X-Business-ID` bilan yuboriladi — server
/// egalikni tekshiradi va so'rovni o'sha biznesga yo'naltiradi.
///
/// Katalog javob bermasa (eski server yoki tarmoq) — akkauntning o'z roli
/// bo'yicha bitta biznes (sarlavhasiz, avvalgi xatti-harakat).
/// └───────────────────────────────────────────────────────────────────────┘
class MerchantBusiness {
  const MerchantBusiness({
    required this.id,
    required this.type,
    required this.name,
    required this.legacyId,
    this.category = '',
  });

  /// Katalog ID'si. Bo'sh — eski (katalogsiz) akkaunt biznesi: sarlavha yuborilmaydi.
  final String id;

  /// `restaurant` | `store`.
  final String type;
  final String name;

  /// Restoran/do'kon obyekti ID'si (restoran marshrutlari `api.rid`).
  final String legacyId;

  /// Do'kon turi: `store` | `qurt` | `pharmacy`.
  final String category;

  bool get isStore => type == 'store';

  /// Menyu ichidagi ikkinchi qator.
  String get kindLabel => switch ((type, category)) {
        ('restaurant', _) => 'Restoran',
        (_, 'qurt') => 'Qurt do\'koni',
        (_, 'pharmacy') => 'Dorixona',
        _ => 'Do\'kon',
      };

  IconData get icon => switch ((type, category)) {
        ('restaurant', _) => Icons.restaurant_rounded,
        (_, 'pharmacy') => Icons.local_pharmacy_rounded,
        _ => Icons.shopping_bag_rounded,
      };

  /// Menyu qiymati / kalit: katalog ID'si yoki eski biznes uchun turi.
  String get key => id.isNotEmpty ? id : 'legacy-$type';
}

/// `/v2/merchant/me` javobidan panelda boshqariladigan bizneslar: faol, egasi,
/// panel ilovasiga ruxsat, restoran yoki do'kon, eski obyekt ID'si bor.
List<MerchantBusiness> parseMerchantBusinesses(Map<String, dynamic> me) {
  final out = <MerchantBusiness>[];
  for (final raw in (me['businesses'] as List? ?? const [])) {
    if (raw is! Map) continue;
    final b = Map<String, dynamic>.from(raw);
    final type = b['type'] as String? ?? '';
    final apps = (b['apps'] as List? ?? const []).cast<Object?>();
    if ((type != 'restaurant' && type != 'store') ||
        b['status'] != 'active' ||
        b['is_owner'] != true ||
        !apps.contains('panel') ||
        (b['legacy_entity_id'] as String? ?? '').isEmpty ||
        (b['id'] as String? ?? '').isEmpty) {
      continue;
    }
    out.add(MerchantBusiness(
      id: b['id'] as String,
      type: type,
      name: (b['name'] as String?) ?? '',
      legacyId: b['legacy_entity_id'] as String,
      category: (b['category'] as String?) ?? '',
    ));
  }
  return out;
}

/// Katalog bo'lmasa: akkauntning o'z roli (`/me`) bo'yicha bitta biznes.
MerchantBusiness? legacyBusinessOf(Map<String, dynamic> user) {
  final role = user['role'] as String? ?? '';
  final entity = user['entity_id'] as String? ?? '';
  final name = user['name'] as String? ?? '';
  if (role == 'restaurant' && entity.isNotEmpty) {
    return MerchantBusiness(
        id: '', type: 'restaurant', name: name, legacyId: entity);
  }
  if (role == 'store' && entity.isNotEmpty) {
    return MerchantBusiness(
        id: '',
        type: 'store',
        name: name,
        legacyId: entity,
        category: user['store_category'] as String? ?? '');
  }
  return null;
}

class MerchantSession {
  MerchantSession._();
  static final MerchantSession instance = MerchantSession._();

  static const _prefsKey = 'merchant_active_business';

  List<MerchantBusiness> businesses = const [];
  MerchantBusiness? active;
  String userPhone = '';

  /// Kirgandan keyin: bizneslarni yuklaydi va oxirgi tanlanganini (yo'q bo'lsa
  /// akkauntning o'z biznesini, u ham bo'lmasa birinchisini) faollashtiradi.
  /// Hech biri bo'lmasa `false` — bu akkaunt merchant panelga kira olmaydi.
  Future<bool> start(RestaurantApi client, Map<String, dynamic> user) async {
    client.businessId = null; // `/me` va katalog so'rovi — akkauntning o'zi
    userPhone = user['phone'] as String? ?? '';
    var list = <MerchantBusiness>[];
    try {
      list = parseMerchantBusinesses(Map<String, dynamic>.from(
          await client.send('GET', '/v2/merchant/me') as Map));
    } catch (_) {
      // Katalog javob bermadi — eski yo'l.
    }
    final legacy = legacyBusinessOf(user);
    if (list.isEmpty && legacy != null) list = [legacy];
    businesses = list;
    if (list.isEmpty) {
      active = null;
      return false;
    }
    String saved = '';
    try {
      saved =
          (await SharedPreferences.getInstance()).getString(_prefsKey) ?? '';
    } catch (_) {}
    active = list.firstWhere((b) => b.key == saved,
        orElse: () => list.firstWhere(
            (b) =>
                legacy != null &&
                b.type == legacy.type &&
                b.legacyId == legacy.legacyId,
            orElse: () => list.first));
    await _apply(client);
    return true;
  }

  Future<void> _apply(RestaurantApi client) async {
    final b = active;
    if (b == null) return;
    client.businessId = b.id.isEmpty ? null : b.id;
    if (!b.isStore) {
      client.rid = b.legacyId;
    }
    try {
      final prefs = await SharedPreferences.getInstance();
      await prefs.setString(_prefsKey, b.key);
      if (!b.isStore) await prefs.setString('rest_rid', b.legacyId);
    } catch (_) {}
  }

  /// Faol biznesning bosh ekrani.
  Widget home() {
    final b = active;
    if (b != null && b.isStore) {
      return StoreShell(
          key: ValueKey('store-${b.key}'), name: b.name, phone: userPhone);
    }
    return RestaurantShell(key: ValueKey('rest-${b?.key ?? ''}'));
  }

  /// Boshqa biznesga o'tish: panel shu biznes bilan qaytadan ochiladi.
  Future<void> switchTo(BuildContext context, String key) async {
    final next = businesses.where((b) => b.key == key).firstOrNull;
    if (next == null || next.key == active?.key) return;
    final nav = Navigator.of(context);
    active = next;
    await _apply(api);
    nav.pushAndRemoveUntil(
        MaterialPageRoute(builder: (_) => home()), (_) => false);
  }

  /// Chiqishda.
  Future<void> reset() async {
    businesses = const [];
    active = null;
    userPhone = '';
    api.businessId = null;
  }

  /// Testlar uchun.
  void setForTest(List<MerchantBusiness> list, {MerchantBusiness? active}) {
    businesses = list;
    this.active = active ?? (list.isEmpty ? null : list.first);
  }
}
