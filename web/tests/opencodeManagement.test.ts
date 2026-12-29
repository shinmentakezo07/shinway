import { describe, expect, test } from 'bun:test';
import {
  OPENCODE_DEFAULT_BASE_URL,
  buildSelectedOpenCodeModels,
  freeCatalogModelIds,
  formatContextLength,
  isAnonymousOpenCodeKey,
  maskOpenCodeKey,
  openCodeModelIsFree,
} from '../src/utils/opencode';

describe('OpenCode management helpers', () => {
  test('masks API keys', () => {
    expect(maskOpenCodeKey('oc-abcdefghijklmnop')).toBe('oc-a…mnop');
    expect(maskOpenCodeKey('short')).toBe('*****');
    expect(maskOpenCodeKey('')).toBe('');
  });

  test('detects free models by name or alias', () => {
    expect(openCodeModelIsFree({ name: 'deepseek-v4.1-flash-free' })).toBe(true);
    expect(openCodeModelIsFree({ name: 'glm-5.3' })).toBe(false);
    expect(openCodeModelIsFree({ name: 'custom', alias: 'my-free-alias' })).toBe(true);
  });

  test('builds model configs preserving existing entries', () => {
    const existing = [{ name: 'deepseek-v4.1-flash-free', alias: 'ds', 'display-name': 'DS' }];
    const models = buildSelectedOpenCodeModels(
      ['deepseek-v4.1-flash-free', 'glm-5.3', 'glm-5.3', ''],
      existing
    );
    expect(models).toEqual([
      { name: 'deepseek-v4.1-flash-free', alias: 'ds', 'display-name': 'DS' },
      { name: 'glm-5.3', alias: 'glm-5.3' },
    ]);
  });

  test('returns free catalog ids and default base URL', () => {
    expect(
      freeCatalogModelIds([
        { id: 'a-free', name: 'A', free: true },
        { id: 'b', name: 'B', free: false },
        { id: 'c-free', name: 'C', free: true },
      ])
    ).toEqual(['a-free', 'c-free']);
    expect(OPENCODE_DEFAULT_BASE_URL).toBe('https://opencode.ai/inference/openai/v1');
  });

  test('recognizes anonymous public credentials', () => {
    expect(isAnonymousOpenCodeKey('public')).toBe(true);
    expect(isAnonymousOpenCodeKey(' PUBLIC ')).toBe(true);
    expect(isAnonymousOpenCodeKey('oc-abc')).toBe(false);
  });

  test('formats context lengths', () => {
    expect(formatContextLength(200000)).toBe('200K');
    expect(formatContextLength(1048576)).toBe('1M');
    expect(formatContextLength(1500000)).toBe('1.5M');
    expect(formatContextLength(4096)).toBe('4K');
    expect(formatContextLength(0)).toBe('');
  });
});
