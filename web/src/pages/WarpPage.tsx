import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { Skeleton } from '@/components/ui/Skeleton';
import {
  IconActivity,
  IconAlertTriangle,
  IconCheckCircle2,
  IconNetwork,
  IconPlug,
  IconRefreshCw,
  IconSettings,
  IconShield,
  IconSidebarWarp,
  IconTimer,
  IconX,
} from '@/components/ui/icons';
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
  const [poolSizeDraft, setPoolSizeDraft] = useState(1);
  const [poolSizeDirty, setPoolSizeDirty] = useState(false);
  const [poolSizeSaving, setPoolSizeSaving] = useState(false);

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
    if (!poolSizeDirty && status?.sidecar?.pool_size) {
      setPoolSizeDraft(status.sidecar.pool_size);
    }
  }, [poolSizeDirty, status?.sidecar?.pool_size]);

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

  const handlePoolSizeApply = useCallback(async (size?: number) => {
    const target = size ?? poolSizeDraft;
    setPoolSizeSaving(true);
    try {
      const next = await warpApi.setPoolSize(target);
      setStatus(next);
      setPoolSizeDraft(target);
      setPoolSizeDirty(false);
      showNotification(t('warp_page.pool_size_saved'), 'success');
      await loadStatus(true);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      showNotification(
        `${t('warp_page.pool_size_failed')}${message ? `: ${message}` : ''}`,
        'error'
      );
    } finally {
      setPoolSizeSaving(false);
    }
  }, [loadStatus, poolSizeDraft, showNotification, t]);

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

  const statTiles = [
    {
      id: 'routing',
      label: t('warp_page.stat_routing'),
      value: status
        ? status.mode === 'invalid'
          ? t('warp_page.status_invalid')
          : status.warp_enabled
            ? t('warp_page.status_enabled')
            : t('warp_page.status_disabled')
        : '-',
      sub: status?.proxy_url || t('warp_page.not_set'),
      icon: <IconShield size={20} />,
      tone: status?.warp_enabled ? 'green' : 'gray',
    },
    {
      id: 'endpoint',
      label: t('warp_page.stat_endpoint'),
      value: status
        ? status.reachable
          ? t('warp_page.reachable_yes')
          : t('warp_page.reachable_no')
        : '-',
      sub: status?.endpoint || '-',
      icon: <IconNetwork size={20} />,
      tone: status ? (status.reachable ? 'blue' : 'red') : 'gray',
    },
    {
      id: 'pool',
      label: t('warp_page.stat_pool'),
      value: `${sidecar?.running ?? 0} / ${sidecar?.pool_size ?? 1}`,
      sub: sidecarReady ? t('warp_page.sidecar_ready') : sidecarLabel,
      icon: <IconActivity size={20} />,
      tone: sidecarReady ? 'amber' : 'gray',
    },
    {
      id: 'mode',
      label: t('warp_page.mode'),
      value: modeLabel,
      sub: status?.local ? t('warp_page.local_endpoint') : t('warp_page.not_set'),
      icon: <IconSettings size={20} />,
      tone: 'primary',
    },
  ];

  return (
    <div className={styles.container}>
      <div className={styles.hero}>
        <div className={styles.heroMain}>
          <div className={styles.heroIcon}>
            <IconSidebarWarp size={24} />
          </div>
          <div className={styles.heroText}>
            <div className={styles.titleRow}>
              <h1 className={styles.pageTitle}>{t('warp_page.title')}</h1>
              <span className={`status-badge ${statusTone}`}>{statusLabel}</span>
            </div>
            <p className={styles.subtitle}>{t('warp_page.subtitle')}</p>
          </div>
        </div>
        <div className={styles.heroActions}>
          <Button
            variant="secondary"
            size="sm"
            onClick={() => void loadStatus()}
            loading={loading}
            disabled={!connected}
          >
            <IconRefreshCw size={14} /> {t('common.refresh')}
          </Button>
          <Button
            size="sm"
            onClick={() => void handleTest()}
            loading={testing}
            disabled={!connected}
          >
            <IconActivity size={14} /> {t('warp_page.test_button')}
          </Button>
        </div>
      </div>

      {!connected && (
        <div className="status-badge warning">{t('notification.connection_required')}</div>
      )}
      {error && <div className="error-box">{error}</div>}

      <div className={styles.statsGrid}>
        {statTiles.map((tile) => (
          <div key={tile.id} className={`${styles.statTile} ${styles[`tone_${tile.tone}`]}`}>
            <div className={styles.statIcon}>{tile.icon}</div>
            <div className={styles.statBody}>
              <div className={styles.statLabel}>{tile.label}</div>
              <div className={styles.statValue}>{tile.value}</div>
              <div className={styles.statSub} title={tile.sub}>{tile.sub}</div>
            </div>
          </div>
        ))}
      </div>

      <div className={styles.content}>
        <Card
          title={t('warp_page.status_title')}
          extra={
            status ? (
              <span className={`status-badge ${status.reachable ? 'success' : 'warning'}`}>
                {status.reachable ? (
                  <IconCheckCircle2 size={13} />
                ) : (
                  <IconAlertTriangle size={13} />
                )}
                {status.reachable ? t('warp_page.reachable_yes') : t('warp_page.reachable_no')}
              </span>
            ) : null
          }
        >
          {!status && loading ? (
            <Skeleton height={96} rounded={12} />
          ) : (
            <div className={styles.infoGrid}>
              <div className={styles.infoTile}>
                <div className={styles.infoLabel}>{t('warp_page.proxy_url')}</div>
                <div className={`${styles.infoValue} ${styles.mono}`}>
                  {status?.proxy_url || t('warp_page.not_set')}
                </div>
                <div className={styles.infoSub}>{modeLabel}</div>
              </div>
              <div className={styles.infoTile}>
                <div className={styles.infoLabel}>{t('warp_page.resolved_endpoint')}</div>
                <div className={`${styles.infoValue} ${styles.mono}`}>
                  {status?.endpoint || '-'}
                </div>
                <div className={styles.infoSub}>
                  {status?.local ? t('warp_page.local_endpoint') : t('warp_page.remote_endpoint')}
                </div>
              </div>
              <div className={styles.infoTile}>
                <div className={styles.infoLabel}>{t('warp_page.sidecar_state')}</div>
                <div className={styles.infoValue}>
                  <span className={`status-badge ${sidecarTone}`}>{sidecarLabel}</span>
                </div>
                <div className={styles.infoSub}>{sidecar?.health_url || '-'}</div>
              </div>
            </div>
          )}
        </Card>

        <Card
          title={t('warp_page.config_title')}
          extra={
            draft.dirty ? (
              <span className={`status-badge warning`}>{t('warp_page.unsaved_changes')}</span>
            ) : null
          }
        >
          <div className={styles.toggleBox}>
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
            {WARP_ENDPOINT_PRESETS.map((preset) => {
              const active =
                draft.enabled && draft.endpoint.trim() === preset.value;
              return (
                <button
                  key={preset.id}
                  type="button"
                  className={`${styles.presetChip} ${active ? styles.presetChipActive : ''}`}
                  disabled={!connected || saving}
                  onClick={() =>
                    setDraft({ enabled: true, endpoint: preset.value, dirty: true })
                  }
                >
                  {t(preset.labelKey)}
                </button>
              );
            })}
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

          <div className={styles.egressSection}>
            <div className={styles.egressHeader}>
              <span className={styles.egressTitle}>{t('warp_page.egress_title')}</span>
              {egress && (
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
              )}
            </div>
            {!egress ? (
              <div className={styles.egressIdle}>{t('warp_page.egress_idle')}</div>
            ) : egress.ok ? (
              <div className={styles.egressGrid}>
                <div className={styles.egressTile}>
                  <div className={styles.egressLabel}>{t('warp_page.egress_ip')}</div>
                  <div className={`${styles.egressValue} ${styles.mono}`}>{egress.ip || '-'}</div>
                </div>
                <div className={styles.egressTile}>
                  <div className={styles.egressLabel}>{t('warp_page.egress_warp_label')}</div>
                  <div className={styles.egressValue}>{egress.warp || '-'}</div>
                </div>
                <div className={styles.egressTile}>
                  <div className={styles.egressLabel}>{t('warp_page.egress_location')}</div>
                  <div className={styles.egressValue}>
                    {[egress.loc, egress.colo].filter(Boolean).join(' / ') || '-'}
                  </div>
                </div>
                <div className={styles.egressTile}>
                  <div className={styles.egressLabel}>{t('warp_page.egress_latency')}</div>
                  <div className={styles.egressValue}>
                    <IconTimer size={13} />
                    {egress.latency_ms !== undefined ? ` ${egress.latency_ms} ms` : '-'}
                  </div>
                </div>
              </div>
            ) : (
              <div className="error-box">{egress.error || t('warp_page.egress_failed')}</div>
            )}
          </div>
        </Card>

        <Card title={t('warp_page.sidecar_title')}>
          {!sidecarApplicable ? (
            <p className={styles.mutedText}>{t('warp_page.sidecar_not_applicable')}</p>
          ) : (
            <>
              <div className={styles.infoGrid}>
                <div className={styles.infoTile}>
                  <div className={styles.infoLabel}>{t('warp_page.sidecar_state')}</div>
                  <div className={styles.infoValue}>
                    <span className={`status-badge ${sidecarTone}`}>{sidecarLabel}</span>
                  </div>
                  <div className={styles.infoSub}>
                    {sidecar?.managed
                      ? t('warp_page.sidecar_managed')
                      : t('warp_page.sidecar_external')}
                  </div>
                </div>
                <div className={styles.infoTile}>
                  <div className={styles.infoLabel}>{t('warp_page.sidecar_pool')}</div>
                  <div className={styles.infoValue}>
                    {t('warp_page.pool_value', {
                      running: sidecar?.running ?? 0,
                      pool: sidecar?.pool_size ?? 1,
                    })}
                  </div>
                  <div className={styles.infoSub}>{t('warp_page.pool_hint_short')}</div>
                </div>
                <div className={styles.infoTile}>
                  <div className={styles.infoLabel}>{t('warp_page.sidecar_health')}</div>
                  <div className={`${styles.infoValue} ${styles.monoSmall}`}>
                    {sidecar?.health_url || '-'}
                  </div>
                  <div className={`${styles.infoSub} ${styles.mono}`}>
                    {sidecar?.detail || '-'}
                  </div>
                </div>
              </div>

              <div className={styles.poolBox}>
                <div className={styles.poolBoxHeader}>
                  <span className={styles.rowTitle}>{t('warp_page.pool_size_label')}</span>
                  <div className={styles.poolQuick}>
                    {[2, 4, 8].map((size) => (
                      <button
                        key={size}
                        type="button"
                        className={`${styles.quickChip} ${poolSizeDraft === size ? styles.quickChipActive : ''}`}
                        onClick={() => {
                          setPoolSizeDraft(size);
                          setPoolSizeDirty(size !== (sidecar?.pool_size ?? 1));
                        }}
                        disabled={!connected || poolSizeSaving}
                      >
                        {size}
                      </button>
                    ))}
                  </div>
                </div>
                <div className={styles.poolRow}>
                  <Input
                    type="number"
                    min={1}
                    max={16}
                    value={poolSizeDraft}
                    onChange={(event) => {
                      const value = Number(event.target.value);
                      setPoolSizeDraft(
                        Number.isFinite(value) ? Math.min(16, Math.max(1, value)) : 1
                      );
                      setPoolSizeDirty(true);
                    }}
                    disabled={!connected || poolSizeSaving}
                  />
                  <Button
                    size="sm"
                    onClick={() => void handlePoolSizeApply()}
                    loading={poolSizeSaving}
                    disabled={!connected || poolSizeSaving || !poolSizeDirty}
                  >
                    {t('warp_page.pool_size_apply')}
                  </Button>
                </div>
                <p className={styles.hint}>{t('warp_page.pool_size_hint')}</p>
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
                  <IconPlug size={14} /> {t('warp_page.sidecar_start')}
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
                  <IconRefreshCw size={14} /> {t('warp_page.sidecar_restart')}
                </Button>
                <Button
                  variant="danger"
                  size="sm"
                  onClick={() => void handleSidecarAction('stop')}
                  loading={sidecarBusy === 'stop'}
                  disabled={!connected || !sidecar?.can_stop || sidecarBusy !== null || saving}
                >
                  <IconX size={14} /> {t('warp_page.sidecar_stop')}
                </Button>
              </div>
              <p className={styles.hint}>{t('warp_page.sidecar_auto')}</p>
              {(sidecar?.launcher || sidecar?.log_path) && (
                <div className={styles.metaList}>
                  {sidecar?.launcher && (
                    <div className={styles.metaRow}>
                      <span className={styles.metaLabel}>{t('warp_page.sidecar_launcher')}</span>
                      <span className={`${styles.metaValue} ${styles.mono}`}>{sidecar.launcher}</span>
                    </div>
                  )}
                  {sidecar?.log_path && (
                    <div className={styles.metaRow}>
                      <span className={styles.metaLabel}>{t('warp_page.sidecar_log')}</span>
                      <span className={`${styles.metaValue} ${styles.mono}`}>{sidecar.log_path}</span>
                    </div>
                  )}
                </div>
              )}
            </>
          )}
        </Card>

        <Card title={t('warp_page.notes_title')}>
          <ul className={styles.notes}>
            {[t('warp_page.note_1'), t('warp_page.note_2'), t('warp_page.note_3'), t('warp_page.note_4')].map(
              (note, index) => (
                <li key={index} className={styles.noteItem}>
                  {note}
                </li>
              )
            )}
          </ul>
        </Card>
      </div>
    </div>
  );
}
