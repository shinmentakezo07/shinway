export function isRawCredentialToken(value: string): boolean {
  const trimmed = value.trim();
  if (!trimmed) return false;
  if (/^(sk-|oc_|oc-|sess-|tok_|key_)/i.test(trimmed)) return true;
  return /^[A-Za-z0-9_-]{28,}$/.test(trimmed);
}

export function maskCredentialKey(key: string): string {
  if (!key) return '(none)';
  if (key.length <= 8) return key;
  return `${key.slice(0, 4)}…${key.slice(-4)}`;
}

/**
 * Formats the upstream credential for a usage log row. Custom key names and
 * account identifiers are shown verbatim, while raw provider tokens are masked.
 */
export function formatUpstreamCredential(source?: string, clientKey?: string): string {
  const trimmed = (source ?? '').trim();
  if (trimmed) {
    return isRawCredentialToken(trimmed) ? maskCredentialKey(trimmed) : trimmed;
  }
  return maskCredentialKey(clientKey ?? '');
}
