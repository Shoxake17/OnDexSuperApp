// Restoran sahifasining ochiq havolasi (WEB-SLUG, ONDEXECOSY-565).
//
// ┌─ SHAKL: /{shahar}/r/{slug}-{id} ───────────────────────────────────┐
//   /tashkent/r/book-cafe-8d5114ee3b8b767d
//
// Server faqat OXIRGI "-" dan keyingi ID'ga qaraydi; shahar va slug —
// bezak (SEO, ulashish). Shuning uchun:
//   * nom o'zgarsa eski havola ishlaydi — sahifa to'g'ri manzilga 308;
//   * bir xil nomli ikki restoran to'qnashmaydi — ID har xil;
//   * eski /restaurants/{id} ham kanonik manzilga 308 qiladi.
// API (`GET /restaurants/{id}`) va mobil ilovalar O'ZGARMAYDI.
// └────────────────────────────────────────────────────────────────────┘

import { cityFor } from "./service-area";

/// Xizmat shahri nomi -> URL bo'lagi. Shahardan tashqaridagi restoran — "uz".
const CITY_SLUGS: Record<string, string> = {
  Chust: "chust",
  Toshkent: "tashkent",
};
export const FALLBACK_CITY = "uz";
export const CITY_SEGMENTS: ReadonlySet<string> = new Set([
  ...Object.values(CITY_SLUGS),
  FALLBACK_CITY,
]);

// Kirill -> lotin (o'zbek/rus). Qolgan belgilar olib tashlanadi.
const CYR: Record<string, string> = {
  а: "a", б: "b", в: "v", г: "g", ғ: "g", д: "d", е: "e", ё: "yo", ж: "j",
  з: "z", и: "i", й: "y", к: "k", қ: "q", л: "l", м: "m", н: "n", о: "o",
  п: "p", р: "r", с: "s", т: "t", у: "u", ў: "o", ф: "f", х: "x", ҳ: "h",
  ц: "ts", ч: "ch", ш: "sh", щ: "sh", ъ: "", ы: "i", ь: "", э: "e", ю: "yu",
  я: "ya",
};

const SLUG_MAX = 60;

/// Nomdan URL bo'lagi: kichik lotin harf, raqam, "-". Bo'sh — "restoran".
export function slugify(name: string): string {
  // NFKD kirilldan KEYIN emas, oldin ham emas: avval kichik harf + kirill
  // (й/ё NFKD'da bo'linib ketmasin), keyin NFKD va yana kichik harf
  // ("№" -> "No" -> "no").
  const s = name
    .toLowerCase()
    .replace(/[Ѐ-ӿ]/g, (ch) => CYR[ch] ?? "")
    // o'zbek tutuq belgilari (oʻ, gʻ, ', `) — harfni bo'lmaydi
    .replace(/[ʻʼ‘’'`]/g, "")
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/&/g, " and ")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, SLUG_MAX)
    .replace(/-+$/g, "");
  return s || "restoran";
}

/// Restoran koordinatasidan shahar bo'lagi.
export function citySegment(lat?: number, lng?: number): string {
  if (typeof lat !== "number" || typeof lng !== "number") return FALLBACK_CITY;
  const c = cityFor(lat, lng);
  return (c && CITY_SLUGS[c.name]) || FALLBACK_CITY;
}

type Linkable = { id: string; name: string; lat?: number; lng?: number };

/// Kanonik yo'l: /{shahar}/r/{slug}-{id}.
export function restaurantPath(r: Linkable): string {
  return `/${citySegment(r.lat, r.lng)}/r/${slugify(r.name)}-${encodeURIComponent(r.id)}`;
}

/// Faqat ID ma'lum bo'lgan joylar uchun (sevimlilar, qidiruv): sahifa
/// o'zi kanonik manzilga yo'naltiradi.
export function restaurantPathById(id: string): string {
  return `/restaurants/${encodeURIComponent(id)}`;
}

// Restoran ID'si — alfanumerik, "-" siz. Prod'da 16 hex (httpapi.NewID),
// demo/seed'da esa qisqa ("r1") — uzunlik chegarasi faqat yuqoridan.
const ID_RE = /^[A-Za-z0-9_]{1,64}$/;

/// "{slug}-{id}" bo'lagidan ID. Yaroqsiz bo'lsa — null.
export function idFromSlug(segment: string): string | null {
  let raw: string;
  try {
    raw = decodeURIComponent(segment);
  } catch {
    return null; // buzuq %-kodlash
  }
  const id = raw.slice(raw.lastIndexOf("-") + 1);
  return ID_RE.test(id) ? id : null;
}
