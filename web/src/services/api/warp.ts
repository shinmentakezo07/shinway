/**
 * Cloudflare WARP management API
 */

import { apiClient } from './client';

export interface WarpSidecarStatus {
  applicable: boolean;
  ready: boolean;
  health_url?: string;
  detail?: string;
  managed: boolean;
  starting: boolean;
  can_start: boolean;
  can_stop: boolean;
  pool_size?: number;
  running?: number;
  launcher?: string;
  log_path?: string;
  last_error?: string;
}

export interface WarpEgressResult {
  ok: boolean;
  ip?: string;
  warp?: string;
  loc?: string;
  colo?: string;
  latency_ms?: number;
  error?: string;
  proxy_url?: string;
}

export interface WarpStatus {
  proxy_url: string;
  warp_enabled: boolean;
  mode: 'inherit' | 'direct' | 'proxy' | 'invalid' | string;
  endpoint: string;
  local: boolean;
  reachable: boolean;
  reachable_error?: string;
  sidecar: WarpSidecarStatus;
  egress?: WarpEgressResult;
}

export const warpApi = {
  getStatus: (test = false) =>
    apiClient.get<WarpStatus>(test ? '/warp/status?test=1' : '/warp/status'),
  test: (proxyUrl?: string) =>
    apiClient.post<WarpEgressResult>(
      '/warp/test',
      proxyUrl === undefined ? {} : { proxy_url: proxyUrl }
    ),
  save: (enabled: boolean, endpoint: string) =>
    apiClient.put<{ status: string; 'proxy-url': string }>('/warp', { enabled, endpoint }),
  startSidecar: () => apiClient.post<WarpStatus>('/warp/sidecar/start', {}),
  stopSidecar: () => apiClient.post<WarpStatus>('/warp/sidecar/stop', {}),
  restartSidecar: () => apiClient.post<WarpStatus>('/warp/sidecar/restart', {}),
  setPoolSize: (size: number) => apiClient.put<WarpStatus>('/warp/pool-size', { size }),
};
