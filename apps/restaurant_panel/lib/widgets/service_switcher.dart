import 'package:flutter/material.dart';

import '../merchant_session.dart';
import '../theme.dart';

/// Sidebar pastidagi profil kartasi menyusi (admin paneldagi kabi):
/// egasining MAVJUD bizneslari (restoran, do'kon, qurt, dorixona — faoli
/// belgilangan) va pastda **Chiqish**.
///
/// ONDEXECOSY-507: ulanmagan xizmat KO'RSATILMAYDI (avval "Ulanmagan" qulfi
/// bilan chiqardi). Bitta biznesli egasida menyuda faqat o'sha biznes va Chiqish.
List<PopupMenuEntry<String>> merchantMenuItems({
  required List<MerchantBusiness> businesses,
  required String activeKey,
}) {
  PopupMenuItem<String> item(MerchantBusiness b) {
    final isActive = b.key == activeKey;
    return PopupMenuItem<String>(
      key: ValueKey('business-${b.key}'),
      value: 'biz:${b.key}',
      child: SizedBox(
        width: 240,
        child: Row(children: [
          Container(
            width: 34,
            height: 34,
            decoration: BoxDecoration(
              color: isActive ? OnDexColors.primary : OnDexColors.primaryTint,
              borderRadius: BorderRadius.circular(10),
            ),
            child: Icon(b.icon,
                size: 18,
                color: isActive ? Colors.white : OnDexColors.primaryPressed),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(b.name.isEmpty ? b.kindLabel : b.name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                          fontWeight:
                              isActive ? FontWeight.w800 : FontWeight.w600,
                          color: OnDexColors.ink)),
                  Text(b.kindLabel,
                      style: const TextStyle(
                          fontSize: 11.5, color: OnDexColors.inkDim)),
                ]),
          ),
          if (isActive)
            const Icon(Icons.check_rounded,
                color: OnDexColors.primary, size: 20),
        ]),
      ),
    );
  }

  return [
    for (final b in businesses) item(b),
    if (businesses.isNotEmpty) const PopupMenuDivider(),
    const PopupMenuItem<String>(
      key: ValueKey('menu-logout'),
      value: 'logout',
      child: Row(children: [
        Icon(Icons.logout_rounded, size: 18, color: OnDexColors.danger),
        SizedBox(width: 10),
        Text('Chiqish', style: TextStyle(color: OnDexColors.danger)),
      ]),
    ),
  ];
}

/// Menyu tanlovi: chiqish yoki boshqa biznesga o'tish.
void handleMerchantMenu(
  BuildContext context,
  String value, {
  required VoidCallback onLogout,
  Future<void> Function(String key)? onSwitch,
}) {
  if (value == 'logout') {
    onLogout();
    return;
  }
  if (!value.startsWith('biz:')) return;
  final key = value.substring(4);
  if (key == MerchantSession.instance.active?.key) return;
  if (onSwitch != null) {
    onSwitch(key);
  } else {
    MerchantSession.instance.switchTo(context, key);
  }
}

/// Faol sessiya bilan menyu (sidebar va do'kon qobig'i shuni ishlatadi).
List<PopupMenuEntry<String>> sessionMenuItems() {
  final s = MerchantSession.instance;
  return merchantMenuItems(
      businesses: s.businesses, activeKey: s.active?.key ?? '');
}
