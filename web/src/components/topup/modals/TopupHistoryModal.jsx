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

import React, { useState, useEffect, useMemo, useRef } from 'react';
import {
  Modal,
  Table,
  Badge,
  Typography,
  Toast,
  Empty,
  Button,
  Input,
  InputNumber,
  Tag,
  TextArea,
} from '@douyinfe/semi-ui';
import {
  IllustrationNoResult,
  IllustrationNoResultDark,
} from '@douyinfe/semi-illustrations';
import { Coins, Undo2 } from 'lucide-react';
import { IconSearch } from '@douyinfe/semi-icons';
import { API, timestamp2string } from '../../../helpers';
import { formatWalletQuota } from '../../../helpers/quota';
import { isAdmin } from '../../../helpers/utils';
import { useIsMobile } from '../../../hooks/common/useIsMobile';

const { Text } = Typography;

const STATUS_CONFIG = {
  success: { type: 'success', key: '成功' },
  pending: { type: 'warning', key: '待支付' },
  cancelled: { type: 'tertiary', key: '已取消' },
  expired: { type: 'danger', key: '已过期' },
  refunded: { type: 'danger', key: '已退款' },
};

const PAYMENT_METHOD_MAP = {
  stripe: 'Stripe',
  creem: 'Creem',
  alipay: '支付宝',
  wxpay: '微信',
  mall: '商城',
  balance: '余额',
  redemption: '兑换码',
  gift: '赠送',
  aff: '邀请奖励',
  aff_inviter: '拉新奖励',
  aff_invitee: '受邀奖励',
};

const PAYMENT_PROVIDER_MAP = {
  epay: 'Epay',
  stripe: 'Stripe',
  creem: 'Creem',
  mall: '商城',
  balance: '余额',
  promotion: '活动',
};

const TopupHistoryModal = ({ visible, onCancel, t, userId = 0 }) => {
  const [loading, setLoading] = useState(false);
  const [topups, setTopups] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [keyword, setKeyword] = useState('');
  const [epayChannelID, setEpayChannelID] = useState(null);
  const [refundOrder, setRefundOrder] = useState(null);
  const [refundReason, setRefundReason] = useState('');
  const [refundLoading, setRefundLoading] = useState(false);
  const currentUserIdRef = useRef(userId);

  const isMobile = useIsMobile();
  const userIsAdmin = useMemo(() => isAdmin(), []);

  const loadTopups = async (currentPage, currentPageSize) => {
    setLoading(true);
    try {
      const base = userIsAdmin ? '/api/user/topup' : '/api/user/topup/self';
      const qs =
        `p=${currentPage}&page_size=${currentPageSize}` +
        (keyword ? `&keyword=${encodeURIComponent(keyword)}` : '') +
        (userIsAdmin && userId > 0 ? `&user_id=${userId}` : '') +
        (userIsAdmin && epayChannelID > 0
          ? `&epay_channel_id=${epayChannelID}`
          : '');
      const endpoint = `${base}?${qs}`;
      const res = await API.get(endpoint);
      const { success, message, data } = res.data;
      if (success) {
        setTopups(data.items || []);
        setTotal(data.total || 0);
      } else {
        Toast.error({ content: message || t('加载失败') });
      }
    } catch (error) {
      console.error('Load topups error:', error);
      Toast.error({ content: t('加载账单失败') });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!visible) {
      return;
    }

    if (currentUserIdRef.current !== userId) {
      currentUserIdRef.current = userId;
      if (page !== 1) {
        setPage(1);
        return;
      }
    }

    loadTopups(page, pageSize);
  }, [visible, page, pageSize, keyword, userId, epayChannelID]);

  const handleCancel = () => {
    setPage(1);
    onCancel?.();
  };

  const handleAdminComplete = async (tradeNo) => {
    try {
      const res = await API.post('/api/user/topup/complete', {
        trade_no: tradeNo,
      });
      const { success, message } = res.data;
      if (success) {
        Toast.success({ content: t('补单成功') });
        await loadTopups(page, pageSize);
      } else {
        Toast.error({ content: message || t('补单失败') });
      }
    } catch (e) {
      Toast.error({ content: t('补单失败') });
    }
  };

  const confirmAdminComplete = (tradeNo) => {
    Modal.confirm({
      title: t('确认补单'),
      content: t('是否将该订单标记为成功并为用户入账？'),
      onOk: () => handleAdminComplete(tradeNo),
    });
  };

  const handleAdminRefund = async () => {
    const reason = refundReason.trim();
    if (!reason) {
      Toast.warning({ content: t('请填写退款原因') });
      return;
    }
    setRefundLoading(true);
    try {
      const res = await API.post('/api/user/topup/refund', {
        trade_no: refundOrder?.trade_no,
        reason,
      });
      const { success, message, data } = res.data;
      if (success) {
        Toast.success({
          content:
            data?.order_type === 'subscription'
              ? t('订阅订单已作废，订阅权益已终止')
              : t('订单已标记为退款，用户等级已重新计算'),
        });
        setRefundOrder(null);
        setRefundReason('');
        await loadTopups(page, pageSize);
      } else {
        Toast.error({ content: message || t('标记退款失败') });
      }
    } catch (e) {
      Toast.error({ content: t('标记退款失败') });
    } finally {
      setRefundLoading(false);
    }
  };

  const renderStatusBadge = (status) => {
    const config = STATUS_CONFIG[status] || { type: 'primary', key: status };
    return (
      <span className='flex items-center gap-2'>
        <Badge dot type={config.type} />
        <span>{t(config.key)}</span>
      </span>
    );
  };

  const renderPaymentMethod = (pm) => {
    const displayName = PAYMENT_METHOD_MAP[pm];
    return <Text>{displayName ? t(displayName) : pm || '-'}</Text>;
  };

  const renderPaymentProvider = (provider) => {
    const displayName = PAYMENT_PROVIDER_MAP[provider];
    return <Text>{displayName ? t(displayName) : provider || '-'}</Text>;
  };

  const isSubscriptionTopup = (record) => {
    const tradeNo = (record?.trade_no || '').toLowerCase();
    return Number(record?.amount || 0) === 0 && tradeNo.startsWith('sub');
  };

  const columns = useMemo(() => {
    const baseColumns = [
      {
        title: t('订单号'),
        dataIndex: 'trade_no',
        key: 'trade_no',
        width: 280,
        render: (text) => (
          <Text
            copyable={{ content: text }}
            ellipsis={{ showTooltip: true }}
            style={{ maxWidth: 260 }}
          >
            {text}
          </Text>
        ),
      },
      {
        title: t('支付方式'),
        dataIndex: 'payment_method',
        key: 'payment_method',
        width: 110,
        render: renderPaymentMethod,
      },
      {
        title: t('来源'),
        dataIndex: 'payment_provider',
        key: 'payment_provider',
        width: 90,
        render: renderPaymentProvider,
      },
      {
        title: t('充值额度'),
        dataIndex: 'amount',
        key: 'amount',
        width: 110,
        render: (amount, record) => {
          if (record.payment_method === 'gift')
            return formatWalletQuota(record.credit_quota);
          if (isSubscriptionTopup(record)) {
            return (
              <Tag color='purple' shape='circle' size='small'>
                {t('订阅套餐')}
              </Tag>
            );
          }
          return (
            <span className='flex items-center gap-1'>
              <Coins size={16} />
              <Text
                title={
                  Number(record.epay_bonus_usd) > 0
                    ? `${t('含赠金')} $${record.epay_bonus_usd} USD`
                    : undefined
                }
              >
                {record.epay_channel_revision_id
                  ? `$${record.epay_credit_usd || '0'} USD${Number(record.epay_bonus_usd) > 0 ? ` (${t('含赠金')} $${record.epay_bonus_usd})` : ''}`
                  : amount}
              </Text>
            </span>
          );
        },
      },
      {
        title: t('易支付渠道'),
        dataIndex: 'epay_channel_name',
        key: 'epay_channel_name',
        render: (name, record) =>
          name ? `${name} (#${record.epay_channel_id})` : '-',
      },
      {
        title: t('支付金额'),
        dataIndex: 'money',
        key: 'money',
        width: 110,
        render: (money) => (
          <Text type='danger'>¥{Number(money || 0).toFixed(2)}</Text>
        ),
      },
      {
        title: t('状态'),
        dataIndex: 'status',
        key: 'status',
        width: 90,
        render: renderStatusBadge,
      },
    ];

    if (userIsAdmin) {
      baseColumns.push({
        title: t('操作'),
        key: 'action',
        width: 110,
        render: (_, record) => {
          if (record.status === 'pending') {
            return (
              <Button
                size='small'
                type='primary'
                theme='outline'
                onClick={() => confirmAdminComplete(record.trade_no)}
              >
                {t('补单')}
              </Button>
            );
          }
          if (record.refundable) {
            return (
              <Button
                size='small'
                type='danger'
                theme='outline'
                icon={<Undo2 size={14} />}
                onClick={() => {
                  setRefundOrder(record);
                  setRefundReason('');
                }}
              >
                {t('退款')}
              </Button>
            );
          }
          return null;
        },
      });
    }

    baseColumns.push({
      title: t('创建时间'),
      dataIndex: 'create_time',
      key: 'create_time',
      width: 150,
      render: (time) => timestamp2string(time),
    });

    return baseColumns;
  }, [t, userIsAdmin]);

  return (
    <Modal
      title={t('充值账单')}
      visible={visible}
      onCancel={handleCancel}
      footer={null}
      size={isMobile ? 'full-width' : 'large'}
      width={isMobile ? '100vw' : userIsAdmin ? 1060 : 970}
    >
      <div className='mb-3 flex flex-wrap gap-2'>
        <Input
          className='flex-1'
          prefix={<IconSearch />}
          placeholder={t('搜索订单号')}
          value={keyword}
          onChange={(value) => {
            setKeyword(value);
            setPage(1);
          }}
          showClear
        />
        {userIsAdmin && (
          <InputNumber
            value={epayChannelID}
            min={1}
            precision={0}
            placeholder={t('筛选易支付渠道 ID')}
            onChange={(value) => {
              setEpayChannelID(value);
              setPage(1);
            }}
            showClear
          />
        )}
      </div>

      <Table
        columns={columns}
        dataSource={topups}
        loading={loading}
        rowKey='id'
        pagination={{
          currentPage: page,
          pageSize: pageSize,
          total: total,
          showSizeChanger: true,
          pageSizeOpts: [10, 20, 50, 100],
          onPageChange: (currentPage) => setPage(currentPage),
          onPageSizeChange: (currentPageSize) => {
            setPageSize(currentPageSize);
            setPage(1);
          },
        }}
        size='small'
        scroll={{ x: userIsAdmin ? 1030 : 940 }}
        empty={
          <Empty
            image={<IllustrationNoResult style={{ width: 150, height: 150 }} />}
            darkModeImage={
              <IllustrationNoResultDark style={{ width: 150, height: 150 }} />
            }
            description={t('暂无充值记录')}
            style={{ padding: 30 }}
          />
        }
      />
      <Modal
        title={
          refundOrder?.order_type === 'subscription'
            ? t('标记订阅订单退款')
            : t('标记充值订单退款')
        }
        visible={Boolean(refundOrder)}
        onCancel={() => {
          if (!refundLoading) setRefundOrder(null);
        }}
        onOk={handleAdminRefund}
        confirmLoading={refundLoading}
        okButtonProps={{ type: 'danger' }}
        okText={t('确认标记退款')}
        cancelText={t('取消')}
        width={520}
      >
        <div className='space-y-3'>
          <Text>
            {t('订单号')}：{refundOrder?.trade_no || '-'}
          </Text>
          <Text type='warning' className='block'>
            {refundOrder?.order_type === 'subscription'
              ? t(
                  '请确认退款已完成。此操作会将订阅订单作废并立即终止剩余订阅权益；已升级的用户分组保持不变，也不会调用支付平台、退回用户余额或改变用户等级。',
                )
              : t(
                  '请确认支付平台退款已完成。此操作只登记退款、排除等级累计充值并立即重算等级，不会调用支付平台退款，也不会扣减用户余额。',
                )}
          </Text>
          <TextArea
            value={refundReason}
            onChange={setRefundReason}
            maxCount={500}
            autosize={{ minRows: 3, maxRows: 6 }}
            placeholder={t('请填写退款原因')}
          />
        </div>
      </Modal>
    </Modal>
  );
};

export default TopupHistoryModal;
