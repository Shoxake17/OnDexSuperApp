// Restoran sahifasining umumiy qismi: ma'lumot yuklash, metadata va
// ko'rinish. Kanonik yo'l (`/[city]/r/[slug]`) va eski `/restaurants/[id]`
// ikkalasi shundan foydalanadi (WEB-SLUG, ONDEXECOSY-565).

import type { Metadata } from "next";
import { SITE_URL } from "@/lib/site";
import { publicFetch } from "@/lib/api";
import { safeJsonLdHtml } from "@/lib/json-ld";
import { restaurantPath } from "@/lib/restaurant-url";
import type { ActivePromotion, Product, Restaurant } from "@/lib/types";
import MenuShell from "./menu-shell";

const REVALIDATE_SECONDS = 30;

export type MenuData = {
  restaurant: Restaurant;
  menu: Product[];
  promotions: ActivePromotion[];
};

export async function getMenuData(id: string): Promise<MenuData | null> {
  const [restaurantRes, menuRes, promotionsRes] = await Promise.all([
    publicFetch(`/restaurants/${encodeURIComponent(id)}`, REVALIDATE_SECONDS),
    publicFetch(`/restaurants/${encodeURIComponent(id)}/menu`, REVALIDATE_SECONDS),
    publicFetch(`/restaurants/${encodeURIComponent(id)}/active-promotions`, REVALIDATE_SECONDS),
  ]);
  if (!restaurantRes.ok) return null;
  const restaurant: Restaurant = await restaurantRes.json();
  const menu: Product[] = menuRes.ok ? await menuRes.json() : [];
  const promotions: ActivePromotion[] = promotionsRes.ok
    ? await promotionsRes.json()
    : [];
  return { restaurant, menu: menu ?? [], promotions: promotions ?? [] };
}

export function restaurantMetadata(data: MenuData | null): Metadata {
  if (!data) return { title: "Restoran topilmadi — OnDex" };
  const r = data.restaurant;
  return {
    title: `${r.name} — OnDex`,
    description:
      `${r.name} menyusi — ${r.address || "Chust"}. ` +
      "Onlayn buyurtma bering, tez yetkazib berish.",
    // Bir restoran bir nechta manzildan ochilishi mumkin (eski ID havolasi)
    // — qidiruv tizimi uchun yagona kanonik manzil.
    alternates: { canonical: `${SITE_URL}${restaurantPath(r)}` },
  };
}

/// So'rov parametrlarini (masalan stol QR) yo'naltirishda saqlaydi.
export function withQuery(
  path: string,
  sp: Record<string, string | string[] | undefined>,
): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(sp)) {
    if (Array.isArray(v)) v.forEach((x) => q.append(k, x));
    else if (v !== undefined) q.append(k, v);
  }
  const s = q.toString();
  return s ? `${path}?${s}` : path;
}

export function RestaurantView({
  data,
  signedIn,
}: {
  data: MenuData;
  signedIn: boolean;
}) {
  const { restaurant, menu, promotions } = data;
  const jsonLd = {
    "@context": "https://schema.org",
    "@type": "Restaurant",
    name: restaurant.name,
    address: restaurant.address || undefined,
    url: `${SITE_URL}${restaurantPath(restaurant)}`,
  };
  return (
    <>
      <script
        type="application/ld+json"
        // eslint-disable-next-line react/no-danger -- JSON-LD; `<` ESCAPE
        // qilingan (safeJsonLdHtml) — restoran nomi/manzili restoran egasi
        // kiritadigan matn, xom JSON.stringify saqlangan XSS berardi.
        dangerouslySetInnerHTML={{ __html: safeJsonLdHtml(jsonLd) }}
      />
      <MenuShell
        restaurant={restaurant}
        menu={menu}
        promotions={promotions}
        signedIn={signedIn}
      />
    </>
  );
}
