import { describe, expect, test } from 'bun:test';
import {
  WARP_ENDPOINT_PRESETS,
  WARP_LOCAL_CLIENT_URL,
  WARP_LOCAL_SIDECAR_URL,
  effectiveWarpEndpoint,
  isWarpActive,
  isWarpEndpointValid,
  normalizeWarpEndpointInput,
} from '../src/utils/warp';

describe('WARP management helpers', () => {
  test('normalizes endpoint input', () => {
    expect(normalizeWarpEndpointInput('  warp://127.0.0.1:1080  ')).toBe(
      'warp://127.0.0.1:1080'
    );
    expect(effectiveWarpEndpoint('   ')).toBe(WARP_LOCAL_CLIENT_URL);
    expect(effectiveWarpEndpoint(' warp://host:1080 ')).toBe('warp://host:1080');
  });

  test('validates supported endpoint forms', () => {
    expect(isWarpEndpointValid('')).toBe(true);
    expect(isWarpEndpointValid('warp')).toBe(true);
    expect(isWarpEndpointValid('WARP://127.0.0.1:1080')).toBe(true);
    expect(isWarpEndpointValid('socks5://127.0.0.1:1080')).toBe(true);
    expect(isWarpEndpointValid('http://proxy.example:8080')).toBe(true);
    expect(isWarpEndpointValid('bad-value')).toBe(false);
    expect(isWarpEndpointValid('warp://')).toBe(true);
  });

  test('detects active WARP egress values', () => {
    expect(isWarpActive('on')).toBe(true);
    expect(isWarpActive('PLUS')).toBe(true);
    expect(isWarpActive('off')).toBe(false);
    expect(isWarpActive(undefined)).toBe(false);
  });

  test('exposes local sidecar and client presets', () => {
    expect(WARP_ENDPOINT_PRESETS.map((preset) => preset.value)).toEqual([
      WARP_LOCAL_SIDECAR_URL,
      WARP_LOCAL_CLIENT_URL,
    ]);
  });
});
