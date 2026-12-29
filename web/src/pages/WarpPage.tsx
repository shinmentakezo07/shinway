import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { useAuthStore, useConfigStore, useNotificationStore } from '@/stores';
import { warpApi, type WarpEgressResult, type WarpStatus } from '@/services/api';
import {
  WARP_ENDPOINT_PRESETS,
  WARP_LOCAL_SIDECAR_URL,
  effectiveWarpEndpoint,
  isWarpActive,
  isWarpEndpointValid,
  normalizeWarpEndpointInput,
} from '@/utils/warp';
import styles from './WarpPage.module.scss';

type BadgeTone = 'success' | 'warning' | 'error' | 'muted';

function StatusRow({
  label,
  value,
  mono = false,
  tone,
}: {
  label: string;
  value: string;
  mono?: boolean;
  tone?: BadgeTone;
}) {
  return (
    <div className={styles.statusRow}>
      <div className={styles.statusLabel}>{label}</div>
      <div className={`${styles.statusValue} ${mono ? styles.mono : ''}`.trim()}>
        {tone ? <span className={`status-badge ${tone}`}>{value}</span> : value}
      </div>
    </div>
  );
}

export function WarpPage() {
  const { t } = useTranslation();
  const auth = useAuthStore();
  const fetchConfig = useConfigStore((state) => state.fetchConfig);
  const updateConfigValue = useConfigStore((state) => state.updateConfigValue);
  const clearCache = useConfigStore((state) => state.clearCache);
  const showNotification = useNotificationStore((state) => state.showNotification);

  const connected = auth.connectionStatus === 'connected';

  const [status, setStatus] = useState<WarpStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [draft, setDraft] = useState({ enabled: false, endpoint: '', dirty: false });
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [egress, setEgress] = useState<WarpEgressResult | null>(null);
  const [sidecarBusy, setSidecarBusy] = useState<string | null>(null);

  const loadStatus = useCallback(
    async (silent = false) => {
      if (!connected) return;
      if (!silent) setLoading(true);
      try {
        const next = await warpApi.getStatus();
        setStatus(next);
        setError(null);
        setDraft((previous) => {
          if (previous.dirty) return previous;
          return { enabled: next.warp_enabled, endpoint: next.proxy_url, dirty: false };
        });
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : String(err ?? '');
        setError(`${t('warp_page.load_failed')}${message ? `: ${message}` : ''}`);
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [connected, t]
  );

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  useEffect(() => {
    if (!connected) return;
    const timer = setInterval(() => {
      void loadStatus(true);
    }, 4000);
    return () => clearInterval(timer);
  }, [connected, loadStatus]);

  useEffect(() => {
    if (!connected) return;
    fetchConfig().catch(() => undefined);
  }, [connected, fetchConfig]);

  const endpointValid = !draft.enabled || isWarpEndpointValid(draft.endpoint);
  const canSave = connected && draft.dirty && endpointValid && !saving;

  const handleSave = useCallback(async () => {
    if (!canSave) return;
    setSaving(true);
    try {
      const endpoint = draft.enabled ? effectiveWarpEndpoint(draft.endpoint) : '';
      const response = await warpApi.save(draft.enabled, endpoint);
      const savedProxyUrl = response?.['proxy-url'] ?? endpoint;
      updateConfigValue('proxy-url', savedProxyUrl);
      clearCache('proxy-url');
      await fetchConfig(true).catch(() => undefined);
      setDraft({
        enabled: draft.enabled,
        endpoint: draft.enabled ? savedProxyUrl : draft.endpoint,
        dirty: false,
      });
      showNotification(t('warp_page.saved'), 'success');
      await loadStatus(true);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      showNotification(
        `${t('warp_page.save_failed')}${message ? `: ${message}` : ''}`,
        'error'
      );
    } finally {
      setSaving(false);
    }
  }, [canSave, clearCache, draft, fetchConfig, loadStatus, showNotification, t, updateConfigValue]);

  const handleTest = useCallback(async () => {
    setTesting(true);
    try {
      const proxyUrl = draft.enabled ? effectiveWarpEndpoint(draft.endpoint) : '';
      const result = await warpApi.test(proxyUrl);
      setEgress(result);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      setEgress({ ok: false, error: message || t('warp_page.egress_failed') });
    } finally {
      setTesting(false);
    }
  }, [draft, t]);

  const handleSidecarAction = useCallback(
    async (action: 'start' | 'stop' | 'restart') => {
      setSidecarBusy(action);
      try {
        const next =
          action === 'start'
            ? await warpApi.startSidecar()
            : action === 'stop'
              ? await warpApi.stopSidecar()
              : await warpApi.restartSidecar();
        setStatus(next);
        showNotification(t(`warp_page.sidecar_${action}ed`), 'success');
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : String(err ?? '');
        showNotification(
          `${t('warp_page.action_failed')}${message ? `: ${message}` : ''}`,
          'error'
        );
        await loadStatus(true);
      } finally {
        setSidecarBusy(null);
      }
    },
    [loadStatus, showNotification, t]
  );

  const sidecar = status?.sidecar;
  const sidecarApplicable = Boolean(sidecar?.applicable);
  const sidecarReady = Boolean(sidecar?.ready);
  const statusTone: BadgeTone = !status
    ? 'muted'
    : status.mode === 'invalid'
      ? 'error'
      : status.warp_enabled
        ? 'success'
        : 'muted';
  const statusLabel = !status
    ? t('common.loading')
    : status.mode === 'invalid'
      ? t('warp_page.status_invalid')
      : status.warp_enabled
        ? t('warp_page.status_enabled')
        : t('warp_page.status_disabled');
  const modeLabel = status
    ? t(`warp_page.mode_${status.mode}`, { defaultValue: status.mode })
    : '-';
  const sidecarLabel = !sidecarApplicable
    ? t('warp_page.sidecar_not_applicable')
    : sidecar?.starting
      ? t('warp_page.sidecar_starting')
      : sidecarReady
        ? t('warp_page.sidecar_ready')
        : t('warp_page.sidecar_not_ready');
  const sidecarTone: BadgeTone = !sidecarApplicable
    ? 'muted'
    : sidecar?.starting
      ? 'warning'
      : sidecarReady
        ? 'success'
        : 'error';

  return (
    <div className={styles.container}>
      <div className={styles.header}>
        <div>
          <h1 className={styles.pageTitle}>{t('warp_page.title')}</h1>
          <p className={styles.subtitle}>{t('warp_page.subtitle')}</p>
        </div>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => void loadStatus()}
          loading={loading}
          disabled={!connected}
        >
          {t('common.refresh')}
        </Button>
      </div>

      {!connected && (
        <div className="status-badge warning">{t('notification.connection_required')}</div>
      )}
      {error && <div className="error-box">{error}</div>}

      <div className={styles.content}>
        <Card
          title={t('warp_page.status_title')}
          extra={<span className={`status-badge ${statusTone}`}>{statusLabel}</span>}
        >
          <div className={styles.statusGrid}>
            <StatusRow
              label={t('warp_page.proxy_url')}
              value={status?.proxy_url || t('warp_page.not_set')}
              mono
            />
            <StatusRow
              label={t('warp_page.resolved_endpoint')}
              value={status?.endpoint || '-'}
              mono
            />
            <StatusRow label={t('warp_page.mode')} value={modeLabel} />
            <StatusRow
              label={t('warp_page.reachable')}
              value={
                status
                  ? status.reachable
                    ? t('warp_page.reachable_yes')
                    : t('warp_page.reachable_no')
                  : '-'
              }
              tone={status ? (status.reachable ? 'success' : 'error') : 'muted'}
            />
            <StatusRow
              label={t('warp_page.sidecar_state')}
              value={sidecarLabel}
              tone={sidecarTone}
            />
          </div>
        </Card>

        <Card title={t('warp_page.config_title')}>
          <div className={styles.toggleRow}>
            <div>
              <div className={styles.rowTitle}>{t('warp_page.enable_label')}</div>
              <div className={styles.rowDesc}>{t('warp_page.enable_desc')}</div>
            </div>
            <ToggleSwitch
              checked={draft.enabled}
              disabled={!connected || saving}
              ariaLabel={t('warp_page.enable_label')}
              onChange={(checked) =>
                setDraft((previous) => ({
                  enabled: checked,
                  endpoint: checked
                    ? normalizeWarpEndpointInput(previous.endpoint) || WARP_LOCAL_SIDECAR_URL
                    : previous.endpoint,
                  dirty: true,
                }))
              }
            />
          </div>
          <Input
            label={t('warp_page.endpoint_label')}
            placeholder={t('warp_page.endpoint_placeholder')}
            value={draft.endpoint}
            onChange={(event) =>
              setDraft((previous) => ({
                ...previous,
                endpoint: event.target.value,
                dirty: true,
              }))
            }
            disabled={!draft.enabled || saving}
            hint={t('warp_page.endpoint_hint')}
            error={!endpointValid ? t('warp_page.endpoint_invalid') : undefined}
          />
          <div className={styles.presets}>
            {WARP_ENDPOINT_PRESETS.map((preset) => (
              <Button
                key={preset.id}
                type="button"
                variant="ghost"
                size="sm"
                disabled={!connected || saving}
                onClick={() =>
                  setDraft({ enabled: true, endpoint: preset.value, dirty: true })
                }
              >
                {t(preset.labelKey)}
              </Button>
            ))}
          </div>
          <div className={styles.actions}>
            <Button onClick={() => void handleSave()} loading={saving} disabled={!canSave}>
              {t('common.save')}
            </Button>
            <Button
              variant="secondary"
              onClick={() => void handleTest()}
              loading={testing}
              disabled={!connected}
            >
              {t('warp_page.test_button')}
            </Button>
          </div>
          {egress && (
            <div className={styles.egress}>
              <div className={styles.egressHeader}>
                <span className={styles.rowTitle}>{t('warp_page.egress_title')}</span>
                <span
                  className={`status-badge ${
                    egress.ok
                      ? isWarpActive(egress.warp)
                        ? 'success'
                        : 'warning'
                      : 'error'
                  }`}
                >
                  {egress.ok
                    ? egress.warp
                      ? t('warp_page.egress_warp_state', { value: egress.warp })
                      : t('warp_page.egress_ok')
                    : t('warp_page.egress_failed')}
                </span>
              </div>
              {egress.ok ? (
                <div className={styles.egressGrid}>
                  <div>
                    <span className={styles.egressLabel}>{t('warp_page.egress_ip')}</span>
                    <span className={styles.mono}>{egress.ip || '-'}</span>
                  </div>
                  <div>
                    <span className={styles.egressLabel}>{t('warp_page.egress_location')}</span>
                    <span>{[egress.loc, egress.colo].filter(Boolean).join(' / ') || '-'}</span>
                  </div>
                  <div>
                    <span className={styles.egressLabel}>{t('warp_page.egress_latency')}</span>
                    <span>
                      {egress.latency_ms !== undefined ? `${egress.latency_ms} ms` : '-'}
                    </span>
                  </div>
                </div>
              ) : (
                <div className="error-box">{egress.error || t('warp_page.egress_failed')}</div>
              )}
            </div>
          )}
        </Card>

        <Card title={t('warp_page.sidecar_title')}>
          {!sidecarApplicable ? (
            <p className={styles.mutedText}>{t('warp_page.sidecar_not_applicable')}</p>
          ) : (
            <>
              <div className={styles.statusGrid}>
                <StatusRow
                  label={t('warp_page.sidecar_health')}
                  value={sidecar?.health_url || '-'}
                  mono
                />
                <StatusRow
                  label={t('warp_page.sidecar_state')}
                  value={sidecarLabel}
                  tone={sidecarTone}
                />
                <StatusRow
                  label={t('warp_page.sidecar_owner')}
                  value={
                    sidecar?.managed
                      ? t('warp_page.sidecar_managed')
                      : t('warp_page.sidecar_external')
                  }
                />
                <StatusRow
                  label={t('warp_page.sidecar_launcher')}
                  value={sidecar?.launcher || t('warp_page.sidecar_unavailable')}
                  mono
                />
                {sidecar?.detail && (
                  <StatusRow
                    label={t('warp_page.sidecar_detail')}
                    value={sidecar.detail}
                    mono
                  />
                )}
                {sidecar?.log_path && (
                  <StatusRow
                    label={t('warp_page.sidecar_log')}
                    value={sidecar.log_path}
                    mono
                  />
                )}
              </div>
              {sidecar?.last_error && <div className="error-box">{sidecar.last_error}</div>}
              <div className={styles.actions}>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => void handleSidecarAction('start')}
                  loading={sidecarBusy === 'start'}
                  disabled={
                    !connected || !sidecar?.can_start || sidecarBusy !== null || saving
                  }
                >
                  {t('warp_page.sidecar_start')}
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  onClick={() => void handleSidecarAction('restart')}
                  loading={sidecarBusy === 'restart'}
                  disabled={
                    !connected ||
                    sidecarBusy !== null ||
                    saving ||
                    !(sidecar?.can_stop || sidecar?.can_start)
                  }
                >
                  {t('warp_page.sidecar_restart')}
                </Button>
                <Button
                  variant="danger"
                  size="sm"
                  onClick={() => void handleSidecarAction('stop')}
                  loading={sidecarBusy === 'stop'}
                  disabled={!connected || !sidecar?.can_stop || sidecarBusy !== null || saving}
                >
                  {t('warp_page.sidecar_stop')}
                </Button>
              </div>
              <p className={styles.hint}>{t('warp_page.sidecar_auto')}</p>
            </>
          )}
        </Card>

        <Card title={t('warp_page.notes_title')}>
          <ul className={styles.notes}>
            <li>{t('warp_page.note_1')}</li>
            <li>{t('warp_page.note_2')}</li>
            <li>{t('warp_page.note_3')}</li>
            <li>{t('warp_page.note_4')}</li>
          </ul>
        </Card>
      </div>
    </div>
  );
}
