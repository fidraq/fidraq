import { Sheet, type } from './diagram.ts';
import type { Lettering, Theme, Tone } from './diagram.ts';

type Diagram = { slug: string; width: number; height: number; title: string; desc: string; draw: (sheet: Sheet) => void };

type Piece = string | { code: string };

const width = 838;

function lines(sheet: Sheet, x: number, y: number, room: number, list: Piece[], on: string) {
  const c = sheet.colours;
  list.forEach((piece, i) => {
    if (typeof piece === 'string') sheet.text(x, y + i * 16, piece, type.note, c.text, on, { within: room });
    else sheet.text(x, y + i * 16, piece.code, type.code, c.title, on, { within: room });
  });
}

function heading(sheet: Sheet, y: number, tone: Tone, lead: string, rest: string) {
  const c = sheet.colours;
  sheet.phrase(16, y, [{ value: lead, type: type.lead, fill: c.tones[tone].text }, { value: ` ${rest}`, type: type.note, fill: c.muted }], c.canvas);
}

const fits: Diagram = {
  slug: 'how-fidraq-fits',
  width,
  height: 580,
  title: 'How Fidraq fits between your site and your bank, and what is inside it',
  desc:
    'Across the top: the customer’s browser, your server, and you. Each reaches one part of Fidraq: the browser opens the checkout, your server creates a session through the API and gets signed webhooks back, and you sign in to the dashboard. ' +
    'The card number goes from the browser straight to Mastercard Gateway (MPGS), around Fidraq. ' +
    'Inside Fidraq there are three layers. What you touch: the checkout (hosted, embedded or Elements, in Arabic and English), the API (REST, test and live keys, an Idempotency-Key for retries) and the dashboard. ' +
    'What Fidraq guarantees: a checkout session leads to a payment intent, which is paid by one active attempt at a time; idempotency keys make retries safe; only one capture can exist per payment; a sweep every minute settles captures that got no answer; the gateway’s own payment updates are checked the same way; every event commits in the same transaction as its change; and jobs sign and send webhooks, 8 tries over 3 days. ' +
    'Where the data lives, as the Helm chart sets it up: Postgres run by CloudNativePG with 2 instances and switchover, the River job queue inside Postgres, Barman Cloud backups to S3 kept 30 days, secrets encrypted with AES-256-GCM, test and live kept apart by the database, and a log of the calls to the bank. ' +
    'On the right: Fidraq asks the gateway for 3-D Secure and the payment and gets payment updates back; the gateway asks the customer’s bank to approve; the money goes to your bank, which pays into your account.',
  draw(sheet) {
    const c = sheet.colours;
    const cols = [24, 206, 388] as const;
    const wide = 170;
    const room = wide - 24;
    const centre = (i: 0 | 1 | 2) => cols[i] + wide / 2;
    const box = { x: 12, y: 150, w: 558, h: 414 };
    const far = { x: 670, w: 156 };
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
    sheet.arrow([[centre(2), from], [centre(2), box.y]], { label: 'signs in', side: 'right' });

    const touch = { y: box.y + 36, h: 62, w: wide, surface: 'inner' as const };
    sheet.node({ ...touch, x: cols[0], title: 'Checkout', subs: ['hosted, embedded, Elements', 'Arabic and English'] });
    sheet.node({ ...touch, x: cols[1], title: 'API', subs: ['REST, test and live keys', 'Idempotency-Key for retries'] });
    sheet.node({ ...touch, x: cols[2], title: 'Dashboard', subs: ['every payment, each try', 'gateways, keys, webhooks'] });

    const span = cols[2] + wide - cols[0];
    const core = { y: touch.y + touch.h + 12, h: 176 };
    sheet.panel(cols[0], core.y, span, core.h, 'What Fidraq guarantees');
    const chain = core.y + 44;
    const records = [
      { title: 'Checkout session', path: 'open › complete', more: '4 states' },
      { title: 'Payment intent', path: 'processing › succeeded', more: '5 states' },
      { title: 'Attempts', path: 'capturing › succeeded', more: '8 states, one active try' },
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
      ['Events outbox', 'commits with the payment'],
      ['Webhook jobs', 'signed, 8 tries over 3 days'],
    ]);

    const data = { y: core.y + core.h + 8, h: 108 };
    sheet.panel(cols[0], data.y, span, data.h, 'Where the data lives, as the Helm chart sets it up');
    grid(data.y + 42, c.panel, [
      ['Postgres, 2 instances', 'CloudNativePG, switchover'],
      ['Job queue', 'River, inside Postgres'],
      ['Backups', 'Barman to S3, 30 days'],
      ['Secrets', 'encrypted, AES-256-GCM'],
      ['Test and live', 'kept apart by the database'],
      ['Gateway log', 'calls to the bank, as sent'],
    ]);

    const mpgs = { x: far.x, y: core.y, w: far.w, h: 60 };
    sheet.node({ ...mpgs, title: 'Mastercard Gateway', subs: ['MPGS, from your bank'] });
    sheet.arrow([[cols[0] + 32, actor.y], [cols[0] + 32, 24], [gate, 24], [gate, mpgs.y]], { tone: 'card', label: 'the card number, straight to the gateway’s own fields', side: 'on' });
    const edge = box.x + box.w;
    sheet.arrow([[edge, mpgs.y + 18], [far.x, mpgs.y + 18]], { label: '3-D Secure, pay' });
    sheet.arrow([[far.x, mpgs.y + 42], [edge, mpgs.y + 42]], { label: 'payment updates', side: 'below' });
    const bank = { x: far.x, y: box.y + box.h - 60, w: far.w, h: 60 };
    const issuer = { x: far.x, y: (mpgs.y + bank.y) / 2, w: far.w, h: 60 };
    sheet.node({ ...issuer, title: 'Customer’s bank', subs: ['through the card network'] });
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
    const mpgs = { x: 383, y: lane - 34, w: wide, h: 68 };
    sheet.node({ ...mpgs, title: 'Mastercard Gateway', subs: ['holds the card in a session'] });
    const issuer = { x: cols[3], y: lane - 34, w: wide, h: 68 };
    sheet.node({ ...issuer, title: 'Customer’s bank', subs: ['through the card network,', 'checks and approves'] });
    sheet.arrow([[frame.x + frame.w, lane], [browser.x + browser.w, lane], [mpgs.x, lane]], { tone: 'card', label: 'card details' });
    sheet.arrow([[mpgs.x + mpgs.w, lane], [issuer.x, lane]], { tone: 'card', label: 'for approval' });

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

export const diagrams: Diagram[] = [fits, cardAndMoney];

export const themes: Theme[] = ['light', 'dark'];

export function draw(diagram: Diagram, theme: Theme, lettering: Lettering): string {
  const sheet = new Sheet(diagram.slug, theme, lettering, diagram.width, diagram.height, diagram.title, diagram.desc);
  diagram.draw(sheet);
  return sheet.svg();
}
