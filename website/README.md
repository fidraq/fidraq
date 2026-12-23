# Fidraq website

The marketing site at fidraq.com, in English and Arabic. It is a static Astro site that shares its colours, fonts and wordmarks with the dashboard and the docs through `packages/brand`.

## Work on it

```sh
mise run dev:website
```

The site opens on http://localhost:4322. `mise run lint:website` builds it the way CI does.

## Where the pictures and numbers come from

Nothing on the page is drawn by hand. Every screenshot, every request and response, and the timing under the payment story come from one real test payment per language, made on the Mastercard test gateway by the same setup the end-to-end tests use.

```sh
mise run record:website
```

That one command starts Fidraq in containers, pays 15.000 BHD in English and again in Arabic, and rewrites everything in `src/recording`: the phone and desktop screenshots in light and dark, the payment link previews, and `recording.json` with the recorded exchanges and the time from the bank's yes to the webhook. Run it again whenever the product changes; it replaces the old files and is safe to repeat. It needs everything `mise run test:e2e` needs: Docker, the tunnel and the test merchant. If the end-to-end tunnel is busy, it waits its turn.

The phone screenshots are taken with an iPhone profile at 3x and come out at 402 by 874 points, which is exactly the screen of the iPhone 18 Pro frame they sit in. The page itself gets 402 by 812; the top 62 points, where the camera island is, are filled with the page's own top colour.

The phone frames in `src/assets/apple-bezels` are Apple's official iPhone 18 Pro bezels (Silver on the light theme, Black on the dark theme), used as they are under Apple's terms: not recoloured, cropped or redrawn. The site only resizes them and places the screenshot inside the screen opening.

The shop name, "Dar Al-Bunn Coffee" and «دار البن», is set only inside the recording. The recording stops and writes nothing if it sees anything shaped like a secret, and it replaces the test merchant's ids with x characters before saving.

### Real iOS Safari stills

```sh
FIDRAQ_SAFARI=1 mise run record:website
```

With that variable and an "iPhone 18 Pro" simulator installed, the recording also opens the paid checkout in the simulator's Safari and saves stills to `.record/safari`, which git ignores. They are not on the site yet: Safari reaches the test tunnel through a local helper, so its address bar says "localhost". The simulator is shut down when the recording ends.
