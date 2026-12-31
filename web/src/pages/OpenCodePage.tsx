import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { Modal } from '@/components/ui/Modal';
import { EmptyState } from '@/components/ui/EmptyState';
import { Skeleton } from '@/components/ui/Skeleton';
import {
  IconAlertTriangle,
  IconCheckCircle2,
  IconExternalLink,
  IconEye,
  IconEyeOff,
  IconFlame,
  IconKey,
  IconModelCluster,
  IconNetwork,
  IconPencil,
  IconPlus,
  IconRefreshCw,
  IconSearch,
  IconShield,
  IconSidebarOpenCode,
  IconTrash2,
} from '@/components/ui/icons';
import { useAuthStore, useNotificationStore } from '@/stores';
import {
  opencodeApi,
  warpApi,
  type OpenCodeCatalogModel,
  type OpenCodeKeyStatus,
  type OpenCodeStatus,
  type WarpEgressResult,
} from '@/services/api';
import {
  OPENCODE_DEFAULT_BASE_URL,
  OPENCODE_ANONYMOUS_API_KEY,
  buildSelectedOpenCodeModels,
  formatContextLength,
  freeCatalogModelIds,
  isAnonymousOpenCodeKey,
  maskOpenCodeKey,
} from '@/utils/opencode';
import styles from './OpenCodePage.module.scss';

interface KeyFormState {
  apiKey: string;
  name: string;
  anonymous: boolean;
  baseUrl: string;
  selectedIds: string[];
  search: string;
  customModelId: string;
}

const emptyForm = (): KeyFormState => ({
  apiKey: '',
  name: '',
  anonymous: false,
  baseUrl: OPENCODE_DEFAULT_BASE_URL,
  selectedIds: [],
  search: '',
  customModelId: '',
});

export function OpenCodePage() {
  const { t } = useTranslation();
  const auth = useAuthStore();
  const showNotification = useNotificationStore((state) => state.showNotification);
  const showConfirmation = useNotificationStore((state) => state.showConfirmation);

  const connected = auth.connectionStatus === 'connected';

  const [status, setStatus] = useState<OpenCodeStatus | null>(null);
  const [catalog, setCatalog] = useState<OpenCodeCatalogModel[] | null>(null);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [editingIndex, setEditingIndex] = useState<number | null>(null);
  const [form, setForm] = useState<KeyFormState>(emptyForm);
  const [showKey, setShowKey] = useState(false);
  const [saving, setSaving] = useState(false);
  const [autoBusy, setAutoBusy] = useState(false);
  const [testing, setTesting] = useState(false);
  const [egress, setEgress] = useState<WarpEgressResult | null>(null);
  const autoAttemptedRef = useRef(false);

  const loadCatalog = useCallback(async () => {
    if (catalogLoading) return;
    setCatalogLoading(true);
    try {
      const response = await opencodeApi.getModels();
      setCatalog(response.models);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      showNotification(
        `${t('opencode_page.catalog_failed')}${message ? `: ${message}` : ''}`,
        'error'
      );
    } finally {
      setCatalogLoading(false);
    }
  }, [catalogLoading, showNotification, t]);

  const loadStatus = useCallback(
    async (silent = false) => {
      if (!connected) return;
      if (!silent) setLoading(true);
      try {
        const next = await opencodeApi.getStatus();
        setStatus(next);
        setError(null);
        if (next.needs_setup && !autoAttemptedRef.current) {
          autoAttemptedRef.current = true;
          try {
            await opencodeApi.autoSetup();
            const refreshed = await opencodeApi.getStatus();
            setStatus(refreshed);
          } catch {
            // Auto-setup is best-effort; the page still shows manual controls.
          }
        }
      } catch (err: unknown) {
        const message = err instanceof Error ? err.message : String(err ?? '');
        setError(`${t('opencode_page.load_failed')}${message ? `: ${message}` : ''}`);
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
    }, 5000);
    return () => clearInterval(timer);
  }, [connected, loadStatus]);

  const openAddModal = useCallback(() => {
    setEditingIndex(null);
    setShowKey(false);
    setForm(emptyForm());
    setModalOpen(true);
    if (!catalog) void loadCatalog();
  }, [catalog, loadCatalog]);

  const openEditModal = useCallback(
    (key: OpenCodeKeyStatus) => {
      setEditingIndex(key.index);
      setShowKey(false);
      setForm({
        apiKey: key.api_key,
        name: key.name ?? '',
        anonymous: Boolean(key.anonymous) || isAnonymousOpenCodeKey(key.api_key),
        baseUrl: key.base_url || OPENCODE_DEFAULT_BASE_URL,
        selectedIds: key.models.map((model) => model.name),
        search: '',
        customModelId: '',
      });
      setModalOpen(true);
      if (!catalog) void loadCatalog();
    },
    [catalog, loadCatalog]
  );

  const handleSaveKey = useCallback(async () => {
    const apiKey = form.anonymous ? OPENCODE_ANONYMOUS_API_KEY : form.apiKey.trim();
    if (!apiKey) {
      showNotification(t('opencode_page.api_key_required'), 'warning');
      return;
    }
    if (form.selectedIds.length === 0) {
      showNotification(t('opencode_page.models_required'), 'warning');
      return;
    }
    setSaving(true);
    try {
      const baseUrl = form.baseUrl.trim() || OPENCODE_DEFAULT_BASE_URL;
      const name = form.name.trim();
      const existingModels =
        editingIndex !== null
          ? status?.keys.find((key) => key.index === editingIndex)?.models ?? []
          : [];
      const models = buildSelectedOpenCodeModels(form.selectedIds, existingModels);
      if (editingIndex !== null) {
        await opencodeApi.patchKey(editingIndex, {
          'api-key': apiKey,
          name,
          'base-url': baseUrl,
          models,
        });
      } else {
        const keys = (status?.keys ?? []).map((key) => ({
          'api-key': key.api_key,
          ...(key.name ? { name: key.name } : {}),
          'base-url': key.base_url || OPENCODE_DEFAULT_BASE_URL,
          models: key.models,
          ...(key.prefix ? { prefix: key.prefix } : {}),
          ...(key.weight !== undefined ? { weight: key.weight } : {}),
          ...(key.proxy_url ? { 'proxy-url': key.proxy_url } : {}),
        }));
        keys.push({
          'api-key': apiKey,
          ...(name ? { name } : {}),
          'base-url': baseUrl,
          models,
        });
        await opencodeApi.putKeys(keys);
      }
      setModalOpen(false);
      autoAttemptedRef.current = false;
      showNotification(t('opencode_page.saved'), 'success');
      await loadStatus(true);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      showNotification(
        `${t('opencode_page.save_failed')}${message ? `: ${message}` : ''}`,
        'error'
      );
    } finally {
      setSaving(false);
    }
  }, [editingIndex, form, loadStatus, showNotification, status, t]);

  const handleDeleteKey = useCallback(
    (key: OpenCodeKeyStatus) => {
      showConfirmation({
        title: t('opencode_page.delete_title'),
        message: t('opencode_page.delete_confirm', { key: maskOpenCodeKey(key.api_key) }),
        variant: 'danger',
        confirmText: t('common.confirm'),
        onConfirm: () => {
          void (async () => {
            try {
              await opencodeApi.deleteKey(key.index);
              autoAttemptedRef.current = false;
              showNotification(t('opencode_page.deleted'), 'success');
              await loadStatus(true);
            } catch (err: unknown) {
              const message = err instanceof Error ? err.message : String(err ?? '');
              showNotification(
                `${t('opencode_page.delete_failed')}${message ? `: ${message}` : ''}`,
                'error'
              );
            }
          })();
        },
      });
    },
    [loadStatus, showConfirmation, showNotification, t]
  );

  const handleAutoSetup = useCallback(async () => {
    setAutoBusy(true);
    try {
      await opencodeApi.autoSetup(true);
      showNotification(t('opencode_page.warp_auto_done'), 'success');
      await loadStatus(true);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      showNotification(
        `${t('opencode_page.warp_auto_failed')}${message ? `: ${message}` : ''}`,
        'error'
      );
    } finally {
      setAutoBusy(false);
    }
  }, [loadStatus, showNotification, t]);

  const handleTestEgress = useCallback(async () => {
    setTesting(true);
    try {
      const result = await warpApi.test(status?.warp.proxy_url || undefined);
      setEgress(result);
    } catch (err: unknown) {
      const message = err instanceof Error ? err.message : String(err ?? '');
      setEgress({ ok: false, error: message });
    } finally {
      setTesting(false);
    }
  }, [status]);

  const toggleModel = useCallback((id: string) => {
    setForm((previous) => ({
      ...previous,
      selectedIds: previous.selectedIds.includes(id)
        ? previous.selectedIds.filter((value) => value !== id)
        : [...previous.selectedIds, id],
    }));
  }, []);

  const addCustomModel = useCallback(() => {
    const id = form.customModelId.trim();
    if (!id) return;
    setForm((previous) => ({
      ...previous,
      customModelId: '',
      selectedIds: previous.selectedIds.includes(id)
        ? previous.selectedIds
        : [...previous.selectedIds, id],
    }));
  }, [form.customModelId]);

  const selectAllFree = useCallback(() => {
    const freeIds = freeCatalogModelIds(catalog ?? []);
    setForm((previous) => ({
      ...previous,
      selectedIds: Array.from(new Set([...previous.selectedIds, ...freeIds])),
    }));
  }, [catalog]);

  const filteredCatalog = (catalog ?? []).filter((model) => {
    const query = form.search.trim().toLowerCase();
    if (!query) return true;
    return `${model.id} ${model.name}`.toLowerCase().includes(query);
});

  const keys = status?.keys ?? [];
  const warp = status?.warp;
  const warpReady = Boolean(warp?.warp_enabled && warp?.sidecar?.ready);
  const selectedCount = form.selectedIds.length;
  const sidecarRunning = warp?.sidecar?.running ?? 0;
  const sidecarPool = warp?.sidecar?.pool_size ?? 1;

  const statTiles = [
    {
      id: 'keys',
      label: t('opencode_page.stat_keys'),
      value: keys.length,
      sub: t('opencode_page.stat_keys_sub'),
      icon: <IconKey size={20} />,
      tone: 'primary',
    },
    {
      id: 'models',
      label: t('opencode_page.stat_models'),
      value: status?.model_count ?? 0,
      sub: t('opencode_page.stat_models_sub'),
      icon: <IconModelCluster size={20} />,
      tone: 'blue',
    },
    {
      id: 'free',
      label: t('opencode_page.stat_free'),
      value: status?.free_model_count ?? 0,
      sub: t('opencode_page.stat_free_sub'),
      icon: <IconFlame size={20} />,
      tone: 'amber',
    },
    {
      id: 'warp',
      label: t('opencode_page.stat_warp'),
      value: warpReady
        ? t('opencode_page.auto_ready')
        : status?.needs_setup
          ? t('opencode_page.auto_pending')
          : t('opencode_page.auto_idle'),
      sub: warp?.proxy_url || t('opencode_page.not_set'),
      icon: <IconShield size={20} />,
      tone: warpReady ? 'green' : status?.needs_setup ? 'amber' : 'gray',
    },
  ];

  const autoTone = warpReady ? 'success' : status?.needs_setup ? 'warning' : 'muted';
  const autoLabel = warpReady
    ? t('opencode_page.auto_ready')
    : status?.needs_setup
      ? t('opencode_page.auto_pending')
      : t('opencode_page.auto_idle');

  return (
    <div className={styles.container}>
      <div className={styles.hero}>
        <div className={styles.heroMain}>
          <div className={styles.heroIcon}>
            <IconSidebarOpenCode size={24} />
          </div>
          <div>
            <h1 className={styles.pageTitle}>{t('opencode_page.title')}</h1>
            <p className={styles.subtitle}>{t('opencode_page.subtitle')}</p>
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
          <Button size="sm" onClick={openAddModal} disabled={!connected}>
            <IconPlus size={14} /> {t('opencode_page.add_key')}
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
              <div className={styles.statSub}>{tile.sub}</div>
            </div>
          </div>
        ))}
      </div>

      <div className={styles.content}>
        <Card
          title={t('opencode_page.auto_title')}
          extra={
            <span className={`status-badge ${autoTone}`}>
              {warpReady ? <IconCheckCircle2 size={13} /> : <IconAlertTriangle size={13} />}
              {autoLabel}
            </span>
          }
        >
          <p className={styles.sectionDescription}>{t('opencode_page.auto_desc')}</p>
          <div className={styles.infoGrid}>
            <div className={styles.infoTile}>
              <div className={styles.infoLabel}>{t('opencode_page.warp_status')}</div>
              <div className={styles.infoValue}>
                {warp?.warp_enabled
                  ? t('opencode_page.warp_enabled')
                  : t('opencode_page.warp_disabled')}
              </div>
              <div className={`${styles.infoSub} ${styles.mono}`}>
                {warp?.proxy_url || t('opencode_page.not_set')}
              </div>
            </div>
            <div className={styles.infoTile}>
              <div className={styles.infoLabel}>{t('opencode_page.sidecar_status')}</div>
              <div className={styles.infoValue}>
                {warp?.sidecar?.ready
                  ? t('opencode_page.sidecar_ready')
                  : warp?.sidecar?.starting
                    ? t('opencode_page.sidecar_starting')
                    : t('opencode_page.sidecar_not_ready')}
              </div>
              <div className={styles.infoSub}>
                {t('opencode_page.pool_value', {
                  running: sidecarRunning,
                  pool: sidecarPool,
                })}
              </div>
            </div>
            <div className={styles.infoTile}>
              <div className={styles.infoLabel}>{t('opencode_page.free_models')}</div>
              <div className={styles.infoValue}>{status?.free_model_count ?? 0}</div>
              <div className={styles.infoSub}>
                {t('opencode_page.model_count_value', { count: status?.model_count ?? 0 })}
              </div>
            </div>
          </div>
          <p className={styles.poolNote}>{t('opencode_page.pool_note')}</p>
          {status?.needs_setup && (
            <div className={styles.setupBanner}>
              <span>{t('opencode_page.needs_setup_hint')}</span>
              <Button size="sm" onClick={() => void handleAutoSetup()} loading={autoBusy}>
                {t('opencode_page.enable_auto')}
              </Button>
            </div>
          )}
          <div className={styles.actions}>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => void handleTestEgress()}
              loading={testing}
              disabled={!connected}
            >
              {t('opencode_page.test_egress')}
            </Button>
            {status?.needs_setup && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => void handleAutoSetup()}
                loading={autoBusy}
              >
                {t('opencode_page.enable_auto')}
              </Button>
            )}
          </div>
          {egress ? (
            <div className={styles.egress}>
              {egress.ok ? (
                <div className={styles.egressGrid}>
                  <div className={styles.egressTile}>
                    <span className={styles.egressLabel}>{t('opencode_page.egress_ip')}</span>
                    <span className={`${styles.egressValue} ${styles.mono}`}>{egress.ip || '-'}</span>
                  </div>
                  <div className={styles.egressTile}>
                    <span className={styles.egressLabel}>{t('opencode_page.egress_warp')}</span>
                    <span className={styles.egressValue}>{egress.warp || '-'}</span>
                  </div>
                  <div className={styles.egressTile}>
                    <span className={styles.egressLabel}>{t('opencode_page.egress_location')}</span>
                    <span className={styles.egressValue}>
                      {[egress.loc, egress.colo].filter(Boolean).join(' / ') || '-'}
                    </span>
                  </div>
                  <div className={styles.egressTile}>
                    <span className={styles.egressLabel}>{t('opencode_page.egress_latency')}</span>
                    <span className={styles.egressValue}>
                      {egress.latency_ms !== undefined ? `${egress.latency_ms} ms` : '-'}
                    </span>
                  </div>
                </div>
              ) : (
                <div className="error-box">{egress.error || t('opencode_page.egress_failed')}</div>
              )}
            </div>
          ) : (
            <div className={styles.egressHint}>{t('opencode_page.egress_idle')}</div>
          )}
        </Card>

        <Card
          title={t('opencode_page.keys_title')}
          extra={
            <div className={styles.cardExtra}>
              <span className={styles.countBadge}>
                {t('opencode_page.keys_count_badge', { count: keys.length })}
              </span>
              <Button size="sm" onClick={openAddModal} disabled={!connected}>
                <IconPlus size={14} /> {t('opencode_page.add_key')}
              </Button>
            </div>
          }
        >
          <p className={styles.sectionDescription}>{t('opencode_page.keys_desc')}</p>
          {loading && !status ? (
            <div className={styles.keyList}>
              {[0, 1].map((index) => (
                <div key={index} className={styles.keyCard}>
                  <Skeleton height={54} rounded={12} />
                </div>
              ))}
            </div>
          ) : keys.length === 0 ? (
            <EmptyState
              title={t('opencode_page.no_keys')}
              description={t('opencode_page.no_keys_desc')}
              action={
                <Button size="sm" onClick={openAddModal} disabled={!connected}>
                  <IconPlus size={14} /> {t('opencode_page.add_key')}
                </Button>
              }
            />
          ) : (
            <div className={styles.keyList}>
              {keys.map((key) => (
                <div key={key.index} className={styles.keyCard}>
                  <div className={styles.keyHeader}>
                    <div className={styles.keyIdentity}>
                      <div className={styles.keyAvatar}>
                        <IconKey size={18} />
                      </div>
                      <div className={styles.keyInfo}>
                        <div className={styles.keyMaskedRow}>
                          {key.name && (
                            <span className={styles.keyNameBadge}>{key.name}</span>
                          )}
                          <span className={`${styles.keyMasked} ${styles.mono}`}>
                            {key.anonymous || isAnonymousOpenCodeKey(key.api_key)
                              ? t('opencode_page.anonymous_badge')
                              : key.api_key_masked || maskOpenCodeKey(key.api_key)}
                          </span>
                         {key.free_models.length > 0 && (
                           <span className={styles.freeCountBadge}>
                             {t('opencode_page.free_count_badge', {
                               count: key.free_models.length,
                             })}
                           </span>
                         )}
                          {key.warp_egress ? (
                            <span className={styles.warpBadge}>
                              {t('opencode_page.warp_egress_badge')}
                            </span>
                          ) :
                            key.free_models.length > 0 && (
                              <span
                                className={styles.warpBadge + ' ' + styles.warpBadgeOff}
                              >
                                {t('opencode_page.warp_egress_off_badge')}
                              </span>
                            )}
                        </div>
                        <div className={styles.keyBase}>
                          <IconNetwork size={12} /> {key.base_url}
                        </div>
                      </div>
                    </div>
                    <div className={styles.keyActions}>
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => openEditModal(key)}
                        disabled={!connected}
                      >
                        <IconPencil size={14} /> {t('common.edit')}
                      </Button>
                      <Button
                        variant="ghost"
                        size="sm"
                        className={styles.dangerGhost}
                        onClick={() => handleDeleteKey(key)}
                        disabled={!connected}
                      >
                        <IconTrash2 size={14} /> {t('common.delete')}
                      </Button>
                    </div>
                  </div>
                  <div className={styles.modelChips}>
                    {key.models.map((model) => {
                      const isFree = (key.free_models ?? []).includes(model.name);
                      return (
                        <span
                          key={model.name}
                          className={`${styles.modelChip} ${isFree ? styles.freeChip : ''}`}
                        >
                          {isFree && <span className={styles.freeDot} aria-hidden="true" />}
                          {model.alias || model.name}
                          {isFree && <span className={styles.freeTag}>{t('opencode_page.free_tag')}</span>}
                        </span>
                      );
                    })}
                  </div>
                </div>
              ))}
            </div>
          )}
        </Card>
      </div>

      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        width={680}
        title={editingIndex === null ? t('opencode_page.add_key') : t('opencode_page.edit_key')}
        footer={
          <>
            <Button variant="secondary" onClick={() => setModalOpen(false)} disabled={saving}>
              {t('common.cancel')}
            </Button>
            <Button onClick={() => void handleSaveKey()} loading={saving} disabled={!connected}>
              {t('common.save')}
            </Button>
          </>
        }
      >
        <div className={styles.modalBody}>
          <Input
            label={t('opencode_page.key_name_label')}
            placeholder={t('opencode_page.key_name_placeholder')}
            value={form.name}
            onChange={(event) => setForm((prev) => ({ ...prev, name: event.target.value }))}
            hint={t('opencode_page.key_name_hint')}
          />
          <label className={styles.anonymousToggle}>
            <input
              type="checkbox"
              checked={form.anonymous}
              onChange={(event) =>
                setForm((prev) => ({
                  ...prev,
                  anonymous: event.target.checked,
                  apiKey: event.target.checked ? '' : prev.apiKey,
                }))
              }
            />
            <span className={styles.anonymousText}>
              <span className={styles.anonymousTitle}>
                {t('opencode_page.anonymous_label')}
              </span>
              <span className={styles.anonymousDesc}>
                {t('opencode_page.anonymous_desc')}
              </span>
            </span>
          </label>
          {!form.anonymous && (
            <>
              <Input
                label={t('opencode_page.api_key')}
                placeholder="oc-..."
                type={showKey ? 'text' : 'password'}
                value={form.apiKey}
                onChange={(event) =>
                  setForm((prev) => ({ ...prev, apiKey: event.target.value }))
                }
                hint={t('opencode_page.api_key_hint')}
                rightElement={
                  <button
                    type="button"
                    className={styles.eyeButton}
                    onClick={() => setShowKey((value) => !value)}
                    aria-label={showKey ? t('opencode_page.hide_key') : t('opencode_page.show_key')}
                  >
                    {showKey ? <IconEyeOff size={16} /> : <IconEye size={16} />}
                  </button>
                }
              />
              <a
                href="https://opencode.ai/auth"
                target="_blank"
                rel="noopener noreferrer"
                className={styles.keyLink}
              >
                {t('opencode_page.get_key')} <IconExternalLink size={12} />
              </a>
            </>
          )}
          <Input
            label={t('opencode_page.base_url')}
            placeholder={OPENCODE_DEFAULT_BASE_URL}
            value={form.baseUrl}
            onChange={(event) => setForm((prev) => ({ ...prev, baseUrl: event.target.value }))}
            hint={t('opencode_page.base_url_hint')}
          />
          <div className={styles.selectedHeader}>
            <span className={styles.rowTitle}>
              {t('opencode_page.models')}
              <span className={styles.selectedBadge}>
                {t('opencode_page.selected_badge', { count: selectedCount })}
              </span>
            </span>
            <div className={styles.modelActions}>
              <Button variant="ghost" size="sm" onClick={selectAllFree} disabled={!catalog}>
                {t('opencode_page.select_free')}
              </Button>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setForm((prev) => ({ ...prev, selectedIds: [] }))}
              >
                {t('opencode_page.clear_models')}
              </Button>
            </div>
          </div>
          {form.selectedIds.length > 0 && (
            <div className={styles.selectedChips}>
              {form.selectedIds.map((id) => (
                <button
                  key={id}
                  type="button"
                  className={styles.selectedChip}
                  onClick={() => toggleModel(id)}
                  title={t('opencode_page.remove_model')}
                >
                  {id} <span aria-hidden="true">×</span>
                </button>
              ))}
            </div>
          )}
          <div className={styles.customModelRow}>
            <Input
              placeholder={t('opencode_page.custom_model_placeholder')}
              value={form.customModelId}
              onChange={(event) =>
                setForm((prev) => ({ ...prev, customModelId: event.target.value }))
              }
            />
            <Button variant="secondary" size="sm" onClick={addCustomModel}>
              {t('opencode_page.add_model')}
            </Button>
          </div>
          <Input
            placeholder={t('opencode_page.search_placeholder')}
            value={form.search}
            onChange={(event) => setForm((prev) => ({ ...prev, search: event.target.value }))}
            rightElement={<IconSearch size={16} />}
          />
          {catalogLoading ? (
            <div className={styles.catalogSkeleton}>
              {[0, 1, 2, 3, 4].map((index) => (
                <Skeleton key={index} height={38} rounded={8} />
              ))}
            </div>
          ) : (
            <div className={styles.catalogList}>
              {filteredCatalog.map((model) => {
                const checked = form.selectedIds.includes(model.id);
                const context = formatContextLength(model.context);
                return (
                  <label
                    key={model.id}
                    className={`${styles.catalogRow} ${checked ? styles.catalogRowSelected : ''}`}
                  >
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => toggleModel(model.id)}
                    />
                    <div className={styles.catalogInfo}>
                      <div className={styles.catalogNameRow}>
                        <span className={styles.catalogName}>{model.name || model.id}</span>
                        {model.free && <span className={styles.freeTag}>{t('opencode_page.free_tag')}</span>}
                      </div>
                      <div className={styles.catalogMeta}>
                        <span className={styles.mono}>{model.id}</span>
                        {context && (
                          <span>{t('opencode_page.ctx_value', { value: context })}</span>
                        )}
                        {model.reasoning && (
                          <span>{t('opencode_page.model_meta_reasoning')}</span>
                        )}
                        {model.tool_call && (
                          <span>{t('opencode_page.model_meta_tools')}</span>
                        )}
                      </div>
                    </div>
                  </label>
                );
              })}
              {filteredCatalog.length === 0 && (
                <div className="hint">{t('opencode_page.no_catalog_match')}</div>
              )}
            </div>
          )}
        </div>
      </Modal>
    </div>
  );
}
