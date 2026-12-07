import 'package:flutter/material.dart';
import 'package:ondex_core/panel_theme.dart';

/// Brend ranglari va mavzu endi `ondex_core` da — Admin panel bilan
/// YAGONA manba (2026-12-07). Bu fayl ularni qayta eksport qiladi, shuning
/// uchun `import '../theme.dart'` qiladigan joylar o'zgarmaydi.
export 'package:ondex_core/panel_theme.dart';

/// Buyurtma holati → (yorlik matni, rang) — sidebar, buyurtmalar va bosh
/// sahifa BARCHASI shu bitta xaritalashdan foydalanadi (ilgari har sahifa
/// o'z rangini alohida belgilardi, endi bitta manba).
(String, Color, Color) orderStatusStyle(String status) {
  return switch (status) {
    'created' => ('Yangi', OnDexColors.primary, OnDexColors.primaryTint),
    'accepted' => ('Qabul qilindi', OnDexColors.info, OnDexColors.infoBg),
    'preparing' => (
        'Tayyorlanmoqda',
        OnDexColors.warning,
        OnDexColors.warningBg
      ),
    'ready' => ('Tayyor', OnDexColors.warning, OnDexColors.warningBg),
    'picked_up' => ('Yo\'lda', OnDexColors.info, OnDexColors.infoBg),
    'delivered' => ('Yetkazildi', OnDexColors.success, OnDexColors.successBg),
    // Stol buyurtmasining tugashi: affitsiant taomni stolga olib bordi.
    'served' => ('Berildi', OnDexColors.success, OnDexColors.successBg),
    'rejected' => ('Rad etildi', OnDexColors.danger, OnDexColors.dangerBg),
    'not_picked_up' => ('Olib ketilmadi', OnDexColors.danger, OnDexColors.dangerBg),
    'cancelled' => (
        'Bekor qilindi',
        OnDexColors.danger,
        OnDexColors.dangerBg
      ),
    _ => (status, OnDexColors.inkDim, OnDexColors.pageBg),
  };
}
