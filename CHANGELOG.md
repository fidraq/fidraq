# Changelog

## [0.1.0-rc.7](https://github.com/fidraq/fidraq/compare/v0.1.0-rc.6...v0.1.0-rc.7) (2027-01-02)


### Features

* **checkout:** shared links preview the checkout's real state ([#61](https://github.com/fidraq/fidraq/issues/61)) ([cb4d494](https://github.com/fidraq/fidraq/commit/cb4d494b78b07768aa8837252840adfb0d7d8d25))


### Fixes

* **checkout:** a bank check with no answer ends by itself ([#63](https://github.com/fidraq/fidraq/issues/63)) ([976f98c](https://github.com/fidraq/fidraq/commit/976f98c7171bb0eee9f15fe34b2839300c4b5ea1))
* **checkout:** the card form never moves the cursor by itself ([#60](https://github.com/fidraq/fidraq/issues/60)) ([8bd07a3](https://github.com/fidraq/fidraq/commit/8bd07a379e9d53d4c3a6495b3e09b7fa1905796d))
* **checkout:** the payment link preview shows every box the customer will fill in ([#58](https://github.com/fidraq/fidraq/issues/58)) ([4f9c544](https://github.com/fidraq/fidraq/commit/4f9c544835d5501eab319f5dd1b07d8f44df7631))
* **payments:** read the time inside the create transaction ([#62](https://github.com/fidraq/fidraq/issues/62)) ([913e3ed](https://github.com/fidraq/fidraq/commit/913e3ed33214005b4d75259f08fde27422072f08))

## [0.1.0-rc.6](https://github.com/fidraq/fidraq/compare/v0.1.0-rc.5...v0.1.0-rc.6) (2027-01-01)


### ⚠ BREAKING CHANGES

* **api:** freeze the v0.1 API: one wire shape, REST only, a publishable key, gateway requests in the dashboard ([#47](https://github.com/fidraq/fidraq/issues/47))

### Features

* **api:** freeze the v0.1 API: one wire shape, REST only, a publishable key, gateway requests in the dashboard ([#47](https://github.com/fidraq/fidraq/issues/47)) ([d183c0b](https://github.com/fidraq/fidraq/commit/d183c0baf21c12208d9f77b6a95d9135784c1fdf))
* **checkout:** a payment link opens straight into its checkout ([#54](https://github.com/fidraq/fidraq/issues/54)) ([1507e91](https://github.com/fidraq/fidraq/commit/1507e91fb56f9c6a65b0b99d36f2f5f6da0ec827))


### Fixes

* **checkout:** only the box with the cursor looks focused, also when it is ours ([#57](https://github.com/fidraq/fidraq/issues/57)) ([cbb2d54](https://github.com/fidraq/fidraq/commit/cbb2d5417b9f677b39a8a6900a53b3cb1f3317ff))
* **checkout:** the embedded checkout no longer jumps when it first appears ([#55](https://github.com/fidraq/fidraq/issues/55)) ([b75842a](https://github.com/fidraq/fidraq/commit/b75842ad9c297b2f252b45928c19ab19b9a9d296))
* **deps:** patch the OpenTelemetry exporters, glob and minimatch advisories ([#49](https://github.com/fidraq/fidraq/issues/49)) ([c553d54](https://github.com/fidraq/fidraq/commit/c553d54972947435921b5cd457a28236b537769e))
* **diwan:** answer 404 for paths that are not the dashboard's ([#51](https://github.com/fidraq/fidraq/issues/51)) ([c81f42b](https://github.com/fidraq/fidraq/commit/c81f42beed2df7d3c4b299742a73e26e0c10184b))
* **khazina:** no database connect, ping or startup step can hang past 2 seconds ([#46](https://github.com/fidraq/fidraq/issues/46)) ([a049c65](https://github.com/fidraq/fidraq/commit/a049c65c241a0530902123dfc3c48158c99cbc23))

## [0.1.0-rc.5](https://github.com/fidraq/fidraq/compare/v0.1.0-rc.4...v0.1.0-rc.5) (2026-12-27)


### ⚠ BREAKING CHANGES

* **chart:** safer Postgres defaults, a locked-down restore check, and a chart that refuses broken values ([#40](https://github.com/fidraq/fidraq/issues/40))

### Features

* **chart:** safer Postgres defaults, a locked-down restore check, and a chart that refuses broken values ([#40](https://github.com/fidraq/fidraq/issues/40)) ([7cbfedd](https://github.com/fidraq/fidraq/commit/7cbfedd91c3049d8de306efc57651d5f0bae530d))


### Fixes

* **checkout:** never start a payment without the card's security code ([#45](https://github.com/fidraq/fidraq/issues/45)) ([64e0b15](https://github.com/fidraq/fidraq/commit/64e0b15b3d7bf0f52674f0fe5d64a4a949bf5844))
* security headers on the dashboard and API, a rate limiter that never locks payers out, and copy fixes ([#44](https://github.com/fidraq/fidraq/issues/44)) ([d11274a](https://github.com/fidraq/fidraq/commit/d11274a7f5ba1d3ea79073cf750a5070ce755258))
* wait for the database writer during switchovers; 503 and one alert if it stays away ([#38](https://github.com/fidraq/fidraq/issues/38)) ([0b4a991](https://github.com/fidraq/fidraq/commit/0b4a99152ebc06de211ef8cd0614162c9efb8041))

## [0.1.0-rc.4](https://github.com/fidraq/fidraq/compare/v0.1.0-rc.3...v0.1.0-rc.4) (2026-12-26)


### ⚠ BREAKING CHANGES

* terms and privacy links per language, and on dashboard sign-in ([#36](https://github.com/fidraq/fidraq/issues/36))

### Features

* a playful not found page with the stray dot on every surface ([#28](https://github.com/fidraq/fidraq/issues/28)) ([91d276d](https://github.com/fidraq/fidraq/commit/91d276d3edaa4a1e1b8fc53f5c883231643e509c))
* **chart:** an opt-in monthly restore check for the backups ([#31](https://github.com/fidraq/fidraq/issues/31)) ([6f77e29](https://github.com/fidraq/fidraq/commit/6f77e29a488b00fe02b1783e9fead54210473a89))
* **chart:** two Postgres pods by default, switching over in seconds on releases ([#24](https://github.com/fidraq/fidraq/issues/24)) ([ce7e19a](https://github.com/fidraq/fidraq/commit/ce7e19a7e666b28ea293c1183c57d9311dc440a0))
* **checkout:** card fields first, one-tap autofill, E.164 phones with errors on the box, 4 KB lighter ([#27](https://github.com/fidraq/fidraq/issues/27)) ([357113c](https://github.com/fidraq/fidraq/commit/357113c974f1e6c79862331afad07832131ffc58))
* one Go renderer for checkout, docs and website cards ([#26](https://github.com/fidraq/fidraq/issues/26)) ([d3c1065](https://github.com/fidraq/fidraq/commit/d3c1065582a5d31efa24676d400ee9506429aaf1))
* terms and privacy links per language, and on dashboard sign-in ([#36](https://github.com/fidraq/fidraq/issues/36)) ([e44c4d4](https://github.com/fidraq/fidraq/commit/e44c4d4a4a5a34b24de3fc8b10860aab27ebc09d))
* **website:** security.txt at /.well-known ([#33](https://github.com/fidraq/fidraq/issues/33)) ([5e1c9f5](https://github.com/fidraq/fidraq/commit/5e1c9f5832b4d364c3d1f59dfed2873ee0f56bfe))
* **website:** terms of use and a privacy notice ([#34](https://github.com/fidraq/fidraq/issues/34)) ([1a02a9f](https://github.com/fidraq/fidraq/commit/1a02a9f69d7bf34ea766dc729e1f472ecc95de68))


### Fixes

* **diwan:** live payment updates wait calmly for the next payment ([#35](https://github.com/fidraq/fidraq/issues/35)) ([c85765f](https://github.com/fidraq/fidraq/commit/c85765ffeaad0cf072eb5cf0f3a1e3be449097d9))
* **khazina:** count payments from zero so the first one after a start shows ([#23](https://github.com/fidraq/fidraq/issues/23)) ([e8f1b10](https://github.com/fidraq/fidraq/commit/e8f1b10f5da0089d87ec986ce108a2d5fca9aa39))


### Docs

* English-only docs, a real Docs tab, and a self-host guide rewritten from production ([#29](https://github.com/fidraq/fidraq/issues/29)) ([a5aa61e](https://github.com/fidraq/fidraq/commit/a5aa61e0ec15e33e28acf6121a16dbc7be4a6e42))

## [0.1.0-rc.3](https://github.com/fidraq/fidraq/compare/v0.1.0-rc.2...v0.1.0-rc.3) (2026-12-26)


### Features

* **api:** our own request id on every response, panics page with it ([3b66c72](https://github.com/fidraq/fidraq/commit/3b66c7206ca177110bccf936bce65fd6b859341a))
* **brand:** share card renderer ([d901771](https://github.com/fidraq/fidraq/commit/d901771e7e0a128699e0cb62cac1c7b60833cfd0))
* **checkout:** sharper link previews at twice the size ([c7a01f0](https://github.com/fidraq/fidraq/commit/c7a01f0a5c50ce3396690b0a9415b019ac7de090))
* **docs:** share cards for every page ([bf75113](https://github.com/fidraq/fidraq/commit/bf751134e8aa9e7e1d461427278778dc38bd9d4b))
* **observability:** page on alerts with a rule, standard OpenTelemetry settings in the chart ([0eba5cb](https://github.com/fidraq/fidraq/commit/0eba5cbc23e1adfe67c2c528e910d3883b379fc3))
* **observability:** page on alerts with a rule, standard OTEL_* variables in the chart ([431dc87](https://github.com/fidraq/fidraq/commit/431dc87b14b25da0ed1728d93b9d4e5a808c02ba))
* share cards for every page, sharper link previews ([058b1aa](https://github.com/fidraq/fidraq/commit/058b1aab87443ceeac916bb780d2c9487ac0af99))
* **website:** share cards from the brand renderer ([955af8a](https://github.com/fidraq/fidraq/commit/955af8a2e0116ae8ad237d64158250eed27159e3))


### Fixes

* **checkout:** drop the space a wrapped line breaks at ([a6e3b3d](https://github.com/fidraq/fidraq/commit/a6e3b3d0071a908e380d8721df470d72b45d1a29))
* **deploy:** restart Postgres when the backup sidecar's settings change ([6649e7a](https://github.com/fidraq/fidraq/commit/6649e7a12eb647ae9bc7bc3ef557ef06661ae68d))
* **deploy:** restart Postgres when the backup sidecar's settings change ([fc58623](https://github.com/fidraq/fidraq/commit/fc58623e826c5151ca445ffd539614c974976f22))
* **observability:** page on alerts right after a restart, standard OTEL_* variables in the chart ([8e2f78b](https://github.com/fidraq/fidraq/commit/8e2f78b4a64a733f0d8ac325eda6001ef6a00236))


### Docs

* **self-host:** a shorter description that fits its share card ([ebd2b94](https://github.com/fidraq/fidraq/commit/ebd2b9458742772dde4d358ca45c9ae91b67d090))
* **self-host:** take a backup, check a restore and undo a mistake without touching the live database ([44b864f](https://github.com/fidraq/fidraq/commit/44b864f815aca0c796922b77a45703f357a19dd3))
* **self-host:** take a backup, check a restore and undo a mistake without touching the live database ([bdbfb40](https://github.com/fidraq/fidraq/commit/bdbfb4089039032a9e1e9036911d31809ba7e4ee))

## [0.1.0-rc.2](https://github.com/fidraq/fidraq/compare/v0.1.0-rc.1...v0.1.0-rc.2) (2026-12-25)


### Features

* **deploy:** self-host on Kubernetes only, with k3s for one server ([29e0d59](https://github.com/fidraq/fidraq/commit/29e0d59b8d71e36c7ef7e5668d8863a409347287))
* **website:** show the k3s and Helm install on the home page ([ee55f78](https://github.com/fidraq/fidraq/commit/ee55f78a93e7bfb88eaa170695c5e90e3b3a85fd))


### Fixes

* **deploy:** backups on S3 with Object Lock, and self-host on Kubernetes only ([0c4d326](https://github.com/fidraq/fidraq/commit/0c4d3268308f6ff9b16b4f9a087140673616b5d1))
* **deploy:** let the backup bucket decide on upload checksums ([b3bc063](https://github.com/fidraq/fidraq/commit/b3bc063c669204e9d386264726ad56f1cf6b7fbf))
* **diwan:** let the payment link editor scroll on a phone ([4d5194c](https://github.com/fidraq/fidraq/commit/4d5194c34017f0f7f0e28646e75fd59355fcab1d))
* **diwan:** let the payment link editor scroll on a phone ([9887837](https://github.com/fidraq/fidraq/commit/98878374c560b2feb1738eb7cbe8eeca42c183e9))


### Docs

* **self-host:** one guide for one server or a cluster, backups on S3 with Object Lock ([5728dae](https://github.com/fidraq/fidraq/commit/5728dae056d5b84121202dde42df20163e7bf846))

## 0.1.0-rc.1 (2026-12-24)


### ⚠ BREAKING CHANGES

* **store:** redesign the schema around payment intents and attempts
* **store:** squash migrations into a single init migration
* the dashboard API proto packages are renamed.
* **payment:** migration 13 replaces decimal amount columns with minor-unit integers without backfilling existing data.
* **payment:** rename billing package

### refactor

* **payment:** rename billing package ([b5aa425](https://github.com/fidraq/fidraq/commit/b5aa4254a356d73f75bc845c6a590401a9cf7653))
* **payment:** store amounts in minor units ([59a597c](https://github.com/fidraq/fidraq/commit/59a597ce90496c1b154e9b17a66c61abdf804d05))
* **store:** redesign the schema around payment intents and attempts ([be60a56](https://github.com/fidraq/fidraq/commit/be60a566bbd0bae17d10abe00ee17a6c04020f6a))
* **store:** squash migrations into a single init migration ([e59d518](https://github.com/fidraq/fidraq/commit/e59d518b83958fa4300c903f4f12cf7d65b471a5))


### Features

* AIP-style APIs, localized errors and emails, public gen/go module ([b8fe2e8](https://github.com/fidraq/fidraq/commit/b8fe2e8971c23dc37dd42158c75eddef5ced3437))
* background jobs on River and alerts that reach a person ([23745e4](https://github.com/fidraq/fidraq/commit/23745e48d63ed9e061592eea6a99e469643e7ba7))
* charge any ISO currency, each through the gateway that takes it ([9cc3591](https://github.com/fidraq/fidraq/commit/9cc3591187dced1835a9530abb6b171070c3f80f))
* **checkout:** a hosted checkout laid out like Stripe's, in our colours ([faf737b](https://github.com/fidraq/fidraq/commit/faf737b9e98c22246a1e64dbd4952ebb7a1a9b89))
* **checkout:** Arabic amounts and font, a tighter phone layout, calmer card fields ([ce8dbe3](https://github.com/fidraq/fidraq/commit/ce8dbe3d9d57878444205bd7ff23213ec1c5e317))
* **checkout:** hosted checkout and payment link pages ([84272c0](https://github.com/fidraq/fidraq/commit/84272c0d4040590162263e959c96e03f219d6233))
* **checkout:** link preview pictures drawn in Go ([4fcc1f7](https://github.com/fidraq/fidraq/commit/4fcc1f7eb5d7e7996199c9ab3d60c0bd0709ce96))
* **checkout:** ui modes, fidraq.js elements and a Stripe-like checkout ([ff40e24](https://github.com/fidraq/fidraq/commit/ff40e24364ae9006e17b24332d0e8a1c1f6aabe4))
* **clients:** MPGS client with sandbox contract tests ([78138b7](https://github.com/fidraq/fidraq/commit/78138b7c6c8d1d0258c1ddf4f06642cb80f2b52a))
* dashboard, payment intents and mise-based dev setup ([#2](https://github.com/fidraq/fidraq/issues/2)) ([a0817f1](https://github.com/fidraq/fidraq/commit/a0817f1c959d38abbfb29db0c97c7ae387323231))
* **deploy:** backups by default with Barman Cloud on Compose and Kubernetes, Postgres 19 ([61d3f8a](https://github.com/fidraq/fidraq/commit/61d3f8a07a1cb5bfef8291966034250fc4c11c71))
* **deploy:** Docker Compose and a Helm chart, safe migrations at start, SMTP-only email ([7a4d777](https://github.com/fidraq/fidraq/commit/7a4d777346b80d246775270d899aa0681899acf5))
* **deploy:** one fidraq-postgres program for backups, restores that never end early, matching locales ([74961b4](https://github.com/fidraq/fidraq/commit/74961b45eec7aca49ead8301698ae4ea7da04416))
* developer docs, one brand for every surface, and a REST sample shop ([b876726](https://github.com/fidraq/fidraq/commit/b876726f3a7b5ea9b8d5fb5665b119fe38010fa5))
* **dev:** typed API clients for dev scripts and e2e, pinned dependencies, RTL fixes ([d162bce](https://github.com/fidraq/fidraq/commit/d162bce87a32c63ad8fb428e1f28209fe7c10f63))
* **diwan:** a full dashboard in Stripe's shape ([a03b05f](https://github.com/fidraq/fidraq/commit/a03b05fe0c2230a0afad0ceb380b362bb38c799f))
* **diwan:** card marks and currency flags ([5077a23](https://github.com/fidraq/fidraq/commit/5077a23cdce72d5507725f376e32ab40f89cecd2))
* **diwan:** every currency the account can charge, starting on its default ([d388cac](https://github.com/fidraq/fidraq/commit/d388cac2b8ea88f988d6db681113f5566dc8a20d))
* **diwan:** Fidraq's design system, theme picker and a calmer sign-in ([e03679d](https://github.com/fidraq/fidraq/commit/e03679d40ed985ec0c4b1e906002ee27649bcbab))
* **diwan:** link expiry says exactly when, and the setup guide says test ([8059e5a](https://github.com/fidraq/fidraq/commit/8059e5a2031b883c2a3b558f6d8e74184762e39d))
* **diwan:** read the API URL at runtime ([0551138](https://github.com/fidraq/fidraq/commit/055113803711458850fa51aba53ada29205533bf))
* **diwan:** scaffolding for the dashboard ([bfde194](https://github.com/fidraq/fidraq/commit/bfde194876a1aac21bb3a2807b2730fef19e44d0))
* **diwan:** welcome page, renames, loading states and a clearer test mode ([4e29f9e](https://github.com/fidraq/fidraq/commit/4e29f9ee789acff8adfa6c213dfee4c59309e259))
* **e2e:** your own Cloudflare tunnels with one command, CI runs queued ([dcd30bd](https://github.com/fidraq/fidraq/commit/dcd30bd2ae61ad39909a30a6545b8e70a6ae01f2))
* **identity:** invite-only sign-in with SIGN_IN_ALLOWED_EMAILS ([33db62e](https://github.com/fidraq/fidraq/commit/33db62e0eda5c8a57648273c3b128827084b8d6f))
* **identity:** invite-only sign-in with SIGN_IN_ALLOWED_EMAILS ([f1bf74a](https://github.com/fidraq/fidraq/commit/f1bf74afc2b53d00a721b48fd7df20961778d79e))
* keep the checkout and API hosts apart ([8db0ca0](https://github.com/fidraq/fidraq/commit/8db0ca0311cd9ceae1f46855a3de34d55d8bc2a8))
* metadata, return URLs on hosted pages and idempotent creates ([e6e11bd](https://github.com/fidraq/fidraq/commit/e6e11bde3dade37f698dcb43eae0c8aba3a9979d))
* MPGS payment updates and Fidraq's own last look ([7f0d106](https://github.com/fidraq/fidraq/commit/7f0d1066b1f03c71bf9df9b0b0d11ed1afbe9ad6))
* onboarding, renames and idempotency keys ([89fdd2a](https://github.com/fidraq/fidraq/commit/89fdd2a8181ce050a9c337595899a3ff13eeebdb))
* outgoing webhooks, events and catch-up ([df7e8fa](https://github.com/fidraq/fidraq/commit/df7e8fa2b6496bf21b17b3ae6bda50ee1adcdd4f))
* **payments:** gateway adapter contract ([46bc328](https://github.com/fidraq/fidraq/commit/46bc328cf29978ab2c13b9d221501b9a06ae619b))
* **payments:** gateway service with verified, race-safe credentials ([f9f226f](https://github.com/fidraq/fidraq/commit/f9f226fd9eaa3652fc9f4be961ed5cbb6201da36))
* **payments:** intent, checkout session and payment link services ([e2f3123](https://github.com/fidraq/fidraq/commit/e2f312310e7bbe8cc35fe6c5f5ef9288a6a8211b))
* **payments:** MPGS adapter with recorded sandbox answers ([279b108](https://github.com/fidraq/fidraq/commit/279b10889016d9c4c662dd6e3fcd9d18f7362eb0))
* **payments:** read the card brands a gateway accepts ([290eed8](https://github.com/fidraq/fidraq/commit/290eed82c54bb61f0ecc358ebd35b763632c7547))
* **payments:** record every gateway request ([7340000](https://github.com/fidraq/fidraq/commit/7340000fa8f70b2ae223dd75b32bcfea70e0970d))
* **payments:** recorder redacts answers and takes its transport ([85a5c3e](https://github.com/fidraq/fidraq/commit/85a5c3e85d6499fc0cc3e5fbd0660350eea0ff08))
* **payments:** transition core and money rules ([3a57a3b](https://github.com/fidraq/fidraq/commit/3a57a3bd99fd1f2b1b2c9841ee0abb54bb779650))
* **publicid:** prefixed base62 ids for the public API ([7152d5f](https://github.com/fidraq/fidraq/commit/7152d5f19c0f10c921b84bacdcac92960639d9a5))
* REST API, 24-hour idempotency keys and OpenAPI ([c4e881a](https://github.com/fidraq/fidraq/commit/c4e881aee441bc91e2f634682b5c34d9e0c4debc))
* secret API keys for the payments API ([9796b10](https://github.com/fidraq/fidraq/commit/9796b10e973818a5d92d4acbc49aeb14357aaee8))
* see inside khazina with OpenTelemetry ([466bf1b](https://github.com/fidraq/fidraq/commit/466bf1babef28f560deb15252f921f4da96e43ab))
* sign in with an emailed code and a cookie session ([0973aa4](https://github.com/fidraq/fidraq/commit/0973aa43b6237550a928a1542087ead17488ff2f))
* **store:** allow one active attempt per payment intent ([cc4e563](https://github.com/fidraq/fidraq/commit/cc4e5633342c3de964cf60219927080cb96c5afa))
* **store:** attempt version, start claim and capture-sent columns; lock sessions by intent ([790f4aa](https://github.com/fidraq/fidraq/commit/790f4aa3d0e440cf7a3eb1afbfe8fa2dac565500))
* the bank's order id on payments, and e2e through the real dashboard ([3c51b7e](https://github.com/fidraq/fidraq/commit/3c51b7e6e5561e320803cd77639d73918972e21f))
* the final checkout, payer details for 3-D Secure, and contact fields ([a52397c](https://github.com/fidraq/fidraq/commit/a52397ca1a5a47a9b7d9ae7b952edad077916f68))
* the merchant picks the default currency, and withdrawn currencies stay readable ([afccedd](https://github.com/fidraq/fidraq/commit/afcceddeab7a434a2ab52786daef10419f2a67a9))
* **website:** fidraq.com, recorded from a real test payment ([16dc34c](https://github.com/fidraq/fidraq/commit/16dc34c9799d02dac0280db811d463d1b41331e1))
* **website:** fidraq.com, recorded from a real test payment ([ee0d8b0](https://github.com/fidraq/fidraq/commit/ee0d8b01c13f302aef0f684da915393ed90de067))
* what the dashboard needs to run a business day to day ([b5ed1bc](https://github.com/fidraq/fidraq/commit/b5ed1bcf662dbd171e62322116b0e8494953912e))


### Fixes

* **checkout:** one guard for every call about an attempt ([16819df](https://github.com/fidraq/fidraq/commit/16819df2eea960cfc090168caccdd5c71222347c))
* **checkout:** restore the page templates ([94323e5](https://github.com/fidraq/fidraq/commit/94323e5e2c906b2e4c26a9d80caf0ddb423a5303))
* **checkout:** second review of the hosted pages, fixed at the root ([0e1ee75](https://github.com/fidraq/fidraq/commit/0e1ee75184579fed37b8fb3e94d0640081df9bb3))
* **ci:** generate paraglide before linting, pin runners to Ubuntu 24.04, and replace the dead invoice e2e spec ([5cb04e7](https://github.com/fidraq/fidraq/commit/5cb04e74f43227d0e9997f882db6809eeade6271))
* **ci:** install diwan's packages before generating paraglide ([a615f97](https://github.com/fidraq/fidraq/commit/a615f979edb1eea15400fda185a1c698a74108fa))
* currencies never move or vanish without someone being told ([5e1f58d](https://github.com/fidraq/fidraq/commit/5e1f58d03de6a86e46b7b0d189d276bd42a77c84))
* **deps:** domutils 4.1.2 through css-select 7.0.0 ([d8626bd](https://github.com/fidraq/fidraq/commit/d8626bdc91aa91936c67ec714caf52e0e0ec0864))
* **deps:** domutils 4.1.2 through css-select 7.0.0 ([c22e56e](https://github.com/fidraq/fidraq/commit/c22e56e628b26765ca655cec1964202ee1b36ef7))
* **dev:** make the dev organization when a fresh database has none ([5197a37](https://github.com/fidraq/fidraq/commit/5197a37941f86819e8963e67d438310af579cae5))
* **diwan:** checking a gateway shows that it is checking ([2cdb99c](https://github.com/fidraq/fidraq/commit/2cdb99c7596ad1ab0976e0e2abea4dafd53b1eb1))
* **diwan:** ignore inlang's generated files in a tracked gitignore ([56557e4](https://github.com/fidraq/fidraq/commit/56557e4192458ea35e26da57e8823de37fcbba94))
* **diwan:** the image builds on a clean checkout ([41a2fe0](https://github.com/fidraq/fidraq/commit/41a2fe0c54464934851c9c561d837f97aa7d40f2))
* **khazina:** keep dev files and test output out of the image build ([e273d0e](https://github.com/fidraq/fidraq/commit/e273d0e41922c41a62d207d393d1deac4d4615f4))
* lint:helm runs under bash on Linux too, and a second run waits for its tunnel ([f0a69ff](https://github.com/fidraq/fidraq/commit/f0a69ffcccea5c43b4faf2abdfbf31004e333af2))
* **money:** accept only plain decimal amounts ([bb49ee8](https://github.com/fidraq/fidraq/commit/bb49ee8935ec7e555b7a31a6c88e5b6061785956))
* **payment:** enforce payment intent state gates ([906ba36](https://github.com/fidraq/fidraq/commit/906ba36832c76476328092ae2a40e854843ff931))
* **server:** read the client IP only through trusted proxies ([eedb933](https://github.com/fidraq/fidraq/commit/eedb933de4e4a96f4a3915fa8b5e5cb38ae9dfd4))
* stop promising that test mode never moves real money ([5d78208](https://github.com/fidraq/fidraq/commit/5d78208445e6b0866df6aaa8171dc7b613d84129))
* **store:** add customer phone, raw decline codes, text request bodies and a status index ([ca8e9ec](https://github.com/fidraq/fidraq/commit/ca8e9ec022827d85121f8ae782763e8234cefb99))
* **store:** close the review's double-charge and locking holes ([b9eb74a](https://github.com/fidraq/fidraq/commit/b9eb74a90707c79a7643d22ae4f28ae2f0cfca27))
* **store:** measure not-found captures from capturing_at and require attempt expiry ([cb26a4e](https://github.com/fidraq/fidraq/commit/cb26a4ed3545d5f0e19a92a69c41311f24e5a19c))


### Speed

* **checkout:** khazina sends its scripts and styles gzip'd itself ([2b2f220](https://github.com/fidraq/fidraq/commit/2b2f22044bd9da67827059965269ef31c0bb32b5))


### Docs

* a README for v0.1 and a security policy ([89da630](https://github.com/fidraq/fidraq/commit/89da630ad026b9a69d696c95b71e8bd6fcf036c5))
* add a summary and re-check failed not-found captures later ([d115940](https://github.com/fidraq/fidraq/commit/d115940e70710cf37d02b6d77d3ee2d0dd50e2e5))
* add checkout limits, lazy prepare, who paid and fixes from the review ([eac52aa](https://github.com/fidraq/fidraq/commit/eac52aaa9ee4fc3e197b67001d1d9ba3deeb3900))
* add sequence diagrams for the card payment and unknown capture flows ([8982a7f](https://github.com/fidraq/fidraq/commit/8982a7f0cb34723ce7064a87372cf8f165c954b6))
* add the payments core v1 design ([ad374ea](https://github.com/fidraq/fidraq/commit/ad374ea4e82641479b4ab1ef192210d82c54e46a))
* complete the payments service interfaces ([8cb4f51](https://github.com/fidraq/fidraq/commit/8cb4f51d9cb7121a23fdc0028435e202216c59bb))
* describe the shared capture, refunds and voids, and what the API exposes in v0.1 ([7ee6901](https://github.com/fidraq/fidraq/commit/7ee6901166957bd3a36684b08e628cde70562317))
* **design:** API style, errors and localization, write safety ([cd3417d](https://github.com/fidraq/fidraq/commit/cd3417d1eb47d2622b0be613c66a8b1be8731b02))
* **design:** MPGS adapter and gateway service as built ([f20e405](https://github.com/fidraq/fidraq/commit/f20e4058d134adcdb145c3e1bddc5ce0f37db0eb))
* **design:** sections 1 to 10 rewritten for v0.1, checked against the code ([680508f](https://github.com/fidraq/fidraq/commit/680508f69b3b441f654629f814a243d44a7062f4))
* explain intent status with parallel attempts and when attempts are canceled ([be172d7](https://github.com/fidraq/fidraq/commit/be172d7a51283cda76dc1f73abb7d83a52ecd6c2))
* fix the unknown capture diagram and write the card flow as a list ([2446bd5](https://github.com/fidraq/fidraq/commit/2446bd5ebebed1d9cc0616979a12bdbaef2acddf))
* list only open risks and point the sandbox check at the Hurl file ([44d6132](https://github.com/fidraq/fidraq/commit/44d6132aba42be427fb5b1a32a20c50a17b0c59f))
* match the design to the Credimax sandbox, add alert delivery, and approve it for v0.1 ([1d88eac](https://github.com/fidraq/fidraq/commit/1d88eacddc91c937b5c05cbfcfbabaf63b4faa01))
* name the RPCs and adapter methods in the payment diagrams ([c5e88bd](https://github.com/fidraq/fidraq/commit/c5e88bdddde666d57bd5f404fd2f3b35d587a807))
* **readme:** describe v0.1 and drop custom domains ([0c80bbd](https://github.com/fidraq/fidraq/commit/0c80bbdc46b1154f03f3c10aa08e45dbae7b5fb9))
* rewrite the summary in plain words ([2fa6fa2](https://github.com/fidraq/fidraq/commit/2fa6fa2d8ab42688411dea81d948f9a84066a9be))
* say tab or device for taking over an attempt ([a5dd9a9](https://github.com/fidraq/fidraq/commit/a5dd9a90fa2ec84d5cda146befd33207c2fcf36f))
* ship the payments core in two releases, Apple Pay in v0.1.1 ([81c7a78](https://github.com/fidraq/fidraq/commit/81c7a786e3b28222f962149bdbd0a8c0d00c2d72))
* show the active attempt when a checkout session opens ([1a2c884](https://github.com/fidraq/fidraq/commit/1a2c884469965da08205737fded1f85bb51e7a5f))
* split the API by caller, and define credentials, callers and attempt requests ([1610f7f](https://github.com/fidraq/fidraq/commit/1610f7f52e10663251320699972602059c7c3c65))


### Build

* version-stamped images that run as non-root, released together from one tag ([49f3213](https://github.com/fidraq/fidraq/commit/49f3213ac69dd050a688479d87d6d6f765d91c91))


### Chores

* rebrand Saftaja to Fidraq ([95425a3](https://github.com/fidraq/fidraq/commit/95425a354f90ce1e30e5f8bd0c09a986eca5feb2))
