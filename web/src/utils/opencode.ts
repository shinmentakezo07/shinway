/**
 * Helpers for the OpenCode management page.
 */

import type { OpenCodeCatalogModel, OpenCodeModelConfig } from '@/services/api/opencode';

export const OPENCODE_DEFAULT_BASE_URL = 'https://opencode.ai/inference/openai/v1';
export const OPENCODE_ANONYMOUS_API_KEY = 'public';

export function isAnonymousOpenCodeKey(key: string | undefined | null): boolean {
  return (key ?? '').trim().toLowerCase() === OPENCODE_ANONYMOUS_API_KEY;
}

export function maskOpenCodeKey(key: string): string {
  const trimmed = key.trim();
  if (!trimmed) return '';
  if (trimmed.length <= 8) return '*'.repeat(trimmed.length);
  return `${trimmed.slice(0, 4)}…${trimmed.slice(-4)}`;
}

export function openCodeModelIsFree(model: { name?: string; alias?: string }): boolean {
  const text = `${model.name ?? ''} ${model.alias ?? ''}`.toLowerCase();
  return text.includes('free');
}

export function buildSelectedOpenCodeModels(
  ids: string[],
  existing: OpenCodeModelConfig[] = []
): OpenCodeModelConfig[] {
  const existingByName = new Map(existing.map((model) => [model.name, model]));
  const seen = new Set<string>();
  const models: OpenCodeModelConfig[] = [];
  for (const rawId of ids) {
    const id = rawId.trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    models.push(existingByName.get(id) ?? { name: id, alias: id });
  }
  return models;
}

export function freeCatalogModelIds(models: OpenCodeCatalogModel[]): string[] {
  return models.filter((model) => model.free).map((model) => model.id);
}

export function formatContextLength(context?: number): string {
  if (!context || context <= 0) return '';
  if (context >= 1_000_000) return `${(context / 1_000_000).toFixed(1).replace(/\.0$/, '')}M`;
  if (context >= 1_000) return `${Math.round(context / 1_000)}K`;
  return `${context}`;
}
