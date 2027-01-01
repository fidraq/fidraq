import { Sheet, token, type, windowBar } from './diagram.ts';
import { bezel, finishes } from './phone.ts';
import { shareCards } from './share-cards.ts';
import { bezels, compact, desk, hand, recorded } from './shots.ts';
import type { Lettering, Palette, Theme, Tone, Type } from './diagram.ts';

export const themes: Theme[] = ['light', 'dark'];

type Raster = { scale: number; themes: Theme[]; bleed: boolean; ground: (colours: Palette) => string };
export type Diagram = { slug: string; width: number; height: number; title: string; desc: string; draw: (sheet: Sheet) => void; raster?: Raster };

type Piece = string | { code: string };
type Line = Piece | Piece[];

const width = 838;

function lines(sheet: Sheet, x: number, y: number, room: number, list: Line[], on: string) {
  const c = sheet.colours;
  list.forEach((piece, i) => {
    if (Array.isArray(piece)) mixed(sheet, x, y + i * 16, piece, on);
    else if (typeof piece === 'string') sheet.text(x, y + i * 16, piece, type.note, c.text, on, { within: room });
    else sheet.text(x, y + i * 16, piece.code, type.code, c.title, on, { within: room });
  });
}

function heading(sheet: Sheet, y: number, tone: Tone, lead: string, rest: string) {
  const c = sheet.colours;
  sheet.phrase(16, y, [{ value: lead, type: type.lead, fill: c.tones[tone].text }, { value: ` ${rest}`, type: type.note, fill: c.muted }], c.canvas);
}

const fitsLayout = (() => {
  const cols = [24, 205, 386] as const;
  const wide = 170;
  const adapter = { x: cols[2] + wide + 12, w: 154 };
  const box = { x: 12, y: 150, w: 0, h: 429 };
  box.w = adapter.x + adapter.w + 12 - box.x;
  const far = { x: box.x + box.w + 104, w: 156 };
  return { cols, wide, adapter, box, far, width: far.x + far.w + 12 };
})();

const fits: Diagram = {
  slug: 'how-fidraq-fits',
  width: fitsLayout.width,
  height: 595,
  title: 'How Fidraq fits between your site and your bank, and what is inside it',
  desc:
    'Across the top: the customer’s browser, your server, and you. Each reaches one part of Fidraq: the browser opens the checkout, your server creates a session through the API and gets signed webhooks back, and you manage payments in the dashboard. ' +
    'The card number goes from the browser straight to Mastercard Gateway (MPGS), around Fidraq. ' +
    'Inside Fidraq there are three layers. What you touch: the checkout (hosted, embedded or Elements, in Arabic and English), the API (REST, test and live keys, an Idempotency-Key for retries) and the dashboard. ' +
    'What Fidraq guarantees: a checkout session leads to a payment intent, which is paid by one active attempt at a time; idempotency keys make retries safe; only one capture can exist per payment; a sweep every minute settles captures that got no answer; the gateway’s own payment updates are checked the same way; every event commits in the same transaction as its change; and jobs sign and send webhooks, 8 tries over 3 days. ' +
    'Where the data lives, as the Helm chart sets it up: Postgres run by CloudNativePG with 2 instances and switchover, the River job queue inside Postgres, Barman Cloud backups to S3 kept 30 days, secrets encrypted with AES-256-GCM, test and live kept apart by the database, and a log of every call to the gateway, with passwords hidden. ' +
    'Every call to Mastercard Gateway goes through one part of Fidraq, the gateway adapter. On the right: the adapter asks the gateway for 3-D Secure and the payment and gets payment updates back; the gateway asks the customer’s bank to approve; the money goes to your bank, which pays into your account.',
  draw(sheet) {
    const c = sheet.colours;
    const { cols, wide, adapter, box, far } = fitsLayout;
    const room = wide - 24;
    const centre = (i: 0 | 1 | 2) => cols[i] + wide / 2;
    const gate = far.x + far.w / 2;

    sheet.zone(box.x, box.y, box.w, box.h);
    sheet.wordmark(cols[0], box.y + 14, 13, c.zone);

    const actor = { y: 48, h: 54, w: wide };
    sheet.node({ ...actor, x: cols[0], title: 'Customer’s browser', subs: ['your site or a payment link'] });
    sheet.node({ ...actor, x: cols[1], title: 'Your server', subs: ['holds your secret key'] });
    sheet.node({ ...actor, x: cols[2], title: 'You', subs: ['sign in with an email code'] });
    const from = actor.y + actor.h;
    sheet.arrow([[centre(0), from], [centre(0), box.y]], { label: 'opens the page', side: 'left' });
    sheet.arrow([[centre(1) - 12, from], [centre(1) - 12, box.y]], { label: 'creates a session', side: 'left' });
    sheet.arrow([[centre(1) + 12, box.y], [centre(1) + 12, from]], { label: 'signed webhooks', side: 'right' });
    sheet.arrow([[centre(2), from], [centre(2), box.y]], { label: 'manages payments', side: 'right' });

    const touch = { y: box.y + 36, h: 77, w: wide, surface: 'inner' as const };
    sheet.node({ ...touch, x: cols[0], title: 'Checkout', subs: ['hosted or embedded page', 'or fields on your page', 'Arabic and English'] });
    sheet.node({ ...touch, x: cols[1], title: 'API', subs: ['REST, test and live keys', 'Idempotency-Key header', 'events to catch up on'] });
    sheet.node({ ...touch, x: cols[2], title: 'Dashboard', subs: ['payments and attempts', 'what the bank answered', 'gateways, keys, webhooks'] });

    const span = cols[2] + wide - cols[0];
    const core = { y: touch.y + touch.h + 12, h: 176 };
    sheet.panel(cols[0], core.y, span, core.h, 'What Fidraq guarantees');
    const chain = core.y + 44;
    const records = [
      { title: 'Checkout session', path: 'OPEN › COMPLETE', more: '4 states' },
      { title: 'Payment intent', path: 'PROCESSING › SUCCEEDED', more: '5 states' },
      { title: 'Attempts', path: 'CAPTURING › SUCCEEDED', more: '8 states, one active' },
    ] as const;
    ([0, 1, 2] as const).forEach((i) => {
      const record = records[i];
      const x = cols[i] + 12;
      sheet.text(x, chain, record.title, type.title, c.title, c.panel, { within: room });
      sheet.text(x, chain + 15, record.path, type.code, c.title, c.panel, { within: room });
      sheet.text(x, chain + 30, record.more, type.sub, c.muted, c.panel, { within: room });
      if (i < 2) sheet.arrow([[x + sheet.measure(record.title, 'title') + 10, chain - 4], [cols[i] + wide + 12 + 4, chain - 4]]);
    });
    sheet.rule(cols[0] + 12, core.y + 88, span - 24);
    const grid = (top: number, on: string, cells: [string, string][]) => {
      cells.forEach(([title, sub], i) => sheet.item(cols[(i % 3) as 0 | 1 | 2] + 12, top + Math.floor(i / 3) * 38, room, title, sub, on));
    };
    grid(core.y + 110, c.panel, [
      ['Idempotency keys', 'safe retries for 24 hours'],
      ['One capture', 'per payment, by Postgres'],
      ['Minute sweep', 'settles lost bank answers'],
      ['Gateway updates', 'hints, checked with MPGS'],
      ['Events', 'written with the payment'],
      ['Webhook jobs', 'signed, 8 tries over 3 days'],
    ]);

    const data = { y: core.y + core.h + 8, h: 108 };
    sheet.panel(cols[0], data.y, span, data.h, 'Where the data lives, as the Helm chart sets it up');
    grid(data.y + 42, c.panel, [
      ['Postgres, 2 instances', 'CloudNativePG switchover'],
      ['Job queue', 'River, inside Postgres'],
      ['Backups', 'Barman to S3, 30 days'],
      ['Secrets', 'encrypted, AES-256-GCM'],
      ['Test and live', 'kept apart by the database'],
      ['Gateway log', 'calls, passwords hidden'],
    ]);

    const mpgs = { x: far.x, y: core.y, w: far.w, h: 60 };
    sheet.node({ ...mpgs, title: 'Mastercard Gateway', subs: ['MPGS, from your bank'] });
    sheet.node({ x: adapter.x, y: mpgs.y, w: adapter.w, h: mpgs.h, title: 'Gateway adapter', subs: ['the only part that', 'calls the gateway'], surface: 'inner' });
    sheet.arrow([[cols[0] + 32, actor.y], [cols[0] + 32, 24], [gate, 24], [gate, mpgs.y]], { tone: 'card', label: 'the card number, straight to the gateway’s own fields', side: 'on' });
    const edge = box.x + box.w;
    const out = adapter.x + adapter.w;
    const gap = (edge + far.x) / 2;
    sheet.arrow([[out, mpgs.y + 18], [far.x, mpgs.y + 18]], { label: '3-D Secure, pay', at: gap });
    sheet.arrow([[far.x, mpgs.y + 42], [out, mpgs.y + 42]], { label: 'payment updates', side: 'below', at: gap });
    const bank = { x: far.x, y: box.y + box.h - 60, w: far.w, h: 60 };
    const issuer = { x: far.x, y: (mpgs.y + bank.y) / 2, w: far.w, h: 60 };
    sheet.node({ ...issuer, title: 'Customer’s bank', subs: ['via the card network'] });
    sheet.arrow([[gate, mpgs.y + mpgs.h], [gate, issuer.y]], { label: 'asks to approve', side: 'left' });
    sheet.node({ ...bank, title: 'Your bank', subs: ['pays into your account'] });
    sheet.arrow([[gate, issuer.y + issuer.h], [gate, bank.y]], { tone: 'money', label: 'the money', side: 'left' });
  },
};

const cardAndMoney: Diagram = {
  slug: 'card-data-and-money',
  width,
  height: 484,
  title: 'Where the card number and the money go',
  desc:
    'Two lanes with Fidraq between them, touching neither. Top lane, the card number: the customer types the number, the expiry and the security code in the browser, inside fields that belong to the gateway. They go to Mastercard Gateway (MPGS), which holds the card in a session and asks the customer’s bank, through the card network, to approve. ' +
    'Middle, Fidraq: it serves the payment page around the fields, and only its own script and the gateway’s may run there. It asks the gateway with Create Session, INITIATE_AUTHENTICATION, AUTHENTICATE_PAYER and PAY, and reads the results. It gets back a session id, the brand, the expiry, a masked number that shows only the first 6 and last 4 digits, and approved or declined. It never has the card number, the security code, the money or a balance. ' +
    'Bottom lane, the money: from the customer’s bank through the card network to your bank, and into your bank account.',
  draw(sheet) {
    const c = sheet.colours;
    const card = c.tones.card;
    const cols = [16, 226, 436, 646] as const;
    const wide = 176;

    heading(sheet, 36, 'card', 'The card number', 'goes to the gateway and the banks, around Fidraq');
    const browser = { x: 16, y: 52, w: 280, h: 132 };
    sheet.rect(browser.x, browser.y, browser.w, browser.h, 8, c.node, c.border);
    sheet.chrome(browser.x, browser.y, browser.w, c.node);
    sheet.text(browser.x + 12, browser.y + 33, 'Customer’s browser', type.title, c.title, c.node);
    sheet.text(browser.x + 12, browser.y + 48, 'on Fidraq’s payment page', type.sub, c.muted, c.node);
    const frame = { x: browser.x + 12, y: browser.y + 60, w: browser.w - 24, h: 60 };
    const soft = sheet.theme === 'light' ? c.zone : c.canvas;
    sheet.rect(frame.x, frame.y, frame.w, frame.h, 6, soft, card.line, '3 3');
    sheet.text(frame.x + 10, frame.y + 17, 'The gateway’s own fields', type.label, card.text, soft);
    const fields = [
      { x: frame.x + 10, w: 132, value: '5123 4500 0000 0008' },
      { x: frame.x + 148, w: 46, value: '01/39' },
      { x: frame.x + 200, w: 36, value: '•••' },
    ];
    for (const field of fields) {
      sheet.rect(field.x, frame.y + 26, field.w, 24, 4, c.node, c.border);
      sheet.text(field.x + 8, frame.y + 42, field.value, type.code, c.title, c.node, { within: field.w - 12 });
    }

    const lane = frame.y + 38;
    const mpgs = { x: 378, y: lane - 34, w: 168, h: 68 };
    sheet.node({ ...mpgs, title: 'Mastercard Gateway', subs: ['holds the card in a session'] });
    const issuer = { x: cols[3], y: lane - 34, w: wide, h: 68 };
    sheet.node({ ...issuer, title: 'Customer’s bank', subs: ['through the card network,', 'checks and approves'] });
    sheet.arrow([[frame.x + frame.w, lane], [browser.x + browser.w, lane], [mpgs.x, lane]], { tone: 'card', label: 'card details' });
    sheet.arrow([[mpgs.x + mpgs.w, lane], [issuer.x, lane]], { tone: 'card', label: 'asks to approve' });

    const band = { y: 236, h: 126 };
    sheet.zone(16, band.y, 806, band.h);
    sheet.arrow([[mpgs.x + 12, band.y], [mpgs.x + 12, mpgs.y + mpgs.h]], { label: 'asks', side: 'left' });
    sheet.arrow([[mpgs.x + 120, mpgs.y + mpgs.h], [mpgs.x + 120, band.y]], { label: 'answers', side: 'right' });
    const room = wide - 12;
    const column = (i: 1 | 2 | 3, lead: string, list: Piece[]) => {
      sheet.text(cols[i] + 12, band.y + 26, lead, type.title, c.title, c.zone, { within: room });
      lines(sheet, cols[i] + 12, band.y + 45, room, list, c.zone);
    };
    sheet.wordmark(cols[0] + 12, band.y + 14, 15, c.zone);
    lines(sheet, cols[0] + 12, band.y + 45, room, ['Serves the payment page.', 'Only its own script and the', 'gateway’s may run on it.'], c.zone);
    column(1, 'Asks the gateway', [{ code: 'Create Session' }, { code: 'INITIATE_AUTHENTICATION' }, { code: 'AUTHENTICATE_PAYER' }, { code: 'PAY' }, 'and reads the results']);
    column(2, 'Gets back', ['a session id', 'the brand and expiry', { code: '512345xxxxxx0008' }, 'approved or declined']);
    column(3, 'Never has', ['the card number', 'the security code', 'the money, or a balance']);

    heading(sheet, 396, 'money', 'The money', 'goes from bank to bank, into your account');
    const low = { y: 412, h: 56, w: wide };
    sheet.node({ ...low, x: cols[0], title: 'Customer’s bank', subs: ['takes it from the card'] });
    sheet.node({ ...low, x: cols[1], title: 'Card network', subs: ['mada, Visa, Mastercard'] });
    sheet.node({ ...low, x: cols[2], title: 'Your bank', subs: ['gave you the gateway'] });
    sheet.node({ ...low, x: cols[3], title: 'Your bank account', subs: ['never Fidraq’s'] });
    for (const i of [0, 1, 2] as const) sheet.arrow([[cols[i] + wide, low.y + low.h / 2], [cols[i] + wide + 34, low.y + low.h / 2]], { tone: 'money' });
  },
};


type Lane = { x: number; w: number; title: string };

function box(sheet: Sheet, x: number, y: number, w: number, h: number, title: string, list: Line[], surface: 'node' | 'inner' = 'node') {
  const c = sheet.colours;
  const fill = c[surface];
  sheet.rect(x, y, w, h, 8, fill, c.border);
  sheet.text(x + 12, y + 23, title, type.title, c.title, fill, { within: w - 24 });
  lines(sheet, x + 12, y + 42, w - 24, list, fill);
}

function mixed(sheet: Sheet, x: number, y: number, pieces: Piece[], on: string, anchor: 'start' | 'middle' = 'start', words?: string): number {
  const c = sheet.colours;
  const wide = pieces.reduce((sum, piece) => sum + (typeof piece === 'string' ? sheet.measure(piece, 'note') : sheet.measure(piece.code, 'code')), 0);
  const runs = pieces.map((piece) => (typeof piece === 'string' ? { value: piece, type: type.note, fill: words ?? c.text } : { value: piece.code, type: type.code, fill: c.title }));
  sheet.phrase(anchor === 'middle' ? x - wide / 2 : x, y, runs, on);
  return wide;
}

function remark(sheet: Sheet, centre: number, y: number, pieces: Piece[], tone?: Tone): [number, number] {
  const c = sheet.colours;
  const wide = pieces.reduce((sum, piece) => sum + (typeof piece === 'string' ? sheet.measure(piece, 'note') : sheet.measure(piece.code, 'code')), 0);
  const w = Math.ceil(wide / 0.95) + 24;
  sheet.rect(Math.round(centre - w / 2), y - 12, w, 24, 6, c.zone, tone ? c.tones[tone].line : c.border);
  mixed(sheet, Math.round(centre - w / 2) + 12, y + 4, pieces, c.zone, 'start', tone ? c.tones[tone].text : undefined);
  return [y - 12, y + 12];
}

function lifelines(sheet: Sheet, lanes: Lane[], top: number, bottom: number, gaps: Record<number, [number, number][]> = {}) {
  const c = sheet.colours;
  lanes.forEach((lane, i) => {
    sheet.rect(lane.x - lane.w / 2, top, lane.w, 36, 8, c.node, c.border);
    if (lane.title === 'fidraq') sheet.wordmark(lane.x - 22, top + 11, 14, c.node);
    else sheet.text(lane.x, top + 22.5, lane.title, type.title, c.title, c.node, { anchor: 'middle', within: lane.w - 20 });
    let from = top + 36;
    for (const [start, end] of gaps[i] ?? []) {
      sheet.drop(lane.x, from, start - from);
      from = end;
    }
    sheet.drop(lane.x, from, bottom - from);
  });
}

const payment: Diagram = {
  slug: 'a-card-payment',
  width,
  height: 902,
  title: 'A card payment from start to finish, and the states its payment intent moves through',
  desc:
    'A sequence across five lanes: your server, the customer’s browser, Fidraq, Mastercard Gateway (MPGS) and the customer’s bank. ' +
    '1. Your server calls POST /v1/checkoutSessions and gets the session with its url; the session is OPEN and its payment intent is REQUIRES_PAYMENT_METHOD. ' +
    '2. The browser opens the checkout page, which makes no gateway call; when it loads the card form, Fidraq calls Create Session at the gateway. ' +
    '3. The customer types the card number, expiry and security code into the gateway’s own fields, so they go to the gateway and never to Fidraq. ' +
    '4. The customer presses Pay, which sends an idempotency key; Fidraq checks the card with Retrieve Session, and Pay makes an attempt: attempt CREATED, intent PROCESSING. ' +
    '5. 3-D Secure: Fidraq calls INITIATE_AUTHENTICATION and AUTHENTICATE_PAYER, the gateway asks the bank, and the browser shows the bank’s challenge in a frame: attempt and intent REQUIRES_ACTION. The customer answers the bank, the browser comes back, and Fidraq reads the result from the gateway. ' +
    '6. Fidraq commits the attempt as CAPTURING before it sends PAY, so a lost answer can always be found again. The gateway asks the bank to approve and answers approved. ' +
    '7. In one transaction the attempt and the intent become SUCCEEDED, the session COMPLETE, and the events are written. The browser shows paid and your server gets the signed webhook payment_intent.succeeded. ' +
    'Below, the payment intent’s state machine. Three states are not final: REQUIRES_PAYMENT_METHOD, PROCESSING and REQUIRES_ACTION. Pay makes an attempt and moves the intent to PROCESSING; an attempt that failed, expired or was canceled moves it back to REQUIRES_PAYMENT_METHOD so the customer can try again; the bank asking for a step moves it to REQUIRES_ACTION and the answer moves it back. ' +
    'When the bank approves, PROCESSING becomes SUCCEEDED, which is final. From any state that is not final the intent becomes CANCELED, which is final, with the reason MERCHANT_CANCELED or EXPIRED; canceling is refused while a capture is running. ' +
    'The intent follows its attempts in the same transaction: an attempt that is CREATED, PROCESSING or CAPTURING makes it PROCESSING, REQUIRES_ACTION makes it REQUIRES_ACTION, SUCCEEDED makes it SUCCEEDED, and FAILED, EXPIRED or CANCELED makes it REQUIRES_PAYMENT_METHOD. An intent has one active attempt at a time and at most 10 in all.',
  draw(sheet) {
    const c = sheet.colours;
    const lanes: Lane[] = [
      { x: 80, w: 112, title: 'Your server' },
      { x: 232, w: 152, title: 'Customer’s browser' },
      { x: 410, w: 112, title: 'fidraq' },
      { x: 596, w: 156, title: 'Mastercard Gateway' },
      { x: 754, w: 136, title: 'Customer’s bank' },
    ];
    const [server, browser, fidraq, mpgs, bank] = lanes.map((lane) => lane.x) as [number, number, number, number, number];
    const top = 16;
    const said = [1, 7, 11, 14, 17];
    const row = (i: number) => top + 36 + 30 + i * 27 + said.filter((at) => at < i).length * 5;
    const notes: [number, number][] = [];
    const say = (i: number, pieces: Piece[]) => notes.push(remark(sheet, fidraq, row(i), pieces));
    const step = (i: number, value: string, lift = 5) => sheet.badge(24, row(i) - lift, value);

    say(1, ['session ', { code: 'OPEN' }, '   intent ', { code: 'REQUIRES_PAYMENT_METHOD' }]);
    say(7, ['Pay makes an attempt: ', { code: 'CREATED' }, '   intent ', { code: 'PROCESSING' }]);
    say(11, ['attempt and intent ', { code: 'REQUIRES_ACTION' }]);
    say(14, ['commits attempt ', { code: 'CAPTURING' }, ' before the call']);
    say(17, ['attempt, intent ', { code: 'SUCCEEDED' }, '   session ', { code: 'COMPLETE' }]);
    const end = row(19) + 16;
    lifelines(sheet, lanes, top, end, { 2: notes });

    step(0, '1');
    sheet.arrow([[server, row(0)], [browser, row(0)], [fidraq, row(0)]], { label: 'POST /v1/checkoutSessions', code: true, run: 1 });
    sheet.arrow([[fidraq, row(2)], [browser, row(2)], [server, row(2)]], { label: 'the session, with its url', run: 0, dash: true });
    step(2, '2');
    sheet.arrow([[browser, row(3)], [fidraq, row(3)]], { label: 'opens the checkout page' });
    sheet.text((fidraq + mpgs) / 2, row(3) - 6, 'no gateway call yet', type.note, c.muted, c.canvas, { anchor: 'middle' });
    sheet.arrow([[browser, row(4)], [fidraq, row(4)]], { label: 'loads the card form' });
    sheet.arrow([[fidraq, row(4)], [mpgs, row(4)]], { label: 'Create Session', code: true });
    step(5, '3');
    sheet.arrow([[browser, row(5)], [fidraq, row(5)], [mpgs, row(5)]], { tone: 'card', label: 'card number, expiry, code', run: 0 });
    sheet.text((fidraq + mpgs) / 2, row(5) - 6, 'in the gateway’s own fields', type.label, c.tones.card.text, c.canvas, { anchor: 'middle' });
    step(6, '4');
    sheet.arrow([[browser, row(6)], [fidraq, row(6)]], { label: 'Pay, with an idempotency key' });
    sheet.arrow([[fidraq, row(6)], [mpgs, row(6)]], { label: 'Retrieve Session', code: true });
    step(8, '5');
    sheet.arrow([[fidraq, row(8)], [mpgs, row(8)]], { label: 'INITIATE_AUTHENTICATION', code: true });
    sheet.arrow([[fidraq, row(9)], [mpgs, row(9)]], { label: 'AUTHENTICATE_PAYER', code: true });
    sheet.arrow([[mpgs, row(9)], [bank, row(9)]], { label: 'asks the bank' });
    sheet.arrow([[fidraq, row(10)], [browser, row(10)]], { label: 'the bank’s challenge' });
    sheet.arrow([[browser, row(12)], [fidraq, row(12)], [mpgs, row(12)], [bank, row(12)]], { label: 'the customer answers the bank', run: 1 });
    sheet.arrow([[browser, row(13)], [fidraq, row(13)]], { label: 'back from the bank' });
    sheet.arrow([[fidraq, row(13)], [mpgs, row(13)]], { label: 'reads the result' });
    step(14, '6', 0);
    sheet.arrow([[fidraq, row(15)], [mpgs, row(15)]], { label: 'PAY', code: true });
    sheet.arrow([[mpgs, row(15)], [bank, row(15)]], { label: 'asks to approve' });
    sheet.arrow([[bank, row(16)], [mpgs, row(16)]], { tone: 'money', label: 'approved', dash: true });
    sheet.arrow([[mpgs, row(16)], [fidraq, row(16)]], { tone: 'money', label: 'approved', dash: true });
    step(17, '7', 0);
    sheet.arrow([[fidraq, row(18)], [browser, row(18)]], { label: 'paid' });
    sheet.arrow([[fidraq, row(19)], [browser, row(19)], [server, row(19)]], { label: 'payment_intent.succeeded', code: true, run: 0 });
    sheet.text((browser + server) / 2, row(19) - 6, 'signed webhook', type.label, c.title, c.canvas, { anchor: 'middle' });

    const panel = { x: 16, y: end + 16, w: 806, h: 234 };
    sheet.panel(panel.x, panel.y, panel.w, panel.h, 'The payment intent’s state follows its attempts, in the same transaction: one active attempt at a time, 10 at most');
    const group = { x: panel.x + 12, y: panel.y + 30, w: 530, h: 146 };
    sheet.rect(group.x, group.y, group.w, group.h, 8, c.panel, c.border, '3 3');
    const one = group.y + 22;
    const two = one + 72;
    const start = { x: group.x + 14 };
    const startWide = sheet.pill(start.x, one, 'REQUIRES_PAYMENT_METHOD', c.panel);
    const busy = { x: 392 };
    const busyWide = sheet.pill(busy.x, one, 'PROCESSING', c.panel);
    const middle = busy.x + busyWide / 2;
    const waitWide = Math.ceil(sheet.measure('REQUIRES_ACTION', 'code') / 0.95) + 16;
    const wait = { x: Math.round(middle - waitWide / 2) };
    sheet.pill(wait.x, two, 'REQUIRES_ACTION', c.panel);
    sheet.arrow([[start.x + startWide, one + 6], [busy.x, one + 6]], { label: 'Pay makes an attempt', on: c.panel });
    sheet.arrow([[busy.x, one + 16], [start.x + startWide, one + 16]], { label: 'it failed, expired or was canceled', side: 'below', on: c.panel });
    sheet.arrow([[middle - 12, one + 22], [middle - 12, two]], { label: 'the bank asks for 3-D Secure', side: 'left', on: c.panel });
    sheet.arrow([[middle + 12, two], [middle + 12, one + 22]], { label: 'answered', side: 'right', on: c.panel });
    sheet.arrow([[wait.x, two + 11], [start.x + 60, two + 11], [start.x + 60, one + 22]], { label: 'failed, expired or canceled', on: c.panel });
    const done = { x: 682 };
    const edge = group.x + group.w;
    sheet.pill(done.x, one, 'SUCCEEDED', c.panel, 'money');
    sheet.arrow([[busy.x + busyWide, one + 11], [edge + 8, one + 11], [done.x, one + 11]], { tone: 'money', label: 'the bank approved', run: 1, on: c.panel });
    mixed(sheet, done.x, one + 38, ['final, session ', { code: 'COMPLETE' }], c.panel);
    sheet.pill(done.x, two, 'CANCELED', c.panel);
    sheet.arrow([[edge, two + 11], [done.x, two + 11]], { label: 'canceled or expired', on: c.panel });
    mixed(sheet, done.x, two + 38, ['final, ', { code: 'MERCHANT_CANCELED' }], c.panel);
    mixed(sheet, done.x, two + 53, ['or ', { code: 'EXPIRED' }], c.panel);
    sheet.text(group.x + 14, group.y + group.h - 10, 'not final yet: canceling is refused only while a capture is running', type.note, c.muted, c.panel);
    const follow = group.y + group.h + 22;
    mixed(sheet, panel.x + 12, follow, ['attempt ', { code: 'CREATED' }, ', ', { code: 'PROCESSING' }, ' or ', { code: 'CAPTURING' }, ' makes it ', { code: 'PROCESSING' }], c.panel);
    mixed(sheet, panel.x + 12, follow + 17, ['attempt ', { code: 'FAILED' }, ', ', { code: 'EXPIRED' }, ' or ', { code: 'CANCELED' }, ' makes it ', { code: 'REQUIRES_PAYMENT_METHOD' }], c.panel);
    mixed(sheet, 548, follow, ['attempt ', { code: 'REQUIRES_ACTION' }, ' makes it the same'], c.panel);
    mixed(sheet, 548, follow + 17, ['attempt ', { code: 'SUCCEEDED' }, ' makes it ', { code: 'SUCCEEDED' }], c.panel);
  },
};

function table(sheet: Sheet, x: number, y: number, w: number, rows: { h: number; draw: (middle: number) => void }[]) {
  let top = y;
  rows.forEach((each, i) => {
    if (i > 0) sheet.rule(x, top, w);
    each.draw(top + each.h / 2);
    top += each.h;
  });
}

const secure: Diagram = {
  slug: 'three-d-secure',
  width,
  height: 724,
  title: 'How Fidraq runs 3-D Secure and reads the answer',
  desc:
    '3-D Secure is two calls to Mastercard Gateway (MPGS), and no money moves until both are done. ' +
    'First, INITIATE_AUTHENTICATION asks if the card can use 3-D Secure; the order id is the attempt’s own id and the transaction id is auth. ' +
    'Then, only if the card’s bank asks, a device check: a hidden frame lets the bank see the browser for 10 seconds at most, and a job carries on if the page never reports back. ' +
    'Then AUTHENTICATE_PAYER sends the browser details, the email, the phone and the name on the card, with the same order and transaction. ' +
    'How Fidraq reads the answer; the first row that matches wins, so a failed code is never shown as a declined card. ' +
    'AUTHENTICATION_PENDING with a challenge: the bank’s challenge opens in a frame on the page, and the attempt is REQUIRES_ACTION. ' +
    'AUTHENTICATION_SUCCESSFUL or AUTHENTICATION_ATTEMPTED: authenticated or attempted, so the capture runs in the same call and the attempt is CAPTURING. ' +
    'AUTHENTICATION_EXEMPT: charged under an exemption, so you keep the fraud liability; CAPTURING. ' +
    'AUTHENTICATION_FAILED or AUTHENTICATION_REJECTED: a wrong code, or the customer canceled at the bank; FAILED with authentication_failed, and they can try another card. ' +
    'AUTHENTICATION_UNAVAILABLE or AUTHENTICATION_NOT_SUPPORTED: the card’s bank cannot run 3-D Secure, so the card is refused and you never carry the fraud liability; FAILED with authentication_unavailable. ' +
    'CHECK_TRANSACTION_STATUS_LATER: not known yet, so the attempt stays PROCESSING and the page asks again. DO_NOT_PROCEED: the gateway advises against charging; FAILED with card_declined. Anything else fails safely with processing_error and raises an alert. ' +
    'The challenge: the checkout page opens the bank’s page in a frame, a form post of creq to the bank’s own address. The bank asks for a code by SMS or an approval in its app; Fidraq sees neither. The bank sends the browser back to the attempt’s return address; a forged return only makes Fidraq read again. Fidraq reads the result from the gateway with Retrieve Transaction and, when authenticated, sends PAY at once. ' +
    'If the customer disappears: an attempt expires 15 minutes after it starts; in its last 2 minutes a sweep reads the gateway once, so an approval in the bank’s app still gets paid; and the gateway’s own update, once set up and treated only as a hint, makes that happen in seconds.',
  draw(sheet) {
    const c = sheet.colours;
    heading(sheet, 34, 'ink', '3-D Secure', 'is two calls to the gateway, and no money moves until both are done');
    const xs = [16, 294, 572] as const;
    const wide = 250;
    const top = 50;
    const tall = 90;
    box(sheet, xs[0], top, wide, tall, 'INITIATE_AUTHENTICATION', ['asks if the card can use 3-D Secure', 'order id: the attempt’s own id', ['transaction id: ', { code: 'auth' }]]);
    box(sheet, xs[1], top, wide, tall, 'A device check, if the bank asks', ['a hidden frame shows the bank the', 'browser, for 10 seconds at most; a job', 'carries on if the page never reports']);
    box(sheet, xs[2], top, wide, tall, 'AUTHENTICATE_PAYER', ['sends the browser details, the email,', 'the phone and the name on the card', ['same order, same transaction ', { code: 'auth' }]]);
    sheet.arrow([[xs[0] + wide, top + tall / 2], [xs[1], top + tall / 2]]);
    sheet.arrow([[xs[1] + wide, top + tall / 2], [xs[2], top + tall / 2]]);

    const panel = { x: 16, y: top + tall + 14, w: 806, h: 302 };
    sheet.panel(panel.x, panel.y, panel.w, panel.h, 'How Fidraq reads the answer. The first row that matches wins, so a failed code is never shown as a declined card');
    const cols = [panel.x + 12, 240, 578] as const;
    const said = (middle: number, codes: string[]) => codes.forEach((code, i) => sheet.text(cols[0], middle + 3.5 + (i - (codes.length - 1) / 2) * 15, code, type.code, c.title, c.panel));
    const means = (middle: number, list: Line[]) => lines(sheet, cols[1], middle + 4 - ((list.length - 1) / 2) * 16, 330, list, c.panel);
    const becomes = (middle: number, state: string, code?: string) => {
      const pill = sheet.pill(cols[2], middle - 11, state, c.panel, state === 'CAPTURING' ? 'money' : undefined);
      if (code) sheet.text(cols[2] + pill + 8, middle + 3.5, code, type.code, c.title, c.panel);
    };
    const heads = panel.y + 42;
    sheet.text(cols[0], heads, 'The gateway says', type.label, c.muted, c.panel);
    sheet.text(cols[1], heads, 'What it means', type.label, c.muted, c.panel);
    sheet.text(cols[2], heads, 'The attempt becomes', type.label, c.muted, c.panel);
    sheet.rule(cols[0], heads + 9, panel.w - 24);
    const one = 26;
    const pair = 40;
    table(sheet, cols[0], heads + 10, panel.w - 24, [
      { h: one, draw: (m) => (said(m, ['AUTHENTICATION_PENDING']), means(m, ['with a challenge: the bank’s page opens in a frame']), becomes(m, 'REQUIRES_ACTION')) },
      { h: pair, draw: (m) => (said(m, ['AUTHENTICATION_SUCCESSFUL', 'AUTHENTICATION_ATTEMPTED']), means(m, ['authenticated or attempted, with a challenge or without:', 'the capture runs in the same call']), becomes(m, 'CAPTURING')) },
      { h: one, draw: (m) => (said(m, ['AUTHENTICATION_EXEMPT']), means(m, ['an exemption: charged, and you keep the fraud liability']), becomes(m, 'CAPTURING')) },
      { h: pair, draw: (m) => (said(m, ['AUTHENTICATION_FAILED', 'AUTHENTICATION_REJECTED']), means(m, ['a wrong code, or the customer canceled at the bank:', 'they can try another card']), becomes(m, 'FAILED', 'authentication_failed')) },
      { h: pair, draw: (m) => (said(m, ['AUTHENTICATION_UNAVAILABLE', 'AUTHENTICATION_NOT_SUPPORTED']), means(m, ['the card’s bank cannot run 3-D Secure: refused,', 'so you never carry the fraud liability']), becomes(m, 'FAILED', 'authentication_unavailable')) },
      { h: one, draw: (m) => (said(m, ['CHECK_TRANSACTION_STATUS_LATER']), means(m, ['not known yet: the page asks again']), becomes(m, 'PROCESSING')) },
      { h: one, draw: (m) => (said(m, ['DO_NOT_PROCEED']), means(m, ['the gateway advises against charging']), becomes(m, 'FAILED', 'card_declined')) },
      { h: one, draw: (m) => (sheet.text(cols[0], m + 4, 'anything else', type.note, c.text, c.panel), means(m, ['fails safely and raises an alert']), becomes(m, 'FAILED', 'processing_error')) },
    ]);

    const second = panel.y + panel.h + 32;
    heading(sheet, second, 'ink', 'The challenge', 'belongs to the bank. Its return is only a signal: Fidraq reads the result from the gateway');
    const steps = [16, 223, 430, 637] as const;
    const each = 185;
    const low = second + 16;
    box(sheet, steps[0], low, each, tall, 'The checkout page', ['opens the bank’s page in a', ['frame: a form post of ', { code: 'creq' }], 'to the bank’s own address']);
    box(sheet, steps[1], low, each, tall, 'The customer’s bank', ['asks for a code by SMS, or', 'an approval in its app.', 'Fidraq sees neither']);
    box(sheet, steps[2], low, each, tall, 'The return', ['The bank sends the browser', 'back. A forged return only', 'makes Fidraq read again']);
    box(sheet, steps[3], low, each, tall, 'Fidraq reads the result', [{ code: 'Retrieve Transaction' }, 'at the gateway. When it says', ['authenticated: ', { code: 'PAY' }, ', at once']]);
    for (const i of [0, 1, 2] as const) sheet.arrow([[steps[i] + each, low + tall / 2], [steps[i + 1] ?? 0, low + tall / 2]]);

    const last = { x: 16, y: low + tall + 14, w: 806, h: 100 };
    sheet.panel(last.x, last.y, last.w, last.h, 'If the customer disappears in the middle');
    const thirds = [last.x + 12, 290, 552] as const;
    sheet.item(thirds[0], last.y + 44, 250, 'Closes the tab', 'the attempt expires after 15 minutes', c.panel);
    sheet.item(thirds[1], last.y + 44, 250, 'Approves in the bank app, then leaves', 'a sweep reads the gateway before it expires', c.panel);
    sheet.item(thirds[2], last.y + 44, 250, 'The gateway’s own update', 'once set up: a hint to read at once', c.panel);
    sheet.text(thirds[0], last.y + 84, 'An attempt that fails here can simply be tried again: no money moves before PAY.', type.note, c.muted, c.panel);
  },
};

const webhooks: Diagram = {
  slug: 'webhooks',
  width,
  height: 524,
  title: 'How Fidraq sends webhooks, retries them, and lets a server catch up',
  desc:
    'An event is written in the same Postgres transaction as the change it describes: the payment’s new state, the event as the API’s JSON, a delivery for each endpoint that listens, and a job to send each delivery. ' +
    'The delivery job signs id.timestamp.body with HMAC-SHA256 and your endpoint’s secret, the Standard Webhooks way, and sends a POST that may take 15 seconds at most, to public addresses only, following no redirects. ' +
    'Your endpoint gets the headers webhook-id (the event’s id), webhook-timestamp and webhook-signature. Any 2xx answer counts, and a repeated id can be skipped. ' +
    'If your endpoint does not answer 2xx there are 8 tries over about 73 hours: at once, then 1 minute, 5 minutes, 30 minutes, 2 hours, 6 hours, 18 hours and 46 hours after each failure. The first failure marks the endpoint as failing and one success clears it. An endpoint still failing after 3 days is turned off, and the account’s owners and admins get an email. ' +
    'Catch-up: every event is kept 30 days. Your server saves the id of the last event it handled and calls GET /v1/events with afterEventId; Fidraq returns the events after it, oldest first, and hasMore says whether to ask again. Events are never skipped and never out of order, even when two payments commit at the same moment, and each event holds the payment as it was at that moment. ' +
    'There are 6 event types: payment_intent.succeeded, payment_intent.payment_failed, payment_intent.canceled, checkout_session.completed, checkout_session.expired and checkout_session.canceled.',
  draw(sheet) {
    const c = sheet.colours;
    heading(sheet, 34, 'accent', 'A webhook', 'is written with the payment, signed, retried for 3 days, and kept 30 days to read again');
    const xs = [16, 294, 572] as const;
    const wide = 250;
    const top = 50;
    const tall = 106;
    box(sheet, xs[0], top, wide, tall, 'One Postgres transaction', ['the payment’s new state', 'the event, as the API’s JSON', 'a delivery for each endpoint that listens', 'a job to send each delivery']);
    box(sheet, xs[1], top, wide, tall, 'The delivery job', [['signs ', { code: 'id.timestamp.body' }, ' with'], 'HMAC-SHA256 and your secret', 'a POST of 15 seconds at most, to', 'public addresses only, no redirects']);
    box(sheet, xs[2], top, wide, tall, 'Your endpoint', [{ code: 'webhook-id: evt_7n42DGM5Tflk9n8m…' }, { code: 'webhook-timestamp: 1798761600' }, { code: 'webhook-signature: v1,K5oZfzN95Z…' }, 'any 2xx counts; skip a repeated id']);
    sheet.arrow([[xs[0] + wide, top + tall / 2], [xs[1], top + tall / 2]], { tone: 'accent' });
    sheet.arrow([[xs[1] + wide, top + tall / 2], [xs[2], top + tall / 2]], { tone: 'accent' });

    const retry = { x: 16, y: top + tall + 14, w: 806, h: 130 };
    sheet.panel(retry.x, retry.y, retry.w, retry.h, 'If your endpoint does not answer 2xx: 8 tries over about 73 hours');
    const line = retry.y + 54;
    const waits = ['1 minute', '5 minutes', '30 minutes', '2 hours', '6 hours', '18 hours', '46 hours'];
    const at = (i: number) => 52 + i * 105;
    for (let i = 0; i < 8; i++) sheet.badge(at(i), line, String(i + 1));
    waits.forEach((wait, i) => sheet.arrow([[at(i) + 13, line], [at(i + 1) - 13, line]], { label: wait, on: c.panel }));
    sheet.text(at(0), line + 24, 'at once', type.note, c.muted, c.panel, { anchor: 'middle' });
    sheet.text(retry.x + 12, line + 46, 'The first failure marks the endpoint as failing, and one success clears it.', type.note, c.text, c.panel);
    sheet.text(retry.x + 12, line + 63, 'Still failing after 3 days: the endpoint is turned off, and the account’s owners and admins get an email.', type.note, c.text, c.panel);

    const catchUp = { x: 16, y: retry.y + retry.h + 12, w: 806, h: 196 };
    sheet.panel(catchUp.x, catchUp.y, catchUp.w, catchUp.h, 'Catch-up: every event waits 30 days, in order, for a server that was away');
    const chips = catchUp.y + 46;
    let pen = catchUp.x + 12;
    const placed = ['payment_intent.payment_failed', 'payment_intent.succeeded', 'checkout_session.completed', 'checkout_session.expired'].map((kind, i) => {
      const from = pen;
      const w = sheet.pill(pen, chips, kind, c.panel, i > 1 ? 'money' : undefined);
      pen += w + 14;
      return { from, to: from + w };
    });
    const [, saved, next, final] = placed as [unknown, { from: number; to: number }, { from: number; to: number }, { from: number; to: number }];
    const mark = (saved.from + saved.to) / 2;
    sheet.arrow([[mark, chips + 44], [mark, chips + 22]], { tone: 'accent', on: c.panel });
    sheet.text(mark, chips + 58, 'the last event your server handled', type.label, c.tones.accent.text, c.panel, { anchor: 'middle' });
    sheet.text((next.from + final.to) / 2, chips - 9, 'returned next, oldest first', type.label, c.tones.money.text, c.panel, { anchor: 'middle' });
    sheet.rule(catchUp.x + 12, chips + 72, catchUp.w - 24);
    const facts = chips + 94;
    mixed(sheet, catchUp.x + 12, facts, [{ code: 'GET /v1/events?afterEventId=evt_7n42DGM5Tflk9n8mt7Fhc7' }, '  returns the events after it; ', { code: 'hasMore' }, ' says whether to ask again'], c.panel);
    sheet.text(catchUp.x + 12, facts + 20, 'Never skipped and never out of order, even when two payments commit at the same moment.', type.note, c.text, c.panel);
    mixed(sheet, catchUp.x + 12, facts + 38, ['Each event holds the payment as it was at that moment. A saved id older than 30 days is refused: ', { code: 'EVENT_TOO_OLD' }], c.panel);
  },
};

const retries: Diagram = {
  slug: 'safe-retries',
  width,
  height: 660,
  title: 'Why a retry never charges a card twice',
  desc:
    'The card is charged once, whatever is retried. A sequence across the customer’s browser, Fidraq and Mastercard Gateway (MPGS). ' +
    '1. The customer presses Pay, which sends an idempotency key. Fidraq makes one attempt: a payment has one active attempt at a time, and when two tabs press Pay together, Postgres lets one win. ' +
    '2. The answer is lost on the way. The customer presses Pay again, or the page retries, with the same key, and Fidraq returns the same attempt instead of making a new one. ' +
    '3. Fidraq commits the attempt as CAPTURING before the call, so only one caller sends PAY, once. ' +
    '4. PAY gets no answer. Each minute a sweep reads the result from the gateway and never pays again. The gateway says approved, and the customer is shown paid: the card was charged once. ' +
    'Below, three smaller notes. Your server retries a create: the same Idempotency-Key returns the same session for 24 hours, only a success is kept, and another request with the same key is refused with 409 IDEMPOTENCY_KEY_REUSED. A webhook arrives twice: it keeps the same webhook-id, so your server skips it, and a missed one is in GET /v1/events, which keeps every event 30 days. What the sweep reads back: approved is SUCCEEDED and declined is FAILED; no trace 10 minutes after the capture is FAILED, read again an hour and a day later; still unknown after an hour, an alert is raised.',
  draw(sheet) {
    heading(sheet, 34, 'accent', 'The card is charged once', 'whatever is retried, pressed twice or left without an answer');
    const lanes: Lane[] = [
      { x: 112, w: 152, title: 'Customer’s browser' },
      { x: 410, w: 112, title: 'fidraq' },
      { x: 706, w: 156, title: 'Mastercard Gateway' },
    ];
    const [browser, fidraq, mpgs] = lanes.map((lane) => lane.x) as [number, number, number];
    const top = 52;
    const said = [1, 5, 10];
    const row = (i: number) => top + 36 + 30 + i * 28 + said.filter((at) => at < i).length * 6;
    const notes: [number, number][] = [];
    const say = (i: number, pieces: Piece[], tone?: Tone) => notes.push(remark(sheet, fidraq, row(i), pieces, tone));
    const step = (i: number, value: string) => sheet.badge(24, row(i) - 5, value);

    say(1, ['one active attempt per payment: of two tabs, one wins']);
    say(5, ['commits ', { code: 'CAPTURING' }, ' before the call, so only one caller sends ', { code: 'PAY' }]);
    say(10, ['the card is charged once'], 'accent');
    const end = row(11) + 16;
    lifelines(sheet, lanes, top, end, { 1: notes });

    step(0, '1');
    sheet.arrow([[browser, row(0)], [fidraq, row(0)]], { label: 'Pay, with an idempotency key' });
    sheet.arrow([[fidraq, row(2)], [browser + 48, row(2)]], { label: 'the answer, lost on the way', dash: true, lost: true });
    step(2, '2');
    sheet.arrow([[browser, row(3)], [fidraq, row(3)]], { label: 'Pay again, the same key' });
    sheet.arrow([[fidraq, row(4)], [browser, row(4)]], { tone: 'accent', label: 'the same attempt' });
    step(6, '3');
    sheet.arrow([[fidraq, row(6)], [mpgs, row(6)]], { label: 'PAY, sent once' });
    sheet.arrow([[mpgs, row(7)], [fidraq + 48, row(7)]], { label: 'no answer', dash: true, lost: true });
    step(8, '4');
    sheet.arrow([[fidraq, row(8)], [mpgs, row(8)]], { label: 'the sweep reads the result, never pays' });
    sheet.arrow([[mpgs, row(9)], [fidraq, row(9)]], { tone: 'money', label: 'approved', dash: true });
    sheet.arrow([[fidraq, row(11)], [browser, row(11)]], { tone: 'accent', label: 'paid' });

    const second = end + 44;
    heading(sheet, second, 'ink', 'Also safe', 'when your server or Fidraq sends something twice');
    const xs = [16, 289, 562] as const;
    const wide = 260;
    const low = second + 16;
    const tall = 124;
    box(sheet, xs[0], low, wide, tall, 'Your server retries a create', [['the same ', { code: 'Idempotency-Key' }, ' returns'], 'the same session for 24 hours;', 'only a success is kept. Another', 'request with the same key:', { code: '409 IDEMPOTENCY_KEY_REUSED' }]);
    box(sheet, xs[1], low, wide, tall, 'A webhook, twice', [['the same ', { code: 'webhook-id' }, ': skip it'], ['missed one? ', { code: 'GET /v1/events' }], 'keeps every event 30 days']);
    box(sheet, xs[2], low, wide, tall, 'What the sweep reads back', [['approved ', { code: 'SUCCEEDED' }, ', declined ', { code: 'FAILED' }], ['no trace in 10 minutes: ', { code: 'FAILED' }], 'read again an hour and a day later', 'unknown after an hour: an alert']);
  },
};

const selfHost: Diagram = {
  slug: 'self-host',
  width,
  height: 606,
  title: 'What the Helm chart runs on your server',
  desc:
    'One Helm chart installs all of it. Three names point at your server: dashboard.example.com for you, api.example.com for your server, and checkout.example.com for your customers. ' +
    'Everything runs on one Linux server with k3s, or on any Kubernetes cluster. The ingress is Traefik, which k3s ships, with TLS from cert-manager or a certificate you bring, and HTTP redirected to HTTPS. ' +
    'The dashboard name goes to diwan, 2 pods that serve the dashboard’s static files and pass /api to khazina. The API and checkout names go to khazina, 2 pods: the API, the checkout pages and fidraq.js; background jobs on River, with sweeps on one elected pod; it creates the database tables when it starts, encrypts gateway passwords with your key, and listens on port 8080 with metrics on 9464. ' +
    'khazina connects to Postgres on port 5432, which CloudNativePG runs as 2 pods: fidraq-db-1, the writer, sends every change to fidraq-db-2, a replica that takes over in seconds. Payments, sign-ins and the job queue live in that one database. ' +
    'You create the secrets (the encryption key, the SMTP password and the S3 keys; the chart never makes one). Network policies let only the ingress reach the pods and, of the two apps, only khazina reach Postgres. Three operators are installed once per cluster: CloudNativePG, its Barman Cloud plugin and cert-manager. ' +
    'Going out: khazina calls Mastercard Gateway at your bank, sends sign-in codes and notices by SMTP, and posts signed events to your webhook addresses. Postgres is backed up to your S3 bucket at another provider: every change within a minute and the whole database every day, kept 30 days. Optional: Prometheus alerts and Grafana dashboards.',
  draw(sheet) {
    const c = sheet.colours;
    const cols = [24, 226, 428] as const;
    const actor = { y: 16, h: 52, w: 178 };
    sheet.node({ ...actor, x: cols[0], title: 'You', subs: ['dashboard.example.com'] });
    sheet.node({ ...actor, x: cols[1], title: 'Your server', subs: ['api.example.com'] });
    sheet.node({ ...actor, x: cols[2], title: 'Your customers', subs: ['checkout.example.com'] });
    const zone = { x: 12, y: 104, w: 606, h: 486 };
    sheet.zone(zone.x, zone.y, zone.w, zone.h);
    for (const i of [0, 1, 2] as const) sheet.arrow([[cols[i] + actor.w / 2, actor.y + actor.h], [cols[i] + actor.w / 2, zone.y]], { tone: 'accent', label: 'HTTPS', side: 'right' });
    sheet.text(cols[0], zone.y + 23, 'One Linux server with k3s, or any Kubernetes cluster', type.label, c.muted, c.zone);
    const inside = zone.w - 24;
    const ingress = { x: cols[0], y: zone.y + 34, h: 54 };
    box(sheet, ingress.x, ingress.y, inside, ingress.h, 'Ingress', ['Traefik, which k3s ships. TLS from cert-manager or a certificate you bring. HTTP redirects to HTTPS.'], 'inner');
    const apps = { y: ingress.y + ingress.h + 24, h: 148 };
    const diwan = { x: cols[0], w: 178 };
    const khazina = { x: cols[1], w: zone.x + zone.w - 12 - cols[1] };
    box(sheet, diwan.x, apps.y, diwan.w, apps.h, 'diwan, 2 pods', ['the dashboard: static', ['files, and ', { code: '/api' }, ' passed'], 'on to khazina, so the', 'sign-in cookie stays', 'on one address'], 'inner');
    box(sheet, khazina.x, apps.y, khazina.w, apps.h, 'khazina, 2 pods', ['the API, the checkout pages and fidraq.js', 'background jobs on River; sweeps on one elected pod', 'creates the database tables when it starts', 'encrypts gateway passwords with your key', 'waits up to 20 seconds when the database writer moves', ['port ', { code: '8080' }, ', and metrics on ', { code: '9464' }]], 'inner');
    sheet.arrow([[diwan.x + diwan.w / 2, ingress.y + ingress.h], [diwan.x + diwan.w / 2, apps.y]], { tone: 'accent', label: 'dashboard.', side: 'right', on: c.zone });
    sheet.arrow([[khazina.x + khazina.w / 2, ingress.y + ingress.h], [khazina.x + khazina.w / 2, apps.y]], { tone: 'accent', label: 'api. and checkout.', side: 'right', on: c.zone });
    sheet.arrow([[diwan.x + diwan.w, apps.y + apps.h / 2], [khazina.x, apps.y + apps.h / 2]]);
    const db = { x: cols[0], y: apps.y + apps.h + 28, w: inside, h: 96 };
    sheet.panel(db.x, db.y, db.w, db.h, 'Postgres, run by CloudNativePG');
    sheet.arrow([[khazina.x + khazina.w / 2, apps.y + apps.h], [khazina.x + khazina.w / 2, db.y]], { label: 'port 5432', side: 'left', on: c.zone });
    const pod = { y: db.y + 32, h: 52, w: 160 };
    sheet.node({ ...pod, x: db.x + 12, title: 'fidraq-db-1', subs: ['the writer'], surface: 'inner' });
    sheet.node({ ...pod, x: db.x + 12 + pod.w + 96, title: 'fidraq-db-2', subs: ['a replica, takes over'], surface: 'inner' });
    sheet.arrow([[db.x + 12 + pod.w, pod.y + pod.h / 2], [db.x + 12 + pod.w + 96, pod.y + pod.h / 2]], { label: 'every change', on: c.panel });
    lines(sheet, db.x + 12 + pod.w * 2 + 96 + 14, pod.y + 15, 130, ['payments, sign-ins and', 'the job queue, in one', 'database'], c.panel);
    const notes = db.y + db.h + 26;
    const fact = (i: 0 | 1 | 2, title: string, list: Line[]) => {
      sheet.text(cols[i], notes, title, type.title, c.title, c.zone, { within: 178 });
      lines(sheet, cols[i], notes + 17, 178, list, c.zone);
    };
    fact(0, 'Secrets you create', ['the encryption key, the SMTP', 'password and the S3 keys;', 'the chart never makes one']);
    fact(1, 'Network policies', ['only the ingress reaches the', 'pods; of the two apps, only', 'khazina reaches Postgres']);
    fact(2, 'Operators, once a cluster', ['CloudNativePG, its Barman', 'Cloud plugin, and', 'cert-manager']);

    const out = { x: 654, w: 172 };
    sheet.node({ x: out.x, y: actor.y, w: out.w, h: actor.h, title: 'One Helm chart', subs: ['helm install fidraq'] });
    sheet.arrow([[out.x + 40, actor.y + actor.h], [out.x + 40, zone.y + 22], [zone.x + zone.w, zone.y + 22]], { label: 'installs all of it', side: 'right', run: 0 });
    const small = 44;
    const outs = [
      { title: 'Mastercard Gateway', sub: 'at your bank' },
      { title: 'Email, by SMTP', sub: 'sign-in codes, notices' },
      { title: 'Your webhook URLs', sub: 'signed events' },
    ];
    outs.forEach((each, i) => {
      const y = apps.y + i * (small + 8);
      sheet.node({ x: out.x, y, w: out.w, h: small, title: each.title, subs: [each.sub] });
      sheet.arrow([[khazina.x + khazina.w, y + small / 2], [out.x, y + small / 2]]);
    });
    sheet.node({ x: out.x, y: db.y, w: out.w, h: db.h, title: 'Your S3 bucket', subs: ['at another provider:', 'changes within a minute,', 'all of it every day,', 'kept 30 days'] });
    sheet.arrow([[db.x + db.w, db.y + db.h / 2], [out.x, db.y + db.h / 2]]);
    sheet.text(out.x, notes, 'Optional', type.title, c.title, c.canvas);
    lines(sheet, out.x, notes + 17, out.w, ['Prometheus alerts and', 'Grafana dashboards', 'for all of it'], c.canvas);
  },
};



const heroLayout = (() => {
  const window = { x: 24, y: 24, w: 650 };
  const content = Math.round(((window.w - 2) * desk.height) / desk.width);
  const phone = { w: 210, h: (210 * bezel.height) / bezel.width };
  const english = { x: 548, y: 40 };
  const arabic = { x: english.x + phone.w + 14, y: 70 };
  return { window: { ...window, h: windowBar + content + 1 }, phone, english, arabic, width: arabic.x + phone.w + 20, height: Math.ceil(arabic.y + phone.h + 24) };
})();

const hero: Diagram = {
  slug: 'hero',
  width: heroLayout.width,
  height: heroLayout.height,
  raster: { scale: 2, themes, bleed: false, ground: (c) => c.zone },
  title: 'Fidraq: the payment page on a phone in English and Arabic, and the merchant dashboard',
  desc:
    'Recorded from a real test payment. A browser window shows the Fidraq dashboard with one payment of 15.000 BHD that succeeded, its timeline and the bank’s order id. ' +
    'In front of it, two iPhones: the payment page in English with the card filled in and a Pay 15.000 BHD button, and the same page in Arabic after paying, saying the payment went through.',
  draw(sheet) {
    const { window, phone, english, arabic } = heroLayout;
    const theme = sheet.theme;
    const frame = bezels[finishes[theme]];
    sheet.window(window.x, window.y, window.w, window.h, 'dashboard.fidraq.com', recorded(`dashboard-en-${theme}`, desk));
    sheet.phone(english.x, english.y, phone.w, recorded(`reel-2-en-${theme}`, hand), frame);
    sheet.phone(arabic.x, arabic.y, phone.w, recorded(`reel-4-ar-${theme}`, hand), frame);
  },
};

const social: Diagram = {
  slug: 'social-preview',
  width: 1280,
  height: 640,
  raster: { scale: 2, themes: ['dark'], bleed: true, ground: () => token('light', 'foreground') },
  title: 'Fidraq: card payments through your own bank’s gateway',
  desc: 'The Fidraq wordmark in English and Arabic on navy, with the line: card payments through your own bank’s gateway. Open source: a checkout with 3-D Secure, payment links, a dashboard and an API. Beside it, an iPhone shows the Fidraq payment page for a test order of 15.000 BHD.',
  draw(sheet) {
    const c = sheet.colours;
    const left = 96;
    sheet.wordmark(left, 118, 92, c.canvas);
    sheet.wordmark(left, 246, 112, c.canvas, 'ar');
    const big: Type = { size: 44, weight: 600, face: 'sans' };
    const lede: Type = { size: 22, weight: 400, face: 'sans' };
    sheet.text(left, 462, 'Card payments through', big, c.title, c.canvas);
    sheet.text(left, 514, 'your own bank’s gateway', big, c.title, c.canvas);
    sheet.text(left, 562, 'Open source. Checkout with 3-D Secure, links, dashboard, API.', lede, c.text, c.canvas);
    sheet.phone(894, 24, 290, recorded('reel-2-en-light', hand), bezels.silver);
  },
};

const socialDesktop: Diagram = {
  slug: 'social-preview-desktop',
  width: 1280,
  height: 640,
  raster: { scale: 2, themes: ['dark'], bleed: true, ground: () => token('light', 'foreground') },
  title: 'Fidraq: open source card payments through your own bank’s gateway',
  desc: 'The Fidraq wordmark in English and Arabic on navy, with the lines: open source, card payments through your own bank’s gateway, a checkout with 3-D Secure, payment links, a dashboard and an API, and the repository address github.com/fidraq/fidraq. Beside it, the Fidraq dashboard home shows a gross volume of BHD 222.150 from 17 test payments today, 3 needing attention, and the latest payments, and in front of it an iPhone shows the payment page for a test order of 15.000 BHD.',
  draw(sheet) {
    const c = sheet.colours;
    const left = 72;
    const kicker: Type = { size: 24, weight: 600, face: 'sans' };
    const big: Type = { size: 32, weight: 600, face: 'sans' };
    const lede: Type = { size: 24, weight: 400, face: 'sans' };
    const repo: Type = { size: 24, weight: 500, face: 'mono' };
    sheet.text(left, 92, 'Open source', kicker, c.tones.card.text, c.canvas);
    sheet.wordmark(left, 118, 72, c.canvas);
    sheet.wordmark(left, 214, 86, c.canvas, 'ar');
    sheet.text(left, 392, 'Card payments through', big, c.title, c.canvas);
    sheet.text(left, 432, 'your own bank’s gateway', big, c.title, c.canvas);
    sheet.text(left, 480, 'Checkout with 3-D Secure,', lede, c.text, c.canvas, { within: 430 });
    sheet.text(left, 512, 'payment links, a dashboard, an API.', lede, c.text, c.canvas, { within: 430 });
    sheet.text(left, 590, 'github.com/fidraq/fidraq', repo, c.title, c.canvas, { within: 430 });
    sheet.window(512, 24, 688, 592, 'dashboard.fidraq.com', recorded('home-compact-en-light', compact), { left: 490, top: 330, width: 1556, of: compact }, 'light');
    sheet.phone(1096, 300, 160, recorded('reel-2-en-light', hand), bezels.silver);
  },
};

export const diagrams: Diagram[] = [fits, cardAndMoney, payment, secure, webhooks, retries, selfHost, hero, social, socialDesktop, ...shareCards];


export function draw(diagram: Diagram, theme: Theme, lettering: Lettering): string {
  const sheet = new Sheet(diagram.slug, theme, lettering, diagram.width, diagram.height, diagram.title, diagram.desc, diagram.raster?.bleed ?? false, diagram.raster?.ground);
  diagram.draw(sheet);
  return sheet.svg();
}
