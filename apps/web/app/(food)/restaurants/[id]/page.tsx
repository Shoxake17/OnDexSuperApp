// Eski havola: /restaurants/{id} -> kanonik /{shahar}/r/{slug}-{id} (308).
// Ilgari ulashilgan havolalar, sevimlilar/qidiruv (faqat ID biladi) va
// stol QR oqimi shu yerdan o'tadi — so'rov parametrlari saqlanadi.
// (WEB-SLUG, ONDEXECOSY-565)

import { notFound, permanentRedirect } from "next/navigation";
import { restaurantPath } from "@/lib/restaurant-url";
import { getMenuData, withQuery } from "./restaurant-view";

export default async function LegacyRestaurantPage({
  params,
  searchParams,
}: {
  params: Promise<{ id: string }>;
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const [{ id }, sp] = await Promise.all([params, searchParams]);
  const data = await getMenuData(id).catch(() => null);
  if (!data) notFound();
  permanentRedirect(withQuery(restaurantPath(data.restaurant), sp));
}
