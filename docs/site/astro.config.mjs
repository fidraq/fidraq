import starlight from '@astrojs/starlight';
import { defineConfig } from 'astro/config';
import starlightLlmsTxt from 'starlight-llms-txt';
import { sidebarLabel } from './src/lib/i18n.ts';
import { linkCheck } from './src/lib/linkcheck.ts';
import { referenceSidebar } from './src/lib/sidebar.ts';

export default defineConfig({
  site: 'https://docs.fidraq.com',
  trailingSlash: 'always',
  prefetch: { prefetchAll: true, defaultStrategy: 'hover' },
  integrations: [
    starlight({
      title: { en: 'Fidraq docs', ar: 'وثائق فِضْرَق' },
      description: 'Take card payments with Fidraq: hosted checkout, a REST API and signed webhooks.',
      favicon: '/favicon.svg',
      defaultLocale: 'root',
      locales: {
        root: { label: 'English', lang: 'en' },
        ar: { label: 'العربية', lang: 'ar', dir: 'rtl' },
      },
      customCss: ['@fidraq/brand/fonts.css', '@fidraq/brand/tokens.css', './src/styles/theme.css'],
      components: {
        Head: './src/components/Head.astro',
        Header: './src/components/Header.astro',
        PageTitle: './src/components/PageTitle.astro',
      },
      expressiveCode: {
        themes: ['github-dark-default'],
        useStarlightUiThemeColors: false,
        useStarlightDarkModeSwitch: false,
        defaultProps: { frame: 'code' },
        styleOverrides: {
          borderRadius: '10px',
          borderColor: 'var(--fd-code-border)',
          codeBackground: 'var(--fd-code-bg)',
          codeFontFamily: 'var(--fd-font-mono)',
          codeFontSize: '0.8125rem',
          codeLineHeight: '1.7',
          codePaddingBlock: '1rem',
          codePaddingInline: '1.125rem',
          uiFontFamily: 'var(--sl-font)',
          frames: {
            editorBackground: 'var(--fd-code-bg)',
            editorTabBarBackground: 'var(--fd-code-bar)',
            editorActiveTabBackground: 'var(--fd-code-bar)',
            editorActiveTabForeground: '#e6e9f0',
            editorActiveTabIndicatorBottomColor: 'transparent',
            editorActiveTabIndicatorTopColor: 'transparent',
            editorTabBarBorderBottomColor: 'var(--fd-code-border)',
            terminalBackground: 'var(--fd-code-bg)',
            terminalTitlebarBackground: 'var(--fd-code-bar)',
            terminalTitlebarDotsOpacity: '0',
            frameBoxShadowCssValue: 'none',
            inlineButtonBackground: '#ffffff',
            inlineButtonForeground: '#e6e9f0',
            inlineButtonBorder: 'rgb(255 255 255 / 0.18)',
            tooltipSuccessBackground: '#c9371d',
          },
        },
      },
      plugins: [
        starlightLlmsTxt({
          projectName: 'Fidraq',
          description:
            'Fidraq is an open-source payments server. Merchants create checkout sessions over a REST API with a secret key, send customers to a hosted page, and confirm payments with signed webhooks. The API is described in OpenAPI at https://docs.fidraq.com/openapi/payments-v1.yaml, and every page is also served as Markdown by adding .md to its address.',
          exclude: ['ar/**'],
        }),
      ],
      sidebar: [
        {
          ...sidebarLabel('sidebar.start'),
          items: ['quickstart', 'ai-agents', 'api-keys'],
        },
        {
          ...sidebarLabel('sidebar.accept'),
          items: ['checkout-modes', 'idempotency'],
        },
        {
          ...sidebarLabel('sidebar.after'),
          items: ['webhooks', 'errors', 'going-live'],
        },
        {
          ...sidebarLabel('sidebar.selfhost'),
          items: ['self-host/compose', 'self-host/kubernetes'],
        },
        referenceSidebar(),
      ],
      routeMiddleware: './src/routeData.ts',
    }),
    linkCheck(),
  ],
});
