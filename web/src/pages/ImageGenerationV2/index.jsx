/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import React, { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button, Select, Toast, Typography } from '@douyinfe/semi-ui';
import { ArrowLeft, RefreshCcw, Sparkles } from 'lucide-react';
import { API, showError } from '../../helpers';
import { fetchTokenKey } from '../../helpers/token';

const { Text, Title } = Typography;

const IMAGE_SITE_URL = 'https://image.jucodex.com';
const PROMPT_REF_URL = 'https://prompt.doingfb.com';

const isTokenUsable = (token, now = Math.floor(Date.now() / 1000)) => {
  const expiredTime = Number(token.expired_time);
  return (
    token.status === 1 &&
    (expiredTime === -1 || (Number.isFinite(expiredTime) && expiredTime >= now))
  );
};

const ImageGenerationV2 = () => {
  const { t } = useTranslation();
  const [tokens, setTokens] = useState([]);
  const [tokensLoading, setTokensLoading] = useState(false);
  const [selectedTokenId, setSelectedTokenId] = useState('');
  const [jumping, setJumping] = useState(false);
  const [imageSiteUrl, setImageSiteUrl] = useState('');
  const [models, setModels] = useState([]);
  const [modelsLoading, setModelsLoading] = useState(false);
  const [modelsError, setModelsError] = useState('');
  const [loadedToken, setLoadedToken] = useState(null);

  const usableTokens = tokens.filter((token) => isTokenUsable(token));
  const selectedToken = usableTokens.find(
    (token) => String(token.id) === selectedTokenId,
  );
  const modelsReady = Boolean(selectedToken && loadedToken === selectedToken);

  const tokenOptions = usableTokens.map((token) => ({
    value: String(token.id),
    label: (
      <div className='flex items-center justify-between gap-3 min-w-0'>
        <span className='truncate'>{token.name || `#${token.id}`}</span>
        <span className='text-xs text-[var(--semi-color-text-2)] shrink-0'>
          {token.key ? `sk-${token.key}` : `#${token.id}`}
        </span>
      </div>
    ),
  }));

  const loadTokens = async () => {
    setTokensLoading(true);
    try {
      const res = await API.get('/api/token/?p=1&size=100');
      const { success, data, message } = res.data || {};
      if (!success) {
        showError(message || t('加载令牌失败'));
        return;
      }
      const items = Array.isArray(data) ? data : data?.items || [];
      setTokens(items);
      const activeTokens = items.filter((token) => isTokenUsable(token));
      setSelectedTokenId((current) =>
        activeTokens.some((token) => String(token.id) === current)
          ? current
          : activeTokens[0]
            ? String(activeTokens[0].id)
            : '',
      );
    } catch (error) {
      showError(error);
    } finally {
      setTokensLoading(false);
    }
  };

  useEffect(() => {
    loadTokens();
  }, []);

  useEffect(() => {
    let cancelled = false;
    setModels([]);
    setModelsError('');
    setLoadedToken(null);
    setModelsLoading(Boolean(selectedToken));
    if (!selectedToken) return;

    const loadModels = async () => {
      try {
        let rawKey;
        try {
          rawKey = await fetchTokenKey(selectedToken.id);
        } catch (error) {
          if (!cancelled) showError(error);
          return;
        }

        if (cancelled) return;

        try {
          const res = await API.get('/v1/models', {
            headers: { Authorization: `Bearer sk-${rawKey}` },
            disableDuplicate: true,
            skipErrorHandler: true,
          });
          if (cancelled) return;
          if (!Array.isArray(res.data?.data)) {
            setModelsError(
              res.data?.error?.message ||
                res.data?.message ||
                t('加载模型失败'),
            );
            return;
          }
          const availableModels = [
            ...new Set(res.data.data.map((model) => model.id).filter(Boolean)),
          ].sort();
          setModels(availableModels);
          setLoadedToken(selectedToken);
        } catch (error) {
          if (!cancelled) {
            setModelsError(
              error.response?.data?.error?.message ||
                error.response?.data?.message ||
                error.message ||
                t('加载模型失败'),
            );
          }
        }
      } finally {
        if (!cancelled) setModelsLoading(false);
      }
    };
    loadModels();
    return () => {
      cancelled = true;
    };
  }, [selectedToken, t]);

  const handleStart = async () => {
    if (!selectedToken) {
      Toast.warning(t('请先选择生图令牌'));
      return;
    }
    if (!isTokenUsable(selectedToken)) {
      Toast.warning(t('接口密钥已过期'));
      return;
    }
    if (!modelsReady || modelsLoading || models.length === 0) {
      Toast.warning(t('暂无可用模型'));
      return;
    }
    setJumping(true);
    try {
      const rawKey = await fetchTokenKey(selectedTokenId);
      const targetUrl = `${IMAGE_SITE_URL}?apiKey=${encodeURIComponent(
        `sk-${rawKey}`,
      )}&apiMode=images&model=${encodeURIComponent(models.join(','))}`;
      setImageSiteUrl(targetUrl);
    } catch (error) {
      Toast.error({
        content: error?.message || t('获取令牌失败'),
        duration: 0,
      });
    } finally {
      setJumping(false);
    }
  };

  const inGenerateView = Boolean(imageSiteUrl);

  return (
    <div className='mt-[60px] h-[calc(100vh-84px)] min-h-[560px] pb-4 flex flex-col gap-4'>
      <div className='shrink-0 rounded-xl border border-[var(--semi-color-border)] bg-[var(--semi-color-bg-1)] px-4 py-3'>
        <div className='flex flex-col gap-3 md:flex-row md:items-center'>
          <Text strong className='shrink-0'>
            {t('请选择生图令牌')}
          </Text>
          <Select
            className='flex-1 min-w-0 md:max-w-[520px]'
            placeholder={t('选择令牌')}
            loading={tokensLoading}
            disabled={jumping}
            optionList={tokenOptions}
            value={selectedTokenId || undefined}
            onChange={(value) => setSelectedTokenId(String(value || ''))}
            emptyContent={t('暂无可用令牌')}
            filter
          />
          <div className='flex items-center gap-2 shrink-0'>
            <Button
              icon={<RefreshCcw size={15} />}
              onClick={loadTokens}
              loading={tokensLoading}
              disabled={jumping}
            />
            <Button
              type='primary'
              theme='solid'
              icon={<Sparkles size={16} />}
              loading={jumping || modelsLoading}
              disabled={
                tokensLoading ||
                modelsLoading ||
                !modelsReady ||
                models.length === 0
              }
              onClick={handleStart}
            >
              {t('开始生图')}
            </Button>
          </div>
        </div>
        {!tokensLoading && usableTokens.length === 0 && (
          <Text type='warning' size='small' className='block mt-2'>
            {t('暂无可用令牌')}
          </Text>
        )}
        {modelsError && (
          <Text type='danger' size='small' className='block mt-2'>
            {modelsError}
          </Text>
        )}
        {modelsReady && models.length === 0 && (
          <Text type='warning' size='small' className='block mt-2'>
            {t('暂无可用模型')}
          </Text>
        )}
      </div>

      <div className='flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-[var(--semi-color-border)] bg-[var(--semi-color-bg-1)]'>
        <div className='shrink-0 px-4 py-3 border-b border-[var(--semi-color-border)] flex items-center justify-between gap-3'>
          <Title heading={5} className='!mb-0'>
            {inGenerateView ? t('图像生成-V2') : t('提示词参考')}
          </Title>
          {inGenerateView && (
            <Button
              size='small'
              icon={<ArrowLeft size={14} />}
              onClick={() => setImageSiteUrl('')}
            >
              {t('返回提示词参考')}
            </Button>
          )}
        </div>
        {inGenerateView ? (
          <iframe
            key={imageSiteUrl}
            src={imageSiteUrl}
            title={t('图像生成-V2')}
            className='min-h-0 flex-1 w-full border-0'
            sandbox='allow-scripts allow-same-origin allow-popups allow-forms allow-downloads'
          />
        ) : (
          <iframe
            src={PROMPT_REF_URL}
            title={t('提示词参考')}
            className='min-h-0 flex-1 w-full border-0'
            sandbox='allow-scripts allow-same-origin allow-popups allow-forms'
          />
        )}
      </div>
    </div>
  );
};

export default ImageGenerationV2;
