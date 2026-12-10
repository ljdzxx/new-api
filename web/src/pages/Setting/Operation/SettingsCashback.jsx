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

import React, { useEffect, useRef, useState } from 'react';
import {
  Banner,
  Button,
  Form,
  Modal,
  Progress,
  Select,
  Space,
  Spin,
  Typography,
} from '@douyinfe/semi-ui';
import { useTranslation } from 'react-i18next';
import { SSE } from 'sse.js';
import {
  API,
  getCurrencyConfig,
  getUserIdFromLocalStorage,
  showError,
  timestamp2string,
} from '../../../helpers';
import {
  displayAmountToQuota,
  formatWalletQuota,
} from '../../../helpers/quota';

const endpoint = '/api/option/cashback';

async function result(request) {
  const { data } = await request;
  if (!data.success) throw new Error(data.message);
  return data.data;
}

export default function SettingsCashback() {
  const { t } = useTranslation();
  const [groups, setGroups] = useState(null);
  const [recent, setRecent] = useState([]);
  const [preview, setPreview] = useState(null);
  const [batch, setBatch] = useState(null);
  const [visible, setVisible] = useState(false);
  const [failures, setFailures] = useState([]);
  const [reconnecting, setReconnecting] = useState(false);
  const [busy, setBusy] = useState(false);
  const generation = useRef(0);
  const { type, symbol } = getCurrencyConfig();

  useEffect(() => {
    result(API.get('/api/group/'))
      .then(setGroups)
      .catch((err) => {
        showError(err);
        setGroups([]);
      });
    result(API.get(endpoint)).then(setRecent).catch(showError);
  }, []);

  const id = batch?.id;
  const status = batch?.status;
  const failedCount = batch?.failed_count;
  useEffect(() => {
    if (!visible || status !== 'running') return;
    const base = (API.defaults.baseURL || '').replace(/\/$/, '');
    const stream = new SSE(`${base}${endpoint}/${id}?stream=true`, {
      headers: { 'New-Api-User': String(getUserIdFromLocalStorage()) },
      autoReconnect: true,
      start: false,
    });
    stream.onmessage = (event) => {
      const next = JSON.parse(event.data);
      setReconnecting(false);
      setBatch(next);
      if (next.status !== 'running') stream.close();
    };
    stream.onerror = () => setReconnecting(true);
    stream.stream();
    return () => stream.close();
  }, [id, status, visible]);

  useEffect(() => {
    let active = true;
    setFailures([]);
    if (visible && status === 'finished' && failedCount > 0) {
      result(API.get(`${endpoint}/${id}/failures`))
        .then((items) => {
          if (active) setFailures(items);
        })
        .catch(showError);
    }
    return () => {
      active = false;
    };
  }, [id, status, visible, failedCount]);

  const open = (next) => {
    setReconnecting(false);
    setBatch(next);
    setVisible(true);
  };

  async function query(values) {
    const request = ++generation.current;
    setPreview(null);
    const times = (values.range || []).map((v) =>
      Math.floor(new Date(v).getTime() / 1000),
    );
    const minimum = displayAmountToQuota(values.minimum);
    const rate = Number(values.rate);
    const rateBPS = Math.round(rate * 100);
    if (
      times.length !== 2 ||
      !times.every(Number.isFinite) ||
      times[0] >= times[1]
    ) {
      showError(t('请选择有效的时间范围'));
      return;
    }
    if (
      values.minimum === '' ||
      values.minimum == null ||
      !Number.isFinite(Number(values.minimum)) ||
      Number(values.minimum) < 0 ||
      !Number.isSafeInteger(minimum) ||
      !Number.isFinite(rate) ||
      rate <= 0 ||
      rate > 100 ||
      rate !== rateBPS / 100
    ) {
      showError(t('最低消费或返现比例无效'));
      return;
    }
    setBusy(true);
    try {
      const next = await result(
        API.post(`${endpoint}/preview`, {
          start: times[0],
          end: times[1],
          minimum_quota: minimum,
          rate_bps: rateBPS,
          groups: values.groups || [],
        }),
      );
      if (request === generation.current) {
        setPreview(next);
        if (next.batch.status !== 'preview') open(next.batch);
      }
    } catch (err) {
      showError(err);
    } finally {
      setBusy(false);
    }
  }

  async function execute() {
    setBusy(true);
    try {
      const next = await result(
        API.post(`${endpoint}/${id}/start`, { acknowledged: preview.overlaps }),
      );
      open(next);
      setPreview(null);
      setRecent((list) => [
        next,
        ...list.filter((item) => item.id !== next.id),
      ]);
    } catch (err) {
      showError(err);
      setVisible(false);
      setPreview(null);
    } finally {
      setBusy(false);
    }
  }

  async function retry() {
    setBusy(true);
    try {
      await result(API.post(`${endpoint}/${id}/retry`));
      open(await result(API.get(`${endpoint}/${id}`)));
    } catch (err) {
      showError(err);
    } finally {
      setBusy(false);
    }
  }

  const overlapWarning = preview?.overlaps?.length > 0 && (
    <Banner
      type='warning'
      description={t(
        '与批次 {{ids}} 的时间和分组重叠，继续执行可能对同一笔消费再次返现。',
        { ids: preview.overlaps.map((v) => '#' + v).join(', ') },
      )}
    />
  );
  const totals = (item) => (
    <Space wrap>
      <span>
        {t('影响人数')} <strong>{item.total_count}</strong>
      </span>
      <span>
        {t('达标消费总额')}{' '}
        <strong>{formatWalletQuota(item.consumed_quota)}</strong>
      </span>
      <span>
        {t('预计总返现金额')}{' '}
        <strong>{formatWalletQuota(item.total_quota)}</strong>
      </span>
    </Space>
  );

  return (
    <>
      <Form
        onSubmit={query}
        onValueChange={() => {
          generation.current++;
          setPreview(null);
        }}
      >
        <Form.Section text={t('返现设置')}>
          <div className='grid grid-cols-1 gap-x-4 lg:grid-cols-2'>
            <Form.DatePicker
              field='range'
              label={t('时间范围')}
              type='dateTimeRange'
              style={{ width: '100%' }}
            />
            {groups === null ? (
              <div className='flex items-center'>
                <Spin size='small' />
              </div>
            ) : (
              <Form.Select
                field='groups'
                label={t('令牌分组')}
                placeholder={t('全部分组')}
                multiple
                filter
                allowCreate
                showClear
                style={{ width: '100%' }}
                optionList={groups.map((g) => ({ label: g, value: g }))}
              />
            )}
            <Form.InputNumber
              field='minimum'
              label={`${t('最低消费')} (${type === 'TOKENS' ? t('额度') : symbol})`}
              min={0}
              style={{ width: '100%' }}
            />
            <Form.InputNumber
              field='rate'
              label={t('返现比例')}
              suffix='%'
              min={0.01}
              max={100}
              precision={2}
              style={{ width: '100%' }}
            />
          </div>
          <Typography.Paragraph type='tertiary'>
            {t(
              '按留存日志统计所选分组的净消费，含钱包和订阅额度，扣除期间退款。',
            )}{' '}
            {t('缺少分组的历史记录仅计入全部分组。')}
          </Typography.Paragraph>
          <Space wrap>
            <Button htmlType='submit' loading={busy} disabled={groups === null}>
              {t('查询预览')}
            </Button>
            {recent.length > 0 && (
              <Select
                placeholder={t('查看返现批次')}
                value={null}
                onChange={async (value) => {
                  try {
                    open(await result(API.get(`${endpoint}/${value}`)));
                  } catch (err) {
                    showError(err);
                  }
                }}
                optionList={recent.map((v) => ({
                  value: v.id,
                  label: `#${v.id} · ${timestamp2string(v.executed_at)}`,
                }))}
              />
            )}
          </Space>
        </Form.Section>
      </Form>
      {preview?.batch.status === 'preview' && (
        <Space vertical align='start'>
          {totals(preview.batch)}
          {overlapWarning}
          <Button
            type='primary'
            theme='solid'
            disabled={preview.batch.total_count === 0 || busy}
            onClick={() => open(preview.batch)}
          >
            {t('开始批量返现')}
          </Button>
        </Space>
      )}
      <Modal
        visible={visible}
        title={`${status === 'preview' ? t('确认批量返现') : t('返现进度')} #${id || ''}`}
        onCancel={() => setVisible(false)}
        maskClosable={!busy}
        footer={
          <Space>
            <Button disabled={busy} onClick={() => setVisible(false)}>
              {t('关闭')}
            </Button>
            {status === 'preview' && (
              <Button
                type='primary'
                theme='solid'
                loading={busy}
                onClick={execute}
              >
                {t('确认发放')}
              </Button>
            )}
            {status === 'finished' && failedCount > 0 && (
              <Button loading={busy} onClick={retry}>
                {t('重试失败项')}
              </Button>
            )}
          </Space>
        }
      >
        {batch && (
          <Space vertical align='start' style={{ width: '100%' }}>
            <span>
              {t('时间范围')} {timestamp2string(batch.start)} –{' '}
              {timestamp2string(batch.end)}
            </span>
            <span>
              {t('令牌分组')} {batch.groups?.join(', ') || t('全部分组')}
            </span>
            <span>
              {t('最低消费')} {formatWalletQuota(batch.minimum_quota)} ·{' '}
              {t('返现比例')} {batch.rate_bps / 100}%
            </span>
            {totals(batch)}
            {status === 'preview' ? (
              overlapWarning
            ) : (
              <>
                <Progress
                  style={{ width: '100%' }}
                  percent={Math.round(
                    (100 * (batch.success_count + failedCount)) /
                      batch.total_count,
                  )}
                />
                <strong>
                  {status === 'running' ? t('执行中') : t('已完成')} ·{' '}
                  {batch.success_count + failedCount}/{batch.total_count}
                </strong>
                <span>
                  {t('成功')} {batch.success_count} · {t('失败')} {failedCount}{' '}
                  · {t('已到账总额')} {formatWalletQuota(batch.paid_quota)}
                </span>
                {reconnecting && (
                  <Typography.Text type='warning'>
                    {t('正在重新连接进度')}
                  </Typography.Text>
                )}
                {failures.length > 0 && (
                  <div style={{ maxHeight: 160, overflowY: 'auto' }}>
                    {failures.map((f) => (
                      <div key={f.id}>
                        {t('用户')} #{f.user_id} · {f.error}
                      </div>
                    ))}
                  </div>
                )}
              </>
            )}
          </Space>
        )}
      </Modal>
    </>
  );
}
