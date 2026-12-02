import { describe, expect, test } from 'bun:test';
import { createElement, useState } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { parse as parseYaml } from 'yaml';
import {
  isWarpProxyUrl,
  nextWarpToggleProxyUrl,
  useVisualConfig,
} from '../src/hooks/useVisualConfig';

describe('visual config WARP proxy', () => {
  test('recognizes the WARP shorthand and custom endpoints', () => {
    expect(isWarpProxyUrl('warp')).toBe(true);
    expect(isWarpProxyUrl(' WARP ')).toBe(true);
    expect(isWarpProxyUrl('warp://host:40000')).toBe(true);
    expect(isWarpProxyUrl('socks5://127.0.0.1:40000')).toBe(false);
    expect(isWarpProxyUrl('')).toBe(false);
  });

  test('restores the last WARP endpoint when the toggle is turned back on', () => {
    expect(nextWarpToggleProxyUrl(true, '', 'warp://127.0.0.1:1080')).toBe(
      'warp://127.0.0.1:1080'
    );
    expect(nextWarpToggleProxyUrl(true, 'socks5://127.0.0.1:1080', 'warp')).toBe('warp');
    expect(nextWarpToggleProxyUrl(true, 'socks5://127.0.0.1:1080', '')).toBe('warp');
    expect(
      nextWarpToggleProxyUrl(false, 'socks5://127.0.0.1:1080', 'warp://127.0.0.1:1080')
    ).toBe('socks5://127.0.0.1:1080');
  });

  test('writes the global proxy-url when WARP is enabled', () => {
    function Harness() {
      const visualConfig = useVisualConfig();
      const [phase, setPhase] = useState(0);

      if (phase === 0) {
        visualConfig.loadVisualValuesFromYaml('proxy-url: ""\n');
        setPhase(1);
      } else if (phase === 1) {
        visualConfig.setVisualValues({ proxyUrl: 'warp' });
        setPhase(2);
      } else {
        return createElement(
          'pre',
          null,
          visualConfig.applyVisualChangesToYaml('proxy-url: ""\n')
        );
      }

      return null;
    }

    const markup = renderToStaticMarkup(createElement(Harness));
    const result = markup
      .slice('<pre>'.length, -'</pre>'.length)
      .replaceAll('&quot;', '"');

    expect(parseYaml(result)).toEqual({ 'proxy-url': 'warp' });
  });
});
