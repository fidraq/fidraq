import { describe, expect, test } from 'bun:test';
import { scenes, strayMarkup } from './stray.ts';
import { wordmarks } from './wordmark.ts';

describe('stray dot', () => {
  test('each wordmark keeps every dot but the one that rolled away', () => {
    expect(scenes.en.kept).toBe('');
    expect(scenes.ar.kept.match(/M/g)?.length).toBe(wordmarks.ar.dot.match(/M/g)!.length - 1);
  });

  test('the dot people can nudge is a named button they can reach with the keyboard', () => {
    const markup = strayMarkup('ar', { label: 'أعد النقطة "الآن" & <هنا>' });
    expect(markup).toContain('role="button" tabindex="0" aria-label="أعد النقطة &quot;الآن&quot; &amp; &lt;هنا&gt;"');
    expect(markup).not.toContain('aria-hidden');
  });

  test('the still picture is hidden from screen readers and cannot take focus', () => {
    const markup = strayMarkup('en', { width: 240 });
    expect(markup).toContain('aria-hidden="true"');
    expect(markup).toContain('width="240" height="74"');
    expect(markup).not.toContain('tabindex');
  });
});
