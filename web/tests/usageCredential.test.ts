import { describe, expect, it } from 'bun:test';
import { formatUpstreamCredential, isRawCredentialToken } from '../src/utils/usageCredential';

describe('formatUpstreamCredential', () => {
  it('shows custom key names verbatim', () => {
    expect(formatUpstreamCredential('Main Zen Account', 'client-key')).toBe('Main Zen Account');
  });

  it('masks raw upstream API tokens', () => {
    expect(formatUpstreamCredential('oc_secret1234567890abcdef', '')).toBe('oc_s…cdef');
    expect(isRawCredentialToken('sk-1234567890abcdefghijklmnop')).toBe(true);
  });

  it('falls back to masked client key when source is empty', () => {
    expect(formatUpstreamCredential('', 'client-secret-key-123')).toBe('clie…-123');
    expect(formatUpstreamCredential(undefined, '')).toBe('(none)');
  });
});
