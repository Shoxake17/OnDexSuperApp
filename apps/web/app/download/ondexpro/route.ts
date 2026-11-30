// OnDexPro (ofitsiant ilovasi) — ondex.uz/download/ondexpro (Plane ONDEXECOSY-541).
// /download/android bilan BIR XIL mantiq, faqat R2 papkasi boshqa:
// releases/ondexpro/ (joylash: r2upload -android-release <apk> -channel ondexpro).
import { NextResponse } from "next/server";

// ┌─ ILOVANI YUKLAB OLISH ─────────────────────────────────────────────┐
// Landing'dagi "Ilovani yuklab olish" shu yerga keladi.
//
// APK saytning o'zida TURMAYDI (~100 MB; git'ga ham, Docker image'ga ham
// kirmaydi): u R2 da, reliz `go run ./cmd/r2upload -android-release ...`
// bilan joylanadi va `releases/android/latest.json` manifesti yangilanadi.
// Bu yo'l manifestni o'qib eng so'nggi APK ga yo'naltiradi — yangi reliz
// saytni qayta deploy qilmasdan chiqadi.
//
// Manifestdagi manzilga KO'R-KO'RONA ishonilmaydi: faqat o'sha media
// domenidagi `releases/android/*.apk` qabul qilinadi. Aks holda bu sahifa
// ochiq qayta yo'naltirish (open redirect) vositasiga aylanardi.
// └────────────────────────────────────────────────────────────────────┘

// Har so'rovda manifest o'qiladi: statik/ISR keshda yo'l eski APK'ga
// yopishib qolardi (2026-11-18: 0.2.16 joylangach sayt 0.2.15 ni berdi).
export const dynamic = "force-dynamic";

const MANIFEST_PATH = "/releases/ondexpro/latest.json";
const RELEASE_DIR = "/releases/ondexpro/";

function mediaOrigin(): string | null {
  const raw = process.env.NEXT_PUBLIC_MEDIA_ORIGIN?.trim();
  if (!raw) return null;
  try {
    const u = new URL(raw);
    return u.protocol === "https:" ? u.origin : null;
  } catch {
    return null;
  }
}

/** Manifestdagi APK manzili — faqat tekshiruvdan o'tsa. */
export function trustedApkUrl(raw: unknown, origin: string): string | null {
  if (typeof raw !== "string") return null;
  try {
    const u = new URL(raw);
    if (u.origin !== origin) return null;
    if (!u.pathname.startsWith(RELEASE_DIR) || !u.pathname.endsWith(".apk")) {
      return null;
    }
    if (u.search || u.hash || u.pathname.includes("..")) return null;
    return u.toString();
  } catch {
    return null;
  }
}

async function latestApkUrl(): Promise<string | null> {
  const origin = mediaOrigin();
  if (!origin) return null;
  try {
    // Manifest R2 da 60 soniya keshlanadi — bu yerda ham shuncha.
    // Cloudflare manifestni max-age=60 ga qaramay KUNLAB keshlab qoldi
    // (2026-11-19: CDN 0.2.15 ni berdi, R2 da 0.2.17). Daqiqalik parametr
    // CDN keshini chetlab o'tadi, lekin daqiqada bir martadan ko'p so'ramaydi.
    const bust = Math.floor(Date.now() / 60_000);
    const res = await fetch(`${origin}${MANIFEST_PATH}?v=${bust}`, { cache: "no-store" });
    if (!res.ok) return null;
    const data: unknown = await res.json();
    const url = data && typeof data === "object" ? (data as { url?: unknown }).url : null;
    return trustedApkUrl(url, origin);
  } catch {
    return null;
  }
}

export async function GET() {
  const url = await latestApkUrl();
  if (url) return NextResponse.redirect(url, 302);
  return new NextResponse(
    "OnDexPro (ofitsiant ilovasi) hozircha yuklab olish uchun joylanmagan.",
    {
      status: 503,
      headers: {
        "Content-Type": "text/plain; charset=utf-8",
        "Cache-Control": "no-store",
        "Retry-After": "3600",
      },
    },
  );
}
