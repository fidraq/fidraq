import { token } from './diagram.ts';
import type { Sheet, Type } from './diagram.ts';
import type { Diagram } from './diagrams.ts';
import { bezel } from './phone.ts';
import { bezels, compact, hand, recorded, recordedRequest, websiteText } from './shots.ts';

type Lang = 'en' | 'ar';

const wide = 1200;
const tall = 630;
const edge = 72;
const corner = 150;
const raster = { scale: 2, themes: ['light' as const], bleed: true, ground: () => token('light', 'background') };

function stack(sheet: Sheet, x: number, top: number, rows: string[], kind: Type, leading: number, fill: string, rtl: boolean) {
  rows.forEach((row, i) => sheet.text(x, top + kind.size + i * kind.size * leading, row, kind, fill, sheet.colours.canvas, rtl ? { anchor: 'end' } : {}));
  return top + kind.size + (rows.length - 1) * kind.size * leading;
}

const homeCrop: Record<Lang, { left: number; top: number }> = { en: { left: 490, top: 330 }, ar: { left: 2, top: 345 } };

function website(lang: Lang): Diagram {
  const rtl = lang === 'ar';
  const face = rtl ? 'arabic' : 'sans';
  const title = websiteText(lang, 'hero.title');
  const lede = websiteText(lang, 'hero.lede');
  const address = rtl ? 'fidraq.com/ar/' : 'fidraq.com';
  return {
    slug: `share-fidraq-com-${lang}`,
    width: wide,
    height: tall,
    raster,
    title,
    desc: rtl
      ? `${title} ${lede} بجانبه لوحة تحكم فِضْرَق بالعربية تعرض مبيعات اليوم من دفعات اختبار حقيقية وأحدث المدفوعات، وأمامها هاتف آيفون يعرض صفحة الدفع بعد دفع 15.000 د.ب. إلى قهوة غرناطة بنجاح.`
      : `${title} ${lede} Beside it, the Fidraq dashboard home shows today’s gross volume from real test payments and the latest payments, and in front of it an iPhone shows the payment page after 15.000 BHD was paid to Gharnata Coffee.`,
    draw(sheet) {
      const c = sheet.colours;
      const side = (at: number, w: number) => (rtl ? wide - at - w : at);
      const start = rtl ? wide - edge : edge;
      const room = 400;
      sheet.disc(rtl ? 0 : wide, 0, corner, c.tones.card.line);
      const window = { x: 508, y: 36, w: 648, h: 558 };
      sheet.window(side(window.x, window.w), window.y, window.w, window.h, 'dashboard.fidraq.com', recorded(`home-compact-${lang}-light`, compact), { ...homeCrop[lang], width: 1556, of: compact }, 'light');
      const phone = { w: 146, h: (146 * bezel.height) / bezel.width };
      sheet.phone(side(wide - 16 - phone.w, phone.w), tall - 14 - phone.h, phone.w, recorded(`reel-4-${lang}-light`, hand), bezels.silver);
      const mark = rtl ? 58 : 42;
      sheet.wordmark(rtl ? start - sheet.wordmarkWidth(mark, lang) : start, edge - 8, mark, c.canvas, lang);
      const big: Type = { size: rtl ? 40 : 42, weight: 600, face };
      const small: Type = { size: rtl ? 22 : 22, weight: 400, face };
      const titleRows = sheet.wrap(title, big, room, 3);
      const ledeRows = sheet.wrap(lede, small, room, 5);
      const titleLeading = rtl ? 1.45 : 1.14;
      const ledeLeading = rtl ? 1.7 : 1.45;
      const block = big.size + (titleRows.length - 1) * big.size * titleLeading + 26 + small.size + (ledeRows.length - 1) * small.size * ledeLeading;
      const top = edge + mark + (tall - edge * 2 - mark - 40 - block) / 2;
      const under = stack(sheet, start, top, titleRows, big, titleLeading, c.title, rtl);
      stack(sheet, start, under + 26, ledeRows, small, ledeLeading, c.muted, rtl);
      sheet.text(start, tall - edge + 8, address, { size: 22, weight: 500, face: 'sans' }, c.muted, c.canvas, rtl ? { anchor: 'end' } : {});
    },
  };
}

const docs: Diagram = (() => {
  const lines = recordedRequest('en').split('\n');
  return {
    slug: 'share-docs',
    width: wide,
    height: tall,
    raster,
    title: 'Fidraq docs: take card payments with one request',
    desc: 'The Fidraq docs: a real curl request that creates a checkout session for a test order of 15.000 BHD, and a line saying it answers with a checkout url for your customer. Beside it, an iPhone shows the payment page that url opens, for Gharnata Coffee.',
    draw(sheet) {
      const c = sheet.colours;
      const phone = { w: 250, h: (250 * bezel.height) / bezel.width };
      sheet.disc(wide, 0, corner, c.tones.card.line);
      sheet.phone(wide - edge - phone.w, (tall - phone.h) / 2, phone.w, recorded('reel-1-en-light', hand), bezels.silver);
      const mark = 44;
      const markWidth = sheet.wordmarkWidth(mark, 'en');
      sheet.wordmark(edge, edge - 8, mark, c.canvas);
      sheet.text(edge + markWidth + 14, edge + mark - 18, 'docs', { size: 30, weight: 500, face: 'sans' }, c.muted, c.canvas);
      sheet.text(edge, 172, 'Take card payments with one request', { size: 38, weight: 600, face: 'sans' }, c.title, c.canvas);
      const code: Type = { size: 16, weight: 500, face: 'mono' };
      const step = 23;
      const room = wide - edge * 2 - phone.w - 56;
      const widest = Math.max(...lines.map((line) => sheet.measure(line, code))) / 0.95;
      if (widest + 56 > room) throw new Error(`share-docs: the recorded curl request is ${Math.ceil(widest)} wide, but the code panel has ${Math.floor(room - 56)} beside the phone: make the request shorter or the code smaller`);
      const panel = { x: edge, y: 204, w: widest + 56, h: step * lines.length + 36 };
      const ink = token('light', 'foreground');
      sheet.rect(panel.x, panel.y, panel.w, panel.h, 14, ink);
      const bright = token('dark', 'foreground');
      lines.forEach((line, i) => sheet.text(panel.x + 28 + (widest * 0.05) / 2, panel.y + 16 + code.size + i * step, line, code, bright, ink));
      const opens: Type = { size: 19, weight: 400, face: 'sans' };
      sheet.phrase(edge, panel.y + panel.h + 38, [{ value: 'It answers with a checkout ', type: opens, fill: c.muted }, { value: 'url', type: { size: 19, weight: 500, face: 'mono' }, fill: c.title }, { value: ' for your customer.', type: opens, fill: c.muted }], c.canvas);
      sheet.text(edge, tall - edge + 8, 'docs.fidraq.com', { size: 22, weight: 500, face: 'sans' }, c.muted, c.canvas);
    },
  };
})();

export const shareCards: Diagram[] = [website('en'), website('ar'), docs];
