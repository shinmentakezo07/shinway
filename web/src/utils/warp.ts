/**
 * Helpers for the WARP management page.
 */

export const WARP_LOCAL_CLIENT_URL = 'warp';
export const WARP_LOCAL_SIDECAR_URL = 'warp://127.0.0.1:1080';

export interface WarpEndpointPreset {
  id: string;
  labelKey: string;
  value: string;
}

export const WARP_ENDPOINT_PRESETS: WarpEndpointPreset[] = [
  { id: 'sidecar', labelKey: 'warp_page.presets.sidecar', value: WARP_LOCAL_SIDECAR_URL },
  { id: 'client', labelKey: 'warp_page.presets.client', value: WARP_LOCAL_CLIENT_URL },
];

export function normalizeWarpEndpointInput(raw: string): string {
  return raw.trim();
}

/**
 * Validates an endpoint accepted by the WARP page. An empty value is valid
 * because enabling WARP with an empty endpoint falls back to the local
 * WARP client shorthand.
 */
export function isWarpEndpointValid(raw: string): boolean {
  const value = raw.trim();
  if (value === '') return true;
  const lower = value.toLowerCase();
  if (lower === 'warp' || lower.startsWith('warp://')) return true;
  return /^(socks5h?|https?):\/\/[^\s/]+/i.test(value);
}

export function effectiveWarpEndpoint(raw: string): string {
  const value = raw.trim();
  return value === '' ? WARP_LOCAL_CLIENT_URL : value;
}

export function isWarpActive(warp: string | undefined | null): boolean {
  const lower = (warp ?? '').trim().toLowerCase();
  return lower === 'on' || lower === 'plus';
}
