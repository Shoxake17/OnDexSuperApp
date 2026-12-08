// ┌─ ONDEX SUPER ILOVA PALITRASI — YAGONA MANBA ───────────────────────┐
// Mijoz ilovasi (super ilova) va uning ICHIDAGI barcha xizmat
// modullari (restoran, do'kon/Qurt, IshJoy, xarita, Shaddiy, ...) rangni
// FAQAT shu yerdan oladi. Ekran va vidjetlarda `Color(0xFF...)` YOZILMAYDI.
//
// NEGA: 2026-12-09 holatida ilovada 433 ta qattiq yozilgan rang bor edi,
// brend rangining o'zi esa 4 xil qiymatda turardi (#F4511E, #F64E03,
// #F2650F, #FF7043). Brendni o'zgartirish 40+ faylga tegish degani edi va
// bitta modul doim eskida qolib ketardi. Endi bitta qiymat o'zgaradi —
// hamma modul birdan yangilanadi (egasi talabi, ONDEXECOSY-640).
//
// QOIDALAR:
//  * Token nomi — VAZIFA (`textMuted`, `danger`), rang emas (`grey600`).
//    Yangi ekran shu ro'yxatdan tanlaydi; mos token bo'lmasa — avval shu
//    yerga qo'shiladi, keyin ishlatiladi.
//  * Hamkor brendlari (Google, Telegram, Payme, Click, Uzum, bayroq)
//    [partner*] bo'limida: ular OnDex brendiga ERGASHMAYDI.
//  * Panellar (Merchant/Admin) o'z palitrasida: `panel_theme.dart`.
// └────────────────────────────────────────────────────────────────────┘
import 'package:flutter/material.dart';

/// Super ilova ranglari. Hammasi `static const` — `const` vidjetlar
/// ichida ham ishlaydi.
abstract final class AppPalette {
  // ── Brend ──────────────────────────────────────────────────────────
  /// Asosiy brend rangi: tugmalar, faol menyu, belgi, havolalar.
  static const brand = Color(0xFFF4511E);

  /// Gradientning och boshi (markaziy tugma, faol pill, bannerlar).
  static const brandLight = Color(0xFFFF7A45);

  /// Och fon ustidagi brend matni (o'qilishi uchun to'qroq).
  static const brandDeep = Color(0xFFB23A12);

  /// Brendning juda och foni (rasm o'rni, banner, tanlangan karta).
  static const brandTint = Color(0xFFFDF1E7);

  /// Brend fonining biroz to'qroq varianti (gradient oxiri).
  static const brandTintStrong = Color(0xFFFFE8DF);

  /// Brend tusli chegara (ogohlantirish kartalari).
  static const brandBorder = Color(0xFFFED7AA);

  /// OnDex imzo gradienti — markaziy "+"/QR tugma, faol pill.
  static const brandGradient = LinearGradient(
    begin: Alignment.topLeft,
    end: Alignment.bottomRight,
    colors: [brandLight, brand],
  );

  /// Gorizontal variant (pill, keng tugma).
  static const brandGradientH = LinearGradient(colors: [brandLight, brand]);

  /// Och brend gradienti (faol bo'lmagan katta tugma).
  static const brandTintGradient =
      LinearGradient(colors: [brandTint, brandTintStrong]);

  // ── Shaddiy (yordamchi) — ATAYLAB boshqa olam: binafsha ─────────────
  static const shaddiy = Color(0xFF5B5BF6);
  static const shaddiyLight = Color(0xFF9B8AFB);
  static const shaddiyAccent = Color(0xFF818CF8);

  // ── Matn ───────────────────────────────────────────────────────────
  /// Asosiy matn va ikonalar.
  static const ink = Color(0xFF171717);

  /// Ikkinchi darajali, lekin kuchli matn (faol bo'lmagan tab).
  static const textStrong = Color(0xFF424242);

  /// Izoh, manzil, kichik ma'lumot matni.
  static const textMuted = Color(0xFF757575);

  /// Placeholder, vaqt, ikonalar (eng och o'qiladigan matn).
  static const textFaint = Color(0xFF9E9E9E);

  /// O'chiq ikona, bo'sh holat rasmi, tanlanmagan radio.
  static const iconDisabled = Color(0xFFBDBDBD);

  // ── Yuzalar va chiziqlar ──────────────────────────────────────────
  static const surface = Color(0xFFFFFFFF);

  /// Sahifa foni (oqdan sal kulrang: checkout, AR).
  static const pageMuted = Color(0xFFFAFAFA);

  /// Kulrang plashka: input foni, rasm o'rni, chip foni.
  static const surfaceMuted = Color(0xFFF5F5F5);

  /// Karta va input chegarasi.
  static const border = Color(0xFFE5E5E5);

  /// Ajratuvchi chiziq (ro'yxat qatorlari orasida).
  static const divider = Color(0xFFEEEEEE);

  /// Pastki oyna tutqichi (drag handle).
  static const handle = Color(0xFFD4D4D8);

  // ── Holat ranglari ────────────────────────────────────────────────
  static const success = Color(0xFF16A34A);
  static const successTint = Color(0xFFECFDF5);

  static const danger = Color(0xFFDC2626);
  static const dangerTint = Color(0xFFFEF2F2);

  /// Mikrofon "yonib turishi" halqasi (15% va 30%).
  static const dangerGlow = Color(0x26DC2626);
  static const dangerGlowStrong = Color(0x4DDC2626);

  static const warning = Color(0xFFF59E0B);

  /// Ogohlantirish matni (sariq fon ustida o'qiladigan to'q jigarrang).
  static const warningInk = Color(0xFF92400E);
  static const warningTint = Color(0xFFFFF4E5);
  static const warningBorder = Color(0xFFFFD9A8);

  static const info = Color(0xFF2563EB);
  static const infoTint = Color(0xFFE3F2FD);

  /// Reyting yulduzi.
  static const rating = Color(0xFFFFB800);

  // ── Xizmat aksentlari (super ilova plitkalari, bildirishnomalar) ───
  static const accentPurple = Color(0xFF7C3AED);
  static const accentPurpleTint = Color(0xFFF3E5F5);
  static const accentTeal = Color(0xFF0EA5A5);
  static const accentSlate = Color(0xFF334155);

  // ── Buyurtma holatlari (`order_status.dart`) ──────────────────────
  static const statusPending = Color(0xFF90A4AE);
  static const statusAccepted = Color(0xFF81C784);
  static const statusInProgress = Color(0xFFFF9800);
  static const statusDelivered = success;
  static const statusCancelled = Color(0xFFE57373);

  // ── Xarita ────────────────────────────────────────────────────────
  static const mapRouteStart = Color(0xFFFF4D3A);
  static const mapRouteEnd = Color(0xFF3F3F46);
  static const mapPlannedLine = Color(0xFFB0B7C3);

  // ── Qorong'i yuzalar (menyu qorong'i mavzusi, video ustidagi panel) ─
  static const darkText = Color(0xFFF5F0E9);
  static const darkSurface = Color(0xFF242424);
  static const darkSurfaceRaised = Color(0xFF2C2C2C);
  static const darkBorder = Color(0xFF2A2A2A);
  static const darkDanger = Color(0xFFFF6B6B);

  // ── Shaffof qatlamlar ─────────────────────────────────────────────
  /// Modal/yopiq holat ustidagi qoraytirish.
  static const scrim = Color(0x66000000);

  /// Rasm ustidagi kuchli qora plashka ("Tugadi").
  static const overlayStrong = Color(0xD9000000);
  static const overlaySoft = Color(0x33000000);

  /// Qorong'i fon ustidagi oq matn (80%).
  static const onDarkStrong = Color(0xCCFFFFFF);

  /// Karta soyasi (yengil / o'rtacha).
  static const shadowSoft = Color(0x0D000000);
  static const shadow = Color(0x14000000);

  // ── Hamkor brendlari — OnDex brendiga ERGASHMAYDI ─────────────────
  static const partnerPayme = Color(0xFF00838F);
  static const partnerClick = Color(0xFFC62828);
  static const partnerUzum = Color(0xFF7000FF);
  static const partnerCash = Color(0xFF2E7D32);
  static const partnerGoogleBlue = Color(0xFF4285F4);
  static const partnerGoogleGreen = Color(0xFF34A853);
  static const partnerGoogleYellow = Color(0xFFFBBC05);
  static const partnerGoogleRed = Color(0xFFEA4335);
  static const partnerTelegramLight = Color(0xFF37BBFE);
  static const partnerTelegram = Color(0xFF007DBB);
  static const partnerTelegramFold = Color(0xFFD6EEF9);
  static const flagUzBlue = Color(0xFF0099B5);
  static const flagUzGreen = Color(0xFF1EB53A);
}
