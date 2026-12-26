import { Sheet, mix, type } from './diagram.ts';
import type { Lettering, Run, Theme, Tone } from './diagram.ts';

type Diagram = { slug: string; width: number; height: number; title: string; desc: string; draw: (sheet: Sheet) => void };

type Piece = string | { code: string };

function pieces(sheet: Sheet, parts: Piece[]): Run[] {
  const c = sheet.colours;
  return parts.map((part) => (typeof part === 'string' ? { value: part, type: type.body, fill: c.text } : { value: part.code, type: type.code, fill: c.title, whole: true }));
}

function steps(sheet: Sheet, x: number, y: number, width: number, row: number, list: { tone?: Tone; text: Piece[] }[], first = 1) {
  list.forEach((step, i) => {
    const top = y + i * row;
    sheet.badge(x + 9, top, first + i, step.tone ?? 'ink', sheet.colours.canvas);
    sheet.paragraph(x + 28, top + 4.4, width - 28, pieces(sheet, step.text), sheet.colours.canvas);
  });
}

const fits: Diagram = {
  slug: 'how-fidraq-fits',
  width: 760,
  height: 520,
  title: 'How Fidraq fits between your site and your bank',
  desc:
    'Three columns. On the left: the customer’s browser, your server, and you. In the middle, Fidraq: the checkout, the API and the dashboard. On the right: Mastercard Gateway (MPGS) from your bank, and your bank. ' +
    'Step 1: your server creates a checkout session with POST /v1/checkoutSessions. Step 2: the customer opens the payment page. Step 3: the card number goes from the browser straight into the gateway’s own fields, around Fidraq. ' +
    'Step 4: Fidraq asks the gateway to check 3-D Secure, then to take the payment. Step 5: the gateway asks the banks to approve, and your bank pays the money into your own account. Step 6: Fidraq tells your server with a signed webhook, payment_intent.succeeded. You see every payment in the dashboard.',
  draw(sheet) {
    const c = sheet.colours;
    const left = 24;
    const side = 188;
    const zoneX = 286;
    const zoneW = 206;
    const right = 566;
    const far = 170;
    const rows = [108, 184, 260] as const;
    const h = 64;

    sheet.zone(zoneX, 66, zoneW, 270);
    sheet.wordmark(zoneX + 14, 80, 15, c.zone);

    sheet.node({ x: left, y: rows[0], w: side, h, title: 'Customer’s browser', sub: 'your site or a payment link', browser: true });
    sheet.node({ x: left, y: rows[1], w: side, h, title: 'Your server', sub: 'holds your secret key' });
    sheet.node({ x: left, y: rows[2], w: side, h, title: 'You', sub: 'sign in with an email code' });

    const inner = { x: zoneX + 12, w: zoneW - 24, h, surface: 'inner' as const };
    sheet.node({ ...inner, y: rows[0], title: 'Checkout', sub: 'the payment page' });
    sheet.node({ ...inner, y: rows[1], title: 'API', sub: 'REST and webhooks' });
    sheet.node({ ...inner, y: rows[2], title: 'Dashboard', sub: 'every payment, each try' });

    const gateY = (rows[0] + rows[1]) / 2;
    sheet.node({ x: right, y: gateY, w: far, h, title: 'Mastercard Gateway', sub: 'MPGS, from your bank' });
    sheet.node({ x: right, y: rows[2], w: far, h, title: 'Your bank', sub: 'pays into your account' });

    const a = left + side;
    const b = inner.x;
    const gate = right + far / 2;
    const middle = h / 2;
    sheet.arrow([[a, rows[0] + middle], [b, rows[0] + middle]], { badge: 2 });
    sheet.arrow([[a, rows[1] + 20], [b, rows[1] + 20]], { badge: 1 });
    sheet.arrow([[b, rows[1] + 44], [a, rows[1] + 44]], { badge: 6 });
    sheet.arrow([[a, rows[2] + middle], [b, rows[2] + middle]]);
    sheet.arrow([[left + side / 2, rows[0]], [left + side / 2, 40], [gate, 40], [gate, gateY]], { tone: 'card', badge: 3, label: 'the card number' });
    sheet.arrow([[zoneX + zoneW, gateY + middle], [right, gateY + middle]], { badge: 4 });
    sheet.arrow([[gate, gateY + h], [gate, rows[2]]], { badge: 5 });

    sheet.line([24, 364], [736, 364], c.border);
    const column = 344;
    steps(sheet, 24, 390, column, 44, [
      { text: ['Your server creates a checkout session:', { code: 'POST /v1/checkoutSessions' }] },
      { text: ['The customer opens the payment page, from your site or from a payment link you sent.'] },
      { tone: 'card', text: ['The card number goes straight into the gateway’s own fields. It never reaches Fidraq.'] },
    ]);
    steps(
      sheet,
      392,
      390,
      column,
      44,
      [
        { text: ['Fidraq asks the gateway to check 3-D Secure with the customer’s bank, then to take the payment.'] },
        { text: ['The gateway asks the banks to approve. Your bank pays the money into your own account.'] },
        { text: ['Fidraq tells your server with a signed webhook:', { code: 'payment_intent.succeeded' }] },
      ],
      4,
    );
  },
};

const cardAndMoney: Diagram = {
  slug: 'card-data-and-money',
  width: 760,
  height: 492,
  title: 'Where the card number and the money go',
  desc:
    'Two lanes with Fidraq between them, touching neither. Top lane, the card number: the customer types it in the browser, inside fields that belong to the gateway, and it goes to Mastercard Gateway (MPGS) and then to the banks. ' +
    'Middle: Fidraq gets a session id from the gateway, the card’s brand and expiry, and a masked number that shows only the first 6 and last 4 digits, and asks the gateway to check 3-D Secure and to pay. It never has the card number, the security code, the money or any balance. ' +
    'Bottom lane, the money: it goes from the customer’s bank to your bank and into your bank account.',
  draw(sheet) {
    const c = sheet.colours;
    const card = c.tones.card;
    const cols = [24, 324, 558] as const;
    const widths = [244, 178, 178] as const;

    const heading = (y: number, tone: Tone, lead: string, rest: string) => {
      sheet.phrase(24, y, [{ value: lead, type: type.title, fill: c.tones[tone].text }, { value: `\u2002${rest}`, type: type.body, fill: c.muted }], c.canvas);
    };

    heading(44, 'card', 'The card number', 'goes to the gateway and the banks, around Fidraq');
    const top = 62;
    const tall = 110;
    sheet.rect(cols[0], top, widths[0], tall, 10, c.node, c.border);
    sheet.chrome(cols[0], top, widths[0], c.node);
    sheet.text(cols[0] + 14, top + 37, 'Customer’s browser', type.title, c.title, c.node);
    const frame = { x: cols[0] + 12, y: top + 50, w: widths[0] - 24, h: 48 };
    const soft = mix(card.line, c.node, 0.08);
    sheet.rect(frame.x, frame.y, frame.w, frame.h, 7, soft, card.line, '3 3');
    sheet.text(frame.x + 12, frame.y + 19, 'The gateway’s own fields', type.label, card.text, soft);
    sheet.text(frame.x + 12, frame.y + 37, '5123 4500 0000 0008', type.code, c.title, soft);

    const lane = frame.y + frame.h / 2;
    const nodeTop = lane - 36;
    const nodeEnd = lane + 36;
    sheet.node({ x: cols[1], y: nodeTop, w: widths[1], h: 72, title: 'Mastercard Gateway', sub: 'MPGS, from your bank' });
    sheet.node({ x: cols[2], y: nodeTop, w: widths[2], h: 72, title: 'The banks', sub: 'yours asks the customer’s' });
    sheet.arrow([[frame.x + frame.w, lane], [cols[1], lane]], { tone: 'card' });
    sheet.arrow([[cols[1] + widths[1], lane], [cols[2], lane]], { tone: 'card' });

    const band = { y: 228, h: 126 };
    sheet.zone(24, band.y, 712, band.h);
    sheet.wordmark(38, band.y + 20, 18, c.zone);
    sheet.paragraph(38, band.y + 67, widths[0] - 28, pieces(sheet, ['Runs the payment between the two lanes and touches neither.']), c.zone);
    const down = cols[1] + 62;
    const up = cols[1] + 118;
    sheet.arrow([[down, nodeEnd], [down, band.y]]);
    sheet.arrow([[up, band.y], [up, nodeEnd]]);
    const between = (nodeEnd + band.y) / 2 + 4;
    sheet.text(down - 12, between, 'a session id', type.label, c.title, c.canvas, { anchor: 'end' });
    sheet.text(up + 12, between, '3-D Secure, then pay', type.label, c.title, c.canvas);

    const tell = (column: 1 | 2, lead: string, lines: Piece[]) => {
      const x = cols[column] + 14;
      const room = widths[column] - 28;
      sheet.text(x, band.y + 31, lead, type.strong, c.title, c.zone, { within: room });
      lines.forEach((line, i) => {
        const [run] = pieces(sheet, [line]);
        if (run) sheet.text(x, band.y + 52 + i * 18, run.value, run.type, run.fill, c.zone, { within: room });
      });
    };
    tell(1, 'What Fidraq gets', ['A session id', 'The brand and expiry', 'A masked number:', { code: '512345xxxxxx0008' }]);
    tell(2, 'What Fidraq never has', ['The card number', 'The security code', 'The money or a balance']);

    heading(394, 'money', 'The money', 'goes from bank to bank, into your account');
    const low = 412;
    sheet.node({ x: cols[0], y: low, w: widths[0], h: 56, title: 'Customer’s bank', sub: 'approves the payment' });
    sheet.node({ x: cols[1], y: low, w: widths[1], h: 56, title: 'Your bank', sub: 'gave you the gateway' });
    sheet.node({ x: cols[2], y: low, w: widths[2], h: 56, title: 'Your bank account', sub: 'never Fidraq’s' });
    sheet.arrow([[cols[0] + widths[0], low + 28], [cols[1], low + 28]], { tone: 'money' });
    sheet.arrow([[cols[1] + widths[1], low + 28], [cols[2], low + 28]], { tone: 'money' });
  },
};

export const diagrams: Diagram[] = [fits, cardAndMoney];

export const themes: Theme[] = ['light', 'dark'];

export function draw(diagram: Diagram, theme: Theme, lettering: Lettering): string {
  const sheet = new Sheet(diagram.slug, theme, lettering, diagram.width, diagram.height, diagram.title, diagram.desc);
  diagram.draw(sheet);
  return sheet.svg();
}
