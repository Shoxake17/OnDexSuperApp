"use client";

// Taom qo'shimchalarini tanlash oynasi (ONDEXECOSY-683). Menyuning
// mobil va kompyuter ko'rinishlari ikkalasi ham shu oynani ishlatadi.

import { useState } from "react";
import { X } from "lucide-react";

import {
  hasModifiers,
  lastLineOf,
  lineKey,
  modifierGroups,
  modifiersComplete,
  modifiersPrice,
  productQty,
} from "@/lib/cart-line";
import { formatSum } from "@/lib/format";
import type { ModifierGroup, Product } from "@/lib/types";

export function ModifierPicker({
  product,
  onClose,
  onConfirm,
}: {
  product: Product;
  onClose: () => void;
  onConfirm: (modifiers: string[]) => void;
}) {
  const [sel, setSel] = useState<Set<string>>(() => new Set());

  function toggle(g: ModifierGroup, id: string) {
    setSel((prev) => {
      const next = new Set(prev);
      if (next.delete(id)) return next;
      const inGroup = g.options.filter((o) => next.has(o.id));
      if ((g.max || 1) === 1) inGroup.forEach((o) => next.delete(o.id));
      else if (inGroup.length >= g.max) return prev;
      next.add(id);
      return next;
    });
  }

  const ids = [...sel];
  const price = product.price_tiyin + modifiersPrice(product, ids);
  const ok = modifiersComplete(product, sel);

  return (
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/50 sm:items-center"
      onClick={onClose}
      role="presentation"
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={product.name}
        className="max-h-[85vh] w-full max-w-md overflow-y-auto rounded-t-3xl bg-white p-5 dark:bg-[#1A1A1A] sm:rounded-3xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-start justify-between gap-3">
          <h2 className="text-lg font-bold">{product.name}</h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Yopish"
            className="rounded-full p-1.5 text-neutral-500 hover:bg-neutral-100 dark:hover:bg-neutral-800"
          >
            <X size={18} />
          </button>
        </div>

        {modifierGroups(product).map((g) => (
          <fieldset key={g.id} className="mt-4">
            <legend className="flex w-full justify-between text-sm font-semibold">
              <span>{g.name}</span>
              <span className="font-normal text-neutral-500">
                {g.min > 0 ? "Majburiy" : "Ixtiyoriy"}
                {g.max > 1 ? ` · ${g.max} tagacha` : ""}
              </span>
            </legend>
            {g.options.map((o) => (
              <label
                key={o.id}
                className={`mt-1 flex cursor-pointer items-center gap-3 rounded-xl px-2 py-2 hover:bg-neutral-50 dark:hover:bg-neutral-900 ${
                  o.available ? "" : "cursor-not-allowed opacity-50"
                }`}
              >
                <input
                  type={(g.max || 1) === 1 ? "radio" : "checkbox"}
                  name={g.id}
                  checked={sel.has(o.id)}
                  disabled={!o.available}
                  onChange={() => toggle(g, o.id)}
                  onClick={() => {
                    // Radio qayta bosilganda ham tanlov olinsin.
                    if ((g.max || 1) === 1 && sel.has(o.id)) toggle(g, o.id);
                  }}
                  className="h-4 w-4 accent-[#E53935]"
                />
                <span className="flex-1 text-sm">
                  {o.name}
                  {!o.available && " (tugagan)"}
                </span>
                {o.price_tiyin > 0 && (
                  <span className="text-sm text-neutral-500">+{formatSum(o.price_tiyin)}</span>
                )}
              </label>
            ))}
          </fieldset>
        ))}

        <button
          type="button"
          disabled={!ok}
          onClick={() => onConfirm(ids)}
          className="mt-5 flex h-12 w-full items-center justify-center rounded-2xl bg-brand text-[15px] font-bold text-white disabled:cursor-not-allowed disabled:opacity-50"
        >
          Qo&apos;shish · {formatSum(price)}
        </button>
      </div>
    </div>
  );
}

/**
 * Menyu kartochkasi uchun miqdor boshqaruvi: qo'shimchali taomda "+"
 * tanlov oynasini ochadi (variant tanlanmasdan savatga tushmaydi), "−"
 * shu taomning oxirgi qatorini kamaytiradi. Kartochkada — barcha
 * qatorlar yig'indisi.
 */
export function useProductQty(
  restaurantId: string,
  items: Record<string, number>,
  setQty: (restaurantId: string, key: string, qty: number) => void,
) {
  const [picking, setPicking] = useState<Product | null>(null);

  const qtyOf = (p: Product) => productQty(items, p.id);

  function change(p: Product, newQty: number) {
    if (!hasModifiers(p)) {
      setQty(restaurantId, p.id, newQty);
      return;
    }
    const cur = productQty(items, p.id);
    if (newQty > cur) {
      setPicking(p);
      return;
    }
    const last = lastLineOf(items, p.id);
    if (last) setQty(restaurantId, last, (items[last] ?? 0) - (cur - newQty));
  }

  const picker = picking ? (
    <ModifierPicker
      product={picking}
      onClose={() => setPicking(null)}
      onConfirm={(mods) => {
        const key = lineKey(picking.id, mods);
        setQty(restaurantId, key, (items[key] ?? 0) + 1);
        setPicking(null);
      }}
    />
  ) : null;

  return { qtyOf, change, picker };
}
