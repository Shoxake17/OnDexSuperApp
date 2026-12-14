"use client";

import { Search, ShoppingBasket, X } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useMemo, useRef, useState } from "react";
import { fullImageUrl } from "@/lib/images";
import { goBack } from "@/lib/nav";
import { categoryOf, computeProductDiscount } from "@/lib/promotions";
import { useFavorites } from "@/lib/use-favorites";
import type {
  ActivePromotion,
  Product,
  ProductSearchResult,
  Restaurant,
} from "@/lib/types";
import { useCart } from "@/lib/cart-context";
import { closedMessage } from "@/lib/restaurant-status";
import { useQuote } from "@/lib/use-quote";
import { useRestaurantOpenStatus } from "@/lib/use-restaurant-open-status";
import ProductCard from "./product-card";
import DiscountedTotal from "../../discounted-total";
import MobileSheet from "../../mobile-sheet";
import { BackButton } from "../../ui";
import { useProductQty } from "../../modifier-picker";

export default function MenuContent({
  restaurant,
  menu,
  promotions,
}: {
  restaurant: Restaurant;
  menu: Product[];
  promotions: ActivePromotion[];
}) {
  const router = useRouter();
  const cart = useCart();
  const [query, setQuery] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const { favoriteIds, onFavoriteChange } = useFavorites();
  const [activeCategory, setActiveCategory] = useState<string>("");

  const productsById = useMemo(
    () => new Map(menu.map((p) => [p.id, p])),
    [menu],
  );

  // ANIQ shu restoran savati — faol savat qaysi bo'lishidan QAT'I NAZAR.
  //
  // Avval bu yerda `cart.restaurantId === restaurant.id ? cart.items : {}`
  // turardi. Savatlar restoran bo'yicha ajratilgach (2026-09-04) bu xato
  // bo'lib qoldi: mijoz A da savat yig'ib, B ga o'tsa (faol savat B
  // bo'ladi), A menyusiga qaytganda hamma miqdor 0 ko'rinardi — savat
  // esa joyida turardi va pastdagi "Savatga o'tish" paneli ham
  // yo'qolardi.
  const cartItems = cart.itemsFor(restaurant.id);
  // Qo'shimchali taom — tanlov oynasi orqali (ONDEXECOSY-683).
  const productQtyCtl = useProductQty(restaurant.id, cartItems, cart.setQty);

  // Restoran HOZIR buyurtma qabul qiladimi — ish vaqti bilan, sahifa ochiq
  // tursa ham o'z vaqtida almashadi. Avval menyu buni umuman tekshirmasdi:
  // yopiq restoranda ham savat to'lib, rad javobi faqat oxirida kelardi.
  const { status: openStatus, now } = useRestaurantOpenStatus(restaurant);
  const orderable = openStatus.open;

  // _applyPromotions bilan bir xil: order-wide/turkum darajasidagi
  // aksiyalarni oldindan hisoblab qo'yamiz (har bir kartochkada qayta
  // hisoblamaslik uchun).
  const { promotedProductIds, promotedCategories, orderWidePromo } =
    useMemo(() => {
      const productIds = new Set<string>();
      const categories = new Set<string>();
      let orderWide = false;
      for (const p of promotions) {
        if (p.applies_to_orders) orderWide = true;
        if (p.applies_to_products) {
          for (const id of p.target_product_ids ?? []) productIds.add(id);
        }
        if (p.applies_to_categories) {
          for (const c of p.target_categories ?? []) categories.add(c);
        }
      }
      return {
        promotedProductIds: productIds,
        promotedCategories: categories,
        orderWidePromo: orderWide,
      };
    }, [promotions]);

  // Qidiruv endi FAQAT ikonka bosilganda ochiladigan overlay ichida
  // ishlaydi (Bosh sahifa bilan bir xil naqsh) — asosiy sahifa har doim
  // to'liq, filtrlanmagan menyuni ko'rsatadi.
  const localResults = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return [];
    return menu.filter((p) => p.name.toLowerCase().includes(q));
  }, [menu, query]);

  // ┌─ MeiliSearch — LOKAL FILTRNI ALMASHTIRADI, YO'QOTMAYDI ────────────┐
  // `GET /products/search` global (barcha restoranlar bo'yicha) va endi
  // MeiliSearch orqali xato-kechiruvchan ("mohito" yozilsa "Moxito" ham
  // topiladi). Natija shu restoranga tegishlilarigacha toraytiriladi.
  //
  // `localResults` — `menu` propidan bir zumda hisoblanadi, tarmoqqa
  // chiqmaydi. Shuning uchun natija HAR SAFAR shu bilan boshlanadi,
  // so'ngra (300ms kutib, yozish to'xtaganda) tarmoq javobi kelsa unga
  // ALMASHADI. So'rov muvaffaqiyatsiz bo'lsa `remoteResults` `null`
  // holicha qoladi va lokal filtr ko'rinishda qolaveradi.
  // └────────────────────────────────────────────────────────────────────┘
  const [remoteResults, setRemoteResults] = useState<
    ProductSearchResult[] | null
  >(null);

  useEffect(() => {
    setRemoteResults(null);
    const q = query.trim();
    if (!q) return;
    let cancelled = false;
    const timer = setTimeout(async () => {
      try {
        const res = await fetch(
          `/api/proxy/products/search?q=${encodeURIComponent(q)}`,
        );
        if (!res.ok || cancelled) return;
        const list = ((await res.json()) ?? []) as ProductSearchResult[];
        if (cancelled) return;
        setRemoteResults(
          list.filter((p) => p.restaurant_id === restaurant.id),
        );
      } catch {
        // Tarmoq xatosi — jim qolamiz, `localResults` ko'rinishda qoladi.
      }
    }, 300);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [query, restaurant.id]);

  const searchResults = remoteResults ?? localResults;

  const categories = useMemo(() => {
    const list: string[] = [];
    for (const p of menu) {
      const c = categoryOf(p);
      if (!list.includes(c)) list.push(c);
    }
    return list.length > 0 ? list : ["Menyu"];
  }, [menu]);

  // Skroll-kuzatuv (scroll-spy): foydalanuvchi qaysi turkum bo'limida
  // turganini AVTOMATIK aniqlab, mos chipni belgilaydi. Avval chiplarda
  // umuman faol holat yo'q edi — bosilganda ham qaysi biri tanlangani
  // bilinmasdi. Kuzatuv MobileSheet ichidagi skroll konteyneriga
  // nisbatan ishlaydi (sahifaning o'zi emas — 79-bandga qarang).
  const chipsRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const sections = categories
      .map((c) => document.getElementById(`cat-${encodeURIComponent(c)}`))
      .filter((el): el is HTMLElement => el !== null);
    if (sections.length === 0) return;

    const scroller = sections[0].closest(".overflow-y-auto");
    if (!scroller) return;

    // `IntersectionObserver` ATAYLAB ishlatilmadi: bir vaqtda BIR NECHTA
    // bo'lim kuzatuv oynasini kesib turishi mumkin (uzun bo'lim tugab,
    // keyingisi boshlanayotgan payt) va qaysi biri "joriy" ekanini
    // ishonchli aniqlab bo'lmaydi — natijada chip noto'g'ri turkumda
    // qotib qolardi. Bu yerda oddiy va aniq qoida ishlatiladi:
    // sarlavha ostidagi chiziqdan YUQORIDA boshlangan ENG OXIRGI bo'lim
    // — joriy bo'lim.
    const HEADER_LINE = 140;
    let raf = 0;
    const update = () => {
      raf = 0;
      let current = sections[0];
      for (const s of sections) {
        if (s.getBoundingClientRect().top <= HEADER_LINE) current = s;
        else break;
      }
      // Eng pastga yetganda — MAJBURAN oxirgi turkum. Sababi: oxirgi
      // bo'lim ekrandan qisqa bo'lsa, uning tepasi HEADER_LINE'dan
      // yuqoriga HECH QACHON chiqmaydi (sahifa bundan ortiq surilmaydi)
      // va chip oldingi turkumda qotib qolardi — aynan shu holat
      // qurilmada o'lchab topildi (Fast Food top=161 > 140).
      if (
        scroller.scrollTop + scroller.clientHeight >=
        scroller.scrollHeight - 4
      ) {
        current = sections[sections.length - 1];
      }
      setActiveCategory(decodeURIComponent(current.id.replace(/^cat-/, "")));
    };
    const onScroll = () => {
      if (!raf) raf = requestAnimationFrame(update);
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    update(); // boshlang'ich holat — foydalanuvchi skroll qilmasa ham
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      if (raf) cancelAnimationFrame(raf);
    };
  }, [categories]);

  // Faol chip ko'rinish maydonidan chiqib ketmasligi uchun — gorizontal
  // ro'yxatni avtomatik suramiz.
  //
  // MUHIM: `scrollIntoView` ISHLATILMAYDI — u BARCHA skroll qiluvchi
  // ota-elementlarni, jumladan VERTIKAL konteynerni ham suradi va
  // foydalanuvchining barmoq bilan skroll qilishiga xalaqit berardi
  // ("scroll qilib pastga-tepaga tushib chiqsa swipe bo'lmayapti").
  // Buning o'rniga FAQAT gorizontal konteynerning `scrollLeft`i
  // o'zgartiriladi — vertikal skrollga umuman tegilmaydi.
  useEffect(() => {
    const box = chipsRef.current;
    if (!activeCategory || !box) return;
    const el = box.querySelector<HTMLElement>(
      `[data-cat="${CSS.escape(activeCategory)}"]`,
    );
    if (!el) return;
    const target = el.offsetLeft - (box.clientWidth - el.clientWidth) / 2;
    box.scrollTo({ left: Math.max(0, target), behavior: "smooth" });
  }, [activeCategory]);

  const totalItems = Object.values(cartItems).reduce((a, b) => a + b, 0);

  const { totalTiyin: displayTotal, subtotalTiyin } = useQuote(
    restaurant.id,
    cartItems,
    productsById,
    promotions,
  );

  function renderProductCard(p: Product) {
    const discount = computeProductDiscount(p, promotions, subtotalTiyin);
    const promoted =
      orderWidePromo ||
      discount !== null ||
      promotedProductIds.has(p.id) ||
      promotedCategories.has(categoryOf(p));
    const qty = productQtyCtl.qtyOf(p);
    return (
      <ProductCard
        key={p.id}
        product={p}
        qty={qty}
        promoted={promoted}
        discount={discount}
        favorited={favoriteIds.has(p.id)}
        onAdd={() => productQtyCtl.change(p, qty + 1)}
        onRemove={() => productQtyCtl.change(p, qty - 1)}
        onQtyChange={(newQty) => productQtyCtl.change(p, newQty)}
        onFavoriteChange={onFavoriteChange}
        orderable={orderable}
      />
    );
  }

  return (
    <MobileSheet className="pb-24">
      {productQtyCtl.picker}
      <div className="sticky top-0 z-10 border-b border-neutral-200 bg-white/95 px-4 pb-3 pt-2.5 backdrop-blur-sm dark:border-neutral-800 dark:bg-[#1A1A1A]/95 md:dark:bg-[#121212]/95">
        <div className="flex items-center gap-2">
          <BackButton onClick={() => goBack(() => router.push("/"))} />
          {/* Logo + nom O'RTADA — chap/o'ngdagi tugmalar bir xil
              kenglikda bo'lgani uchun markaz aniq to'g'ri keladi. */}
          <div className="flex min-w-0 flex-1 items-center justify-center gap-2">
            {restaurant.logo_url && (
              // eslint-disable-next-line @next/next/no-img-element
              <img
                src={fullImageUrl(restaurant.logo_url)}
                alt=""
                className="h-7 w-7 shrink-0 rounded-md object-cover"
              />
            )}
            <h1 className="truncate text-lg font-bold">{restaurant.name}</h1>
          </div>
          <button
            type="button"
            onClick={() => setSearchOpen(true)}
            className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-600 active:bg-neutral-200 dark:text-neutral-300 dark:active:bg-neutral-700"
            aria-label="Qidirish"
          >
            <Search size={22} />
          </button>
        </div>
        {categories.length > 1 && (
          <div
            ref={chipsRef}
            className="no-scrollbar mt-2.5 flex gap-2 overflow-x-auto pb-0.5"
          >
            {categories.map((c) => {
              const active = c === activeCategory;
              return (
                <a
                  key={c}
                  data-cat={c}
                  href={`#cat-${encodeURIComponent(c)}`}
                  onClick={() => setActiveCategory(c)}
                  className={`shrink-0 rounded-full border px-3 py-1.5 text-sm transition-colors ${
                    active
                      ? "border-brand bg-brand font-semibold text-white"
                      : "border-neutral-200 dark:border-neutral-700"
                  }`}
                >
                  {c}
                </a>
              );
            })}
          </div>
        )}
      </div>

      {!orderable && (
        <div
          role="status"
          className="mx-4 mt-3 rounded-2xl border border-amber-300 bg-amber-50 px-4 py-3 dark:border-amber-800 dark:bg-amber-950/40"
        >
          <p className="text-sm font-bold text-amber-800 dark:text-amber-300">
            {closedMessage(openStatus, now)}
          </p>
          <p className="mt-0.5 text-[13px] text-amber-900/80 dark:text-amber-200/80">
            {"Menyuni ko'rishingiz mumkin — buyurtma restoran ochilgach qabul qilinadi."}
          </p>
        </div>
      )}

      {categories.map((c) => {
        const items = menu.filter((p) => categoryOf(p) === c);
        if (items.length === 0) return null;
        return (
          <section key={c} id={`cat-${encodeURIComponent(c)}`} className="px-4">
            <h2 className="pb-2 pt-5 text-lg font-bold">{c}</h2>
            <div className="grid grid-cols-2 gap-x-3.5 gap-y-5">
              {items.map(renderProductCard)}
            </div>
          </section>
        );
      })}

      {totalItems > 0 && (
        <Link
          href="/cart"
          // Savat sahifasi FAOL savatni ko'rsatadi — shuning uchun
          // o'tishdan oldin faol savat aynan shu restoranga o'tkaziladi.
          // Busiz mijoz A menyusidan savatga kirib, B restorani
          // taomlarini ko'rardi (savatlar ajratilgandan keyingi holat).
          onClick={() => cart.setActive(restaurant.id)}
          // Balandligi umumiy tugmalar bilan bir xil (52px), lekin shakli
          // ATAYLAB dumaloq/suzuvchi — bu to'liq kenglikdagi asosiy
          // tugma emas, shuning uchun AppButton ishlatilmaydi.
          className="fixed bottom-5 right-5 flex h-[52px] items-center gap-3 rounded-full bg-brand px-6 font-bold text-white shadow-lg"
        >
          <DiscountedTotal
            totalTiyin={displayTotal}
            subtotalTiyin={subtotalTiyin}
            className="font-bold"
          />
          <span className="relative">
            <ShoppingBasket size={22} />
            <span className="absolute -right-2 -top-2 flex h-4 min-w-4 items-center justify-center rounded-full bg-black px-1 text-[10px] font-bold text-white">
              {totalItems}
            </span>
          </span>
        </Link>
      )}

      {/* Qidiruv oynasi ham qolgan sahifalar kabi "karta" ko'rinishida:
          orqa fon + yuqori burchaklari dumaloqlangan panel. */}
      {searchOpen && (
        <div className="fixed inset-0 z-50 flex flex-col bg-neutral-200 pt-1 dark:bg-[#121212]">
          <div className="mx-auto flex min-h-0 w-full max-w-2xl flex-1 flex-col overflow-hidden rounded-t-[20px] bg-white dark:bg-[#1A1A1A]">
            <div className="safe-top flex items-center gap-2 px-4 pb-3">
              <div className="flex flex-1 items-center gap-2 rounded-xl border border-neutral-200 bg-neutral-50 px-3 dark:border-neutral-700 dark:bg-neutral-800">
                <Search size={20} className="shrink-0 text-neutral-400" />
                {/* eslint-disable-next-line jsx-a11y/no-autofocus -- qidiruv oynasi ATAYLAB ochilganda klaviatura darhol tayyor bo'lishi kerak */}
                <input
                  autoFocus
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  placeholder="Taom qidirish..."
                  className="w-full bg-transparent py-2.5 text-base outline-hidden"
                />
              </div>
              <button
                onClick={() => {
                  setSearchOpen(false);
                  setQuery("");
                }}
                className="flex h-10 w-10 shrink-0 items-center justify-center rounded-full text-neutral-600 active:bg-neutral-200 dark:text-neutral-300 dark:active:bg-neutral-700"
                aria-label="Yopish"
              >
                <X size={22} />
              </button>
            </div>
            <div className="min-h-0 flex-1 overflow-y-auto px-4 py-5">
              {searchResults.length === 0 ? (
                <p className="py-10 text-center text-neutral-500">
                  {query ? "Mos taom topilmadi" : "Taom nomini yozing"}
                </p>
              ) : (
                <div className="grid grid-cols-2 gap-x-3.5 gap-y-5">
                  {searchResults.map(renderProductCard)}
                </div>
              )}
            </div>
          </div>
        </div>
      )}
    </MobileSheet>
  );
}
