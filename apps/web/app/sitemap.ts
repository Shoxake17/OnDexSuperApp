import type { MetadataRoute } from "next";
import { publicFetch } from "@/lib/api";
import { restaurantPath } from "@/lib/restaurant-url";
import type { Restaurant } from "@/lib/types";

// Ochiq (auth talab qilmaydigan) sahifalar — Home + har bir restoran
// (Menyu sahifasi 3-bosqichda quriladi, lekin URL strukturasi hoziroq
// belgilanadi). Savat/Checkout/Active-Order — auth talab qiladi,
// sitemap'ga kiritilmaydi (indekslashning ma'nosi yo'q).
import { SITE_URL } from "@/lib/site";

export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  let restaurants: Restaurant[] = [];
  try {
    const res = await publicFetch("/restaurants", 300);
    restaurants = res.ok ? await res.json() : [];
  } catch {
    restaurants = [];
  }

  return [
    { url: SITE_URL, changeFrequency: "hourly", priority: 1 },
    // ┌─ HUQUQIY HUJJATLAR (bug.md 70-band) ──────────────────────────┐
    // Ular sitemap'da bo'lishi SHART: Play Store va to'lov
    // provayderi maxfiylik siyosatiga OMMAVIY, indekslanadigan
    // havola talab qiladi. Kam o'zgaradi — `yearly`.
    // └───────────────────────────────────────────────────────────────┘
    {
      url: `${SITE_URL}/maxfiylik`,
      changeFrequency: "yearly" as const,
      priority: 0.5,
    },
    {
      url: `${SITE_URL}/oferta`,
      changeFrequency: "yearly" as const,
      priority: 0.5,
    },
    ...restaurants.map((r) => ({
      url: `${SITE_URL}${restaurantPath(r)}`, // WEB-SLUG (565)
      changeFrequency: "hourly" as const,
      priority: 0.8,
    })),
  ];
}
