/**
 * OpenCode (Zen) management API
 */

import { apiClient } from './client';
import type { WarpStatus } from './warp';

export interface OpenCodeModelConfig {
  name: string;
  alias?: string;
  'display-name'?: string;
  'max-context-length'?: number;
  'force-mapping'?: boolean;
  'is-compat'?: boolean;
}

export interface OpenCodeKey {
  'api-key': string;
  name?: string;
  'base-url': string;
  models: OpenCodeModelConfig[];
  prefix?: string;
  weight?: number;
  'proxy-url'?: string;
  'disable-cooling'?: boolean;
}

export interface OpenCodeKeyStatus {
  index: number;
  api_key: string;
  name?: string;
  api_key_masked: string;
  anonymous?: boolean;
  base_url: string;
  prefix?: string;
  weight?: number;
  models: OpenCodeModelConfig[];
  free_models: string[];
  model_count: number;
  auth_index?: string;
  proxy_url?: string;
  effective_proxy_url?: string;
  warp_egress?: boolean;
}

export interface OpenCodeCatalogModel {
  id: string;
  name: string;
  free: boolean;
  context?: number;
  reasoning?: boolean;
  tool_call?: boolean;
}

export interface OpenCodeStatus {
  keys: OpenCodeKeyStatus[];
  model_count: number;
  free_model_count: number;
  warp: WarpStatus;
  auto_ready: boolean;
  needs_setup: boolean;
}

export interface OpenCodeAutoSetupResponse {
  status: string;
  changed: boolean;
  warp: WarpStatus;
}

export const opencodeApi = {
  getStatus: () => apiClient.get<OpenCodeStatus>('/opencode/status'),
  getModels: () => apiClient.get<{ models: OpenCodeCatalogModel[] }>('/opencode/models'),
  autoSetup: (force = false) =>
    apiClient.post<OpenCodeAutoSetupResponse>('/opencode/auto-setup', { force }),
  getKeys: () => apiClient.get<{ 'zen-api-key': OpenCodeKeyStatus[] }>('/zen-api-key'),
  putKeys: (keys: OpenCodeKey[]) => apiClient.put('/zen-api-key', keys),
  patchKey: (index: number, value: Partial<OpenCodeKey>) =>
    apiClient.patch('/zen-api-key', { index, value }),
  deleteKey: (index: number) => apiClient.delete(`/zen-api-key?index=${index}`),
};
