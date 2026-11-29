import { useCallback, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { authFilesApi } from '@/services/api';
import { useNotificationStore } from '@/stores';
import type { AuthFileItem } from '@/types';
import type { AuthFileModelItem } from '@/features/authFiles/constants';

type ModelsError = 'unsupported' | null;

export type UseAuthFilesModelsResult = {
  modelsModalOpen: boolean;
  modelsLoading: boolean;
  modelsList: AuthFileModelItem[];
  modelsManual: string;
  modelsSaving: boolean;
  modelsFetching: boolean;
  modelsFileName: string;
  modelsFileType: string;
  modelsError: ModelsError;
  showModels: (item: AuthFileItem) => Promise<void>;
  closeModelsModal: () => void;
  saveManualModels: (models: string) => Promise<void>;
  fetchModels: () => Promise<void>;
};

export function useAuthFilesModels(): UseAuthFilesModelsResult {
  const { t } = useTranslation();
  const showNotification = useNotificationStore((state) => state.showNotification);

  const [modelsModalOpen, setModelsModalOpen] = useState(false);
  const [modelsLoading, setModelsLoading] = useState(false);
  const [modelsList, setModelsList] = useState<AuthFileModelItem[]>([]);
  const [modelsManual, setModelsManual] = useState('');
  const [modelsSaving, setModelsSaving] = useState(false);
  const [modelsFetching, setModelsFetching] = useState(false);
  const [modelsFileName, setModelsFileName] = useState('');
  const [modelsFileType, setModelsFileType] = useState('');
  const [modelsError, setModelsError] = useState<ModelsError>(null);
  const modelsCacheRef = useRef<Map<string, AuthFileModelItem[]>>(new Map());
  // Identity guard: only the most recently requested credential may commit
  // model data, so a slow response for A cannot render under B's title.
  const modelsRequestNameRef = useRef('');

  const closeModelsModal = useCallback(() => {
    setModelsModalOpen(false);
  }, []);

  const showModels = useCallback(
    async (item: AuthFileItem) => {
      modelsRequestNameRef.current = item.name;
      setModelsFileName(item.name);
      setModelsFileType(item.type || '');
      setModelsList([]);
      setModelsManual('');
      setModelsError(null);
      setModelsModalOpen(true);

      const cached = modelsCacheRef.current.get(item.name);
      if (cached) {
        setModelsList(cached);
        setModelsLoading(false);
        return;
      }

      setModelsLoading(true);
      try {
        const result = await authFilesApi.getModelsForAuthFile(item.name);
        if (modelsRequestNameRef.current !== item.name) return; // superseded
        modelsCacheRef.current.set(item.name, result.models);
        setModelsList(result.models);
        setModelsManual(result.manualModels);
      } catch (err) {
        if (modelsRequestNameRef.current !== item.name) return; // superseded
        const errorMessage = err instanceof Error ? err.message : '';
        if (
          errorMessage.includes('404') ||
          errorMessage.includes('not found') ||
          errorMessage.includes('Not Found')
        ) {
          setModelsError('unsupported');
        } else {
          showNotification(`${t('notification.load_failed')}: ${errorMessage}`, 'error');
        }
      } finally {
        if (modelsRequestNameRef.current === item.name) {
          setModelsLoading(false);
        }
      }
    },
    [showNotification, t]
  );

  const saveManualModels = useCallback(
    async (models: string) => {
      const name = modelsFileName;
      if (!name) return;
      setModelsSaving(true);
      try {
        await authFilesApi.patchFields(name, { models: models.trim() });
        if (modelsRequestNameRef.current !== name) return;
        setModelsManual(models.trim());
        modelsCacheRef.current.delete(name);
        const result = await authFilesApi.getModelsForAuthFile(name);
        if (modelsRequestNameRef.current !== name) return;
        modelsCacheRef.current.set(name, result.models);
        setModelsList(result.models);
        showNotification(t('auth_files.models_saved', { defaultValue: '模型 ID 已保存' }), 'success');
      } catch (err) {
        const errorMessage = err instanceof Error ? err.message : String(err);
        showNotification(
          `${t('auth_files.models_save_failed', { defaultValue: '保存模型 ID 失败' })}: ${errorMessage}`,
          'error'
        );
      } finally {
        if (modelsRequestNameRef.current === name) {
          setModelsSaving(false);
        }
      }
    },
    [modelsFileName, showNotification, t]
  );

  const fetchModels = useCallback(async () => {
    const name = modelsFileName;
    if (!name) return;
    setModelsFetching(true);
    try {
      const result = await authFilesApi.refreshModelsForAuthFile(name);
      if (modelsRequestNameRef.current !== name) return;
      modelsCacheRef.current.set(name, result.models);
      setModelsList(result.models);
      setModelsManual(result.manualModels || result.models.map((model) => model.id).join('\n'));
      showNotification(
        t('auth_files.models_fetch_done', { defaultValue: '已获取最新模型 ID' }),
        'success'
      );
    } catch (err) {
      const errorMessage = err instanceof Error ? err.message : String(err);
      showNotification(`${t('notification.load_failed')}: ${errorMessage}`, 'error');
    } finally {
      if (modelsRequestNameRef.current === name) {
        setModelsFetching(false);
      }
    }
  }, [modelsFileName, showNotification, t]);

  return {
    modelsModalOpen,
    modelsLoading,
    modelsList,
    modelsManual,
    modelsSaving,
    modelsFetching,
    modelsFileName,
    modelsFileType,
    modelsError,
    showModels,
    closeModelsModal,
    saveManualModels,
    fetchModels,
  };
}
