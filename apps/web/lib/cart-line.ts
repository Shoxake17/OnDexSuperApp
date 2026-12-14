// Taom qo'shimchalari (ONDEXECOSY-683) — savat qatori kaliti.
//
// Bir taom turli qo'shimchalar bilan alohida qatorlar bo'ladi: kalit
// qo'shimchasiz taomda mahsulot ID'si, aks holda `ID#variant1,variant2`
// (variantlar tartiblangan). Qoida Flutter ilovalaridagi bilan bir xil
// (`packages/ondex_menu/lib/src/modifiers.dart`). Narx HAR DOIM serverda
// hisoblanadi — bu yerdagi hisob faqat taxmin.

import type { ModifierGroup, Product } from "./types";

const SEP = "#";

export function lineKey(productId: string, modifiers: Iterable<string>): string {
  const m = [...new Set([...modifiers].filter(Boolean))].sort();
  return m.length === 0 ? productId : `${productId}${SEP}${m.join(",")}`;
}

export function lineProductId(key: string): string {
  return key.split(SEP)[0];
}

export function lineModifiers(key: string): string[] {
  const i = key.indexOf(SEP);
  if (i < 0) return [];
  return key
    .slice(i + 1)
    .split(",")
    .filter(Boolean);
}

/** Serverga yuboriladigan qatorlar (`catalog.ItemRequest`). */
export function toRequestItems(items: Record<string, number>) {
  return Object.entries(items)
    .filter(([, qty]) => qty > 0)
    .map(([key, qty]) => {
      const modifiers = lineModifiers(key);
      return modifiers.length > 0
        ? { product_id: lineProductId(key), qty, modifiers }
        : { product_id: lineProductId(key), qty };
    });
}

export function modifierGroups(p: Product | undefined): ModifierGroup[] {
  return Array.isArray(p?.modifiers) ? p.modifiers : [];
}

export function hasModifiers(p: Product | undefined): boolean {
  return modifierGroups(p).length > 0;
}

function chosen(p: Product | undefined, ids: string[]) {
  const want = new Set(ids);
  return modifierGroups(p).flatMap((g) => g.options.filter((o) => want.has(o.id)));
}

export function modifiersPrice(p: Product | undefined, ids: string[]): number {
  return chosen(p, ids).reduce((s, o) => s + (o.price_tiyin || 0), 0);
}

export function modifiersLabel(p: Product | undefined, ids: string[]): string {
  return chosen(p, ids)
    .map((o) => o.name)
    .join(", ");
}

export function modifiersComplete(p: Product, ids: Set<string>): boolean {
  return modifierGroups(p).every(
    (g) => g.options.filter((o) => ids.has(o.id)).length >= (g.min || 0),
  );
}

/** Taomning savatdagi JAMI soni (barcha qatorlari). */
export function productQty(items: Record<string, number>, productId: string): number {
  let n = 0;
  for (const [k, q] of Object.entries(items)) if (lineProductId(k) === productId) n += q;
  return n;
}

/** Shu taomning oxirgi qatori ("−" qo'shimchali taomda). */
export function lastLineOf(items: Record<string, number>, productId: string): string | null {
  const keys = Object.keys(items).filter((k) => lineProductId(k) === productId && items[k] > 0);
  return keys.length > 0 ? keys[keys.length - 1] : null;
}

export type LineProduct = Product & { modifiers_label: string };

/**
 * Qator uchun mahsulot: narxlariga tanlangan qo'shimchalar qo'shilgan
 * (server ham qator narxini aynan shunday hisoblaydi — aksiya foizi
 * qo'shimchalarga ham tushadi).
 */
export function lineProduct(
  productsById: Map<string, Product>,
  key: string,
): LineProduct | undefined {
  const p = productsById.get(lineProductId(key));
  if (!p) return undefined;
  const ids = lineModifiers(key);
  const add = modifiersPrice(p, ids);
  return {
    ...p,
    price_tiyin: p.price_tiyin + add,
    discount_price_tiyin: p.discount_price_tiyin > 0 ? p.discount_price_tiyin + add : 0,
    modifiers_label: modifiersLabel(p, ids),
  };
}
