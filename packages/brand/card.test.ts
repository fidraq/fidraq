import { describe, expect, test } from 'bun:test';
import { card, cardHeight, cardWidth, itemize } from './card.ts';

const visual = (value: string, rtl: boolean) => itemize(value, rtl).map((p) => p.text.trim()).filter(Boolean);

describe('line order', () => {
  test('a Latin word at the end of an Arabic line sits at its left end', () => {
    expect(visual('الانتقال إلى الوضع الحي في MPGS', true)).toEqual(['MPGS', 'في', 'الحي', 'الوضع', 'إلى', 'الانتقال']);
  });

  test('brackets around a Latin word in Arabic stay one pair', () => {
    expect(visual('عبر Fidraq (MPGS) اليوم', true)).toEqual(['اليوم', 'Fidraq (MPGS)', 'عبر']);
  });

  test('an Arabic word inside English reads as one run in its place', () => {
    expect(visual('Use فِضْرَق now', false)).toEqual(['Use', 'فِضْرَق', 'now']);
  });

  test('a Latin name with a space stays in reading order inside Arabic', () => {
    expect(visual('شغّله باستخدام Docker Compose اليوم', true)).toEqual(['اليوم', 'Docker Compose', 'باستخدام', 'شغّله']);
  });
});

describe('card', () => {
  test('draws a 1200 by 630 PNG', async () => {
    const png = Buffer.from(await card({ lang: 'ar', kicker: 'بعد الدفع', title: 'الانتقال إلى الوضع الحي', body: 'اربط حساب التاجر في MPGS.', address: 'docs.fidraq.com/ar/going-live/' }));
    expect(png.subarray(1, 4).toString()).toBe('PNG');
    expect([png.readUInt32BE(16), png.readUInt32BE(20)]).toEqual([cardWidth, cardHeight]);
  });

  test('refuses a title that needs more than three lines', async () => {
    const title = Array(40).fill('payments').join(' ');
    await expect(card({ lang: 'en', title, address: 'docs.fidraq.com/x/' })).rejects.toThrow('the title needs more than 3 lines');
  });

  test('refuses letters the fonts cannot draw and names them', async () => {
    await expect(card({ lang: 'en', title: 'Pay → now', address: 'docs.fidraq.com/x/' })).rejects.toThrow('cannot draw "→" in the title "Pay → now"');
  });

  test('refuses a word wider than the card', async () => {
    await expect(card({ lang: 'en', title: 'x'.repeat(80), address: 'docs.fidraq.com/x/' })).rejects.toThrow('a single word in the title or the description is wider than the card');
  });
});
