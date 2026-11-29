import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Modal } from '@/components/ui/Modal';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import type { AuthFileModelItem } from '@/features/authFiles/constants';
import { isModelExcluded } from '@/features/authFiles/constants';
import styles from '@/pages/AuthFilesPage.module.scss';

export type AuthFileModelsModalProps = {
  open: boolean;
  fileName: string;
  fileType: string;
  loading: boolean;
  error: 'unsupported' | null;
  models: AuthFileModelItem[];
  manualModels: string;
  saving: boolean;
  fetching: boolean;
  excluded: Record<string, string[]>;
  onClose: () => void;
  onCopyText: (text: string) => void;
  onSaveModels: (models: string) => Promise<void>;
  onFetchModels: () => Promise<void>;
};

export function AuthFileModelsModal(props: AuthFileModelsModalProps) {
  const { t } = useTranslation();
  const {
    open,
    fileName,
    fileType,
    loading,
    error,
    models,
    manualModels,
    saving,
    fetching,
    excluded,
    onClose,
    onCopyText,
    onSaveModels,
    onFetchModels,
  } = props;
  const manualEditable = fileType === 'freepi' || fileType === 'deepai';
  const [draft, setDraft] = useState(manualModels);

  useEffect(() => {
    setDraft(manualModels);
  }, [fileName, manualModels]);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t('auth_files.models_title', { defaultValue: '支持的模型' }) + ` - ${fileName}`}
      footer={
        <>
          {manualEditable && (
            <Button
              variant="secondary"
              onClick={() => {
                void onFetchModels();
              }}
              disabled={loading || fetching || saving}
            >
              {fetching
                ? t('auth_files.models_fetching', { defaultValue: '获取中...' })
                : t('auth_files.models_fetch_button', { defaultValue: '获取模型 ID' })}
            </Button>
          )}
          {manualEditable && (
            <Button
              variant="primary"
              onClick={() => {
                void onSaveModels(draft);
              }}
              disabled={loading || saving || fetching}
            >
              {saving ? t('common.saving', { defaultValue: '保存中...' }) : t('common.save')}
            </Button>
          )}
          <Button variant="secondary" onClick={onClose}>
            {t('common.close')}
          </Button>
        </>
      }
    >
      {loading ? (
        <div className={styles.hint}>
          {t('auth_files.models_loading', { defaultValue: '正在加载模型列表...' })}
        </div>
      ) : error === 'unsupported' ? (
        <EmptyState
          title={t('auth_files.models_unsupported', { defaultValue: '当前版本不支持此功能' })}
          description={t('auth_files.models_unsupported_desc', {
            defaultValue: '请更新 CLI Proxy API 到最新版本后重试',
          })}
        />
      ) : (
        <>
          {models.length === 0 ? (
            <EmptyState
              title={t('auth_files.models_empty', { defaultValue: '该凭证暂无可用模型' })}
              description={t('auth_files.models_empty_desc', {
                defaultValue: '该认证凭证可能尚未被服务器加载或没有绑定任何模型',
              })}
            />
          ) : (
            <div className={styles.modelsList}>
              {models.map((model) => {
                const excludedModel = isModelExcluded(model.id, fileType, excluded);
                return (
                  <div
                    key={model.id}
                    className={`${styles.modelItem} ${excludedModel ? styles.modelItemExcluded : ''}`}
                    onClick={() => {
                      onCopyText(model.id);
                    }}
                    title={
                      excludedModel
                        ? t('auth_files.models_excluded_hint', {
                            defaultValue: '此 OAuth 模型已被禁用',
                          })
                        : t('common.copy', { defaultValue: '点击复制' })
                    }
                  >
                    <span className={styles.modelId}>{model.id}</span>
                    {model.display_name && model.display_name !== model.id && (
                      <span className={styles.modelDisplayName}>{model.display_name}</span>
                    )}
                    {model.type && <span className={styles.modelType}>{model.type}</span>}
                    {excludedModel && (
                      <span className={styles.modelExcludedBadge}>
                        {t('auth_files.models_excluded_badge', { defaultValue: '已禁用' })}
                      </span>
                    )}
                  </div>
                );
              })}
            </div>
          )}
          {manualEditable && (
            <div className={styles.prefixProxyJsonWrapper}>
              <label className={styles.prefixProxyLabel}>
                {t('auth_files.models_manual_label', {
                  defaultValue: '自定义模型 ID（每行一个，留空则使用上游目录）',
                })}
              </label>
              <textarea
                className={styles.prefixProxyTextarea}
                rows={6}
                value={draft}
                spellCheck={false}
                placeholder={t('auth_files.models_manual_placeholder', {
                  defaultValue: 'model-id-1\nmodel-id-2',
                })}
                onChange={(event) => setDraft(event.target.value)}
              />
            </div>
          )}
        </>
      )}
    </Modal>
  );
}
