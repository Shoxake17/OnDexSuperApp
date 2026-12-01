import { test, expect } from '@playwright/test';
import {
    citySegment,
    idFromSlug,
    restaurantPath,
    slugify,
} from '../lib/restaurant-url';

// WEB-SLUG (ONDEXECOSY-565): /{shahar}/r/{slug}-{id}. Brauzersiz — sof
// funksiyalar. Eng muhim qoida: ID har doim slug'dan qayta olinadi.

test.describe('restoran havolasi', () => {
    test('slugify: o\'zbek, kirill, belgilar', () => {
        expect(slugify('Book Cafe')).toBe('book-cafe');
        expect(slugify("Hardee's")).toBe('hardees');
        expect(slugify('Oʻzbegim G‘ijduvon')).toBe('ozbegim-gijduvon');
        expect(slugify('Чайхана Райхон')).toBe('chayxana-rayxon');
        expect(slugify('Кафе Ўзбегим')).toBe('kafe-ozbegim');
        expect(slugify('Pizza & Burger №1!!')).toBe('pizza-and-burger-no1');
        expect(slugify('Café Olé')).toBe('cafe-ole');
        expect(slugify('Кофейня Ёлка')).toBe('kofeynya-yolka');
        expect(slugify('   ')).toBe('restoran');
        expect(slugify('✨🍕')).toBe('restoran');
        expect(slugify('a'.repeat(100)).length).toBeLessThanOrEqual(60);
        expect(slugify('ab-'.repeat(40))).not.toMatch(/-$/);
    });

    test('shahar: koordinatadan, tashqarida "uz"', () => {
        expect(citySegment(41.2227, 69.3255)).toBe('tashkent');
        expect(citySegment(40.9969, 71.2301)).toBe('chust');
        expect(citySegment(39.65, 66.96)).toBe('uz'); // Samarqand — xizmat yo'q
        expect(citySegment(undefined, undefined)).toBe('uz');
    });

    test('kanonik yo\'l va ID qayta olinadi', () => {
        const r = { id: 'bdb543b851659709', name: 'Book Cafe', lat: 41.2227, lng: 69.3255 };
        const p = restaurantPath(r);
        expect(p).toBe('/tashkent/r/book-cafe-bdb543b851659709');
        expect(idFromSlug(p.split('/').pop()!)).toBe(r.id);
        // nomda tire bo'lsa ham ID — oxirgi bo'lak
        const r2 = { ...r, name: 'Rayhon - Chust - 2' };
        expect(idFromSlug(restaurantPath(r2).split('/').pop()!)).toBe(r.id);
    });

    test('idFromSlug: yaroqsiz kirish', () => {
        expect(idFromSlug('book-cafe-')).toBeNull();
        expect(idFromSlug('book-cafe-%E0%A4%A')).toBeNull(); // buzuq %-kod
        expect(idFromSlug('x-../../etc')).toBeNull();
        expect(idFromSlug('demo-restoran-r1')).toBe('r1'); // CI seed'dagi qisqa ID
        expect(idFromSlug('x-' + 'a'.repeat(65))).toBeNull(); // juda uzun
        expect(idFromSlug('bdb543b851659709')).toBe('bdb543b851659709'); // faqat ID
    });
});
