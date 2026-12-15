package kassa

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"

	"chustapp/internal/modules/kassa/poster"
)

// ┌─ OnDex ASOSIY MENYU (ONDEXECOSY-675) ────────────────────────────────┐
// Egasi qarori (2026-12-14): restoran menyuni OnDex'da boshqarsa, Poster
// unga ergashadi; Poster'dagi tahrir qaytariladi. Har avtomatik sinxronda:
//  1. Poster'da yangi paydo bo'lgan (hali bog'lanmagan) taom: OnDex'da shu
//     nomli taom bo'lsa bog'lanadi (OnDex qiymati qoladi), bo'lmasa OnDex'ga
//     BIR MARTA import qilinadi.
//  2. Har OnDex taomi: bog'lanmagan bo'lsa Poster'da yaratiladi (mavjud
//     emas taom yaratilmaydi); bog'langan bo'lsa nom/kategoriya/narx/
//     ko'rinish Poster'dagidan farq qilsa Poster yangilanadi. Poster'da
//     o'chirilgan bog'langan taom qayta yaratiladi.
//  3. Poster'da hech narsa O'CHIRILMAYDI - faqat yashiriladi.
// Bir aylanishda ko'pi bilan maxPosterWrites yozuv (qolgani keyingisida).
// Boshqa filiallarning narxi/ko'rinishi saqlanadi (faqat ulangan filial).
// └──────────────────────────────────────────────────────────────────────┘

const maxPosterWrites = 50

// SetMenuMaster — panel: menyu qayerda boshqariladi.
func (s *Service) SetMenuMaster(ctx context.Context, restaurantID, master string) error {
	if master != MenuMasterPoster && master != MenuMasterOnDex {
		return ErrInvalid
	}
	err := s.d.Store.SetMenuMaster(ctx, restaurantID, ProviderPoster, master)
	if errors.Is(err, ErrNotFound) {
		return ErrNotConnected
	}
	return err
}

// SetStockSync — panel: tovar (va ixtiyoriy tex.karta ingredienti) qoldig'i
// tugasa taom avtomatik "mavjud emas". techCards faqat on bilan birga.
func (s *Service) SetStockSync(ctx context.Context, restaurantID string, on, techCards bool) error {
	err := s.d.Store.SetStockSync(ctx, restaurantID, ProviderPoster, on, on && techCards)
	if errors.Is(err, ErrNotFound) {
		return ErrNotConnected
	}
	return err
}

// SetCashByCashier — panel: naqd buyurtma chekini kassir yopadi (fiskal chek
// kassa terminalida), OnDex uni naqd to'lov bilan yopmaydi.
func (s *Service) SetCashByCashier(ctx context.Context, restaurantID string, on bool) error {
	err := s.d.Store.SetCashByCashier(ctx, restaurantID, ProviderPoster, on)
	if errors.Is(err, ErrNotFound) {
		return ErrNotConnected
	}
	return err
}

func normName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// menuWriter — bitta sinxron aylanishidagi Poster yozuvchisi (kategoriya va
// stansiya keshi, yozuvlar chegarasi).
type menuWriter struct {
	cl       *poster.Client
	spotID   string
	spots    []string
	cats     map[string]string // nom (kichik harf) -> ID
	workshop *string
	writes   int
}

func (w *menuWriter) category(ctx context.Context, name string) (string, error) {
	if w.cats == nil {
		list, err := w.cl.Categories(ctx)
		if err != nil {
			return "", err
		}
		w.cats = map[string]string{}
		for _, c := range list {
			if _, dup := w.cats[normName(c.Name)]; !dup {
				w.cats[normName(c.Name)] = string(c.ID)
			}
		}
	}
	if id, ok := w.cats[normName(name)]; ok {
		return id, nil
	}
	id, err := w.cl.CreateCategory(ctx, strings.TrimSpace(name))
	if err != nil {
		return "", err
	}
	w.writes++
	w.cats[normName(name)] = id
	return id, nil
}

func (w *menuWriter) defaultWorkshop(ctx context.Context) (string, error) {
	if w.workshop == nil {
		id, err := w.cl.FirstWorkshop(ctx)
		if err != nil {
			return "", err
		}
		w.workshop = &id
	}
	return *w.workshop, nil
}

// applyOnDexMaster — OnDex asosiy rejimidagi sinxron (yuqoridagi izoh).
func (s *Service) applyOnDexMaster(ctx context.Context, cl *poster.Client, conn *Connection, products []poster.Product) (*SyncResult, error) {
	rid := conn.RestaurantID
	known, err := s.d.Store.ProductMap(ctx, rid, ProviderPoster)
	if err != nil {
		return nil, err
	}
	photos, err := s.d.Store.Photos(ctx, rid, ProviderPoster)
	if err != nil {
		return nil, err
	}
	res := &SyncResult{}
	byExt := map[string]poster.Product{}
	for _, p := range products {
		byExt[string(p.ID)] = p
	}

	if known, err = s.importNewPoster(ctx, conn, products, known, photos, res); err != nil {
		return nil, err
	}

	// 2. OnDex -> Poster.
	ondex, err := s.d.Menu.List(ctx, rid)
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, p := range products {
		live[string(p.ID)] = true
		for _, m := range p.Modifications {
			live[string(p.ID)+poster.VariantSep+string(m.ID)] = true
		}
	}
	rev := map[string]string{} // OnDex ID -> Poster'da MAVJUD tashqi ID
	for ext, pid := range known {
		if live[ext] {
			rev[pid] = ext
		}
	}
	mappedNames := map[string]bool{}
	for _, p := range ondex {
		if rev[p.ID] != "" {
			mappedNames[normName(p.Name)] = true
		}
	}
	spots, err := cl.Spots(ctx)
	if err != nil {
		return nil, mapPosterErr(err)
	}
	w := &menuWriter{cl: cl, spotID: conn.SpotID}
	for _, sp := range spots {
		w.spots = append(w.spots, sp.ID)
	}
	for _, p := range ondex {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if w.writes >= maxPosterWrites {
			break // qolgani keyingi aylanishda
		}
		ext := rev[p.ID]
		if ext == "" {
			if !p.Available {
				continue
			}
			if mappedNames[normName(p.Name)] {
				res.Duplicates++ // bir xil nomli boshqa taom allaqachon Poster'da
				continue
			}
			s.createInPoster(ctx, w, rid, p, res)
			mappedNames[normName(p.Name)] = true
			continue
		}
		if _, mod := poster.SplitExternal(ext); mod > 0 {
			// Variant narxi Poster mahsuloti ichida (modifications) - OnDex'dan
			// yozilmaydi; variant Poster'da boshqariladi.
			res.Unchanged++
			continue
		}
		s.updateInPoster(ctx, w, p, byExt[ext], res)
	}
	return res, nil
}

// importNewPoster — Poster'da yangi (bog'lanmagan) taomlar: bog'lash yoki
// OnDex'ga bir martalik import. Yangilangan bog'lanishlar xaritasini qaytaradi.
func (s *Service) importNewPoster(ctx context.Context, conn *Connection, products []poster.Product,
	known map[string]string, photos map[string]Photo, res *SyncResult) (map[string]string, error) {
	rid := conn.RestaurantID
	items, skipped := flattenItems(products, conn.SpotID)
	res.Skipped += skipped
	for _, it := range items {
		if _, has := known[it.ExternalID]; has {
			continue
		}
		// OnDex'da shu nomli taom allaqachon BOSHQA Poster taomiga bog'langan
		// bo'lsa (Poster'da qo'lda dublikat qilingan) - import qilinmaydi.
		if cur, err := s.d.Menu.FindByName(ctx, rid, it.Name); err == nil && isMapped(known, cur.ID) {
			res.Duplicates++
			continue
		}
		linked, err := s.linkExisting(ctx, rid, it, known)
		if err != nil {
			return nil, err
		}
		if linked != "" {
			known[it.ExternalID] = linked // OnDex qiymati 2-qadamda Poster'ga yoziladi
			continue
		}
		if err := s.upsert(ctx, rid, it, known, photos[it.ExternalID], res); err != nil {
			return nil, err
		}
		if known, err = s.d.Store.ProductMap(ctx, rid, ProviderPoster); err != nil {
			return nil, err
		}
	}
	return known, nil
}

func (s *Service) createInPoster(ctx context.Context, w *menuWriter, rid string, p CatalogProduct, res *SyncResult) {
	write := ProductWriteFor(p, w.spotID, w.spots, nil, nil)
	var err error
	if write.CategoryID, err = w.category(ctx, catName(p.Category)); err == nil {
		write.Workshop, err = w.defaultWorkshop(ctx)
	}
	var ext string
	if err == nil {
		ext, err = w.cl.CreateProduct(ctx, write)
		w.writes++
	}
	if err == nil {
		err = s.d.Store.SaveProductMap(ctx, rid, ProviderPoster, ext, p.ID)
	}
	if err != nil {
		res.PosterErrors++
		slog.Warn("kassa: taom Poster'da yaratilmadi", "restaurant", rid, "product", p.ID, "err", err)
		return
	}
	res.PosterCreated++
	slog.Info("kassa: taom Poster'da yaratildi", "restaurant", rid, "product", p.ID, "poster_product", ext)
}

func (s *Service) updateInPoster(ctx context.Context, w *menuWriter, p CatalogProduct, cur poster.Product, res *SyncResult) {
	price, visible, _ := cur.PriceAt(w.spotID)
	visible = visible && string(cur.Hidden) != "1"
	if strings.TrimSpace(cur.Name) == strings.TrimSpace(p.Name) && normName(cur.CategoryName) == normName(catName(p.Category)) &&
		price == p.PriceTiyin && visible == p.Available {
		res.Unchanged++
		return
	}
	prices, vis := cur.SpotState()
	write := ProductWriteFor(p, w.spotID, w.spots, prices, vis)
	write.ID, write.Workshop = string(cur.ID), string(cur.Workshop)
	var err error
	if write.Workshop == "" || write.Workshop == "0" {
		write.Workshop, err = w.defaultWorkshop(ctx)
	}
	if err == nil {
		write.CategoryID, err = w.category(ctx, catName(p.Category))
	}
	if err == nil {
		err = w.cl.UpdateProduct(ctx, write)
		w.writes++
	}
	if err != nil {
		res.PosterErrors++
		slog.Warn("kassa: taom Poster'da yangilanmadi", "product", p.ID, "poster_product", string(cur.ID), "err", err)
		return
	}
	res.PosterUpdated++
	slog.Info("kassa: taom Poster'da OnDex bo'yicha yangilandi", "product", p.ID, "poster_product", string(cur.ID))
}

func isMapped(known map[string]string, pid string) bool {
	for _, v := range known {
		if v == pid {
			return true
		}
	}
	return false
}

func catName(c string) string {
	if c = strings.TrimSpace(c); c == "" {
		return "Boshqa"
	}
	return c
}

// ProductWriteFor — OnDex taomi -> Poster yozuvi. Ulangan filialda OnDex
// narxi va mavjudligi; boshqa filiallar avvalgi qiymatida (yangi taomda -
// shu narx, yashirin).
func ProductWriteFor(p CatalogProduct, spotID string, spots []string, prices map[string]int64, vis map[string]bool) poster.ProductWrite {
	w := poster.ProductWrite{Name: strings.TrimSpace(p.Name), Price: map[string]int64{}, Visible: map[string]bool{}}
	for _, sp := range spots {
		if v, ok := prices[sp]; ok {
			w.Price[sp], w.Visible[sp] = v, vis[sp]
		} else {
			w.Price[sp], w.Visible[sp] = p.PriceTiyin, false
		}
	}
	w.Price[spotID], w.Visible[spotID] = p.PriceTiyin, p.Available
	return w
}

// markUnlinked (ONDEXECOSY-682) — sotuvdagi, Poster'ga bog'lanmagan OnDex
// taomlarini sanaydi (panelda ogohlantirish). Xato sinxronni to'xtatmaydi.
func (s *Service) markUnlinked(ctx context.Context, restaurantID string, res *SyncResult) {
	known, err := s.d.Store.ProductMap(ctx, restaurantID, ProviderPoster)
	if err != nil {
		return
	}
	linked := map[string]bool{}
	for _, pid := range known {
		linked[pid] = true
	}
	list, err := s.d.Menu.List(ctx, restaurantID)
	if err != nil {
		slog.Warn("kassa: OnDex menyusi o'qilmadi", "restaurant", restaurantID, "err", err)
		return
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	for _, p := range list {
		if !p.Available || linked[p.ID] {
			continue
		}
		res.Unlinked++
		if len(res.UnlinkedNames) < 20 {
			res.UnlinkedNames = append(res.UnlinkedNames, p.Name)
		}
	}
}
