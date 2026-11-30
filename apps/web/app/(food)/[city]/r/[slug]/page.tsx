// Restoran sahifasi — kanonik manzil /{shahar}/r/{slug}-{id}
// (WEB-SLUG, ONDEXECOSY-565). Restoran ID bo'yicha topiladi; shahar yoki
// slug eskirgan/noto'g'ri bo'lsa to'g'ri manzilga 308.

import type { Metadata } from "next";
import { notFound, permanentRedirect } from "next/navigation";
import { getSessionToken } from "@/lib/session";
import {
  CITY_SEGMENTS,
  idFromSlug,
  restaurantPath,
} from "@/lib/restaurant-url";
import {
  getMenuData,
  restaurantMetadata,
  RestaurantView,
  withQuery,
} from "../../../restaurants/[id]/restaurant-view";

type Params = Promise<{ city: string; slug: string }>;

function idOf(city: string, slug: string): string | null {
  if (!CITY_SEGMENTS.has(city)) return null;
  return idFromSlug(slug);
}

export async function generateMetadata({
  params,
}: {
  params: Params;
}): Promise<Metadata> {
  const { city, slug } = await params;
  const id = idOf(city, slug);
  if (!id) return restaurantMetadata(null);
  return restaurantMetadata(await getMenuData(id).catch(() => null));
}

export default async function RestaurantPage({
  params,
  searchParams,
}: {
  params: Params;
  searchParams: Promise<Record<string, string | string[] | undefined>>;
}) {
  const [{ city, slug }, sp] = await Promise.all([params, searchParams]);
  const id = idOf(city, slug);
  if (!id) notFound();
  const [data, signedIn] = await Promise.all([
    getMenuData(id).catch(() => null),
    getSessionToken().then(Boolean),
  ]);
  if (!data) notFound();
  const canonical = restaurantPath(data.restaurant);
  if (`/${city}/r/${slug}` !== canonical) {
    permanentRedirect(withQuery(canonical, sp));
  }
  return <RestaurantView data={data} signedIn={signedIn} />;
}
