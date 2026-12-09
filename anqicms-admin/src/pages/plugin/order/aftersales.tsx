import {
  pluginAuditAftersales,
  pluginGetAftersales,
  pluginReceiveAftersales,
} from '@/services';
import { ActionType, ProColumns, ProTable } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { Button, Image, Modal, Space, message } from 'antd';
import dayjs from 'dayjs';
import React, { useRef } from 'react';

const OrderAftersales: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const intl = useIntl();

  const run = async (fn: (body: any) => Promise<any>, body: any) => {
    const res = await fn(body);
    if (res.code === 0) {
      message.success(res.msg);
      actionRef.current?.reload();
    } else {
      message.error(res.msg);
    }
  };

  const handleAudit = (id: number, status: number) => {
    Modal.confirm({
      title: intl.formatMessage({
        id: status === 1 ? 'plugin.aftersales.audit.agree' : 'plugin.aftersales.audit.reject',
      }),
      onOk: () => run(pluginAuditAftersales, { id, status }),
    });
  };

  const handleReceive = (id: number) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.aftersales.receive.confirm' }),
      onOk: () => run(pluginReceiveAftersales, { id }),
    });
  };

  const mediaOf = (raw: string): string[] => {
    try {
      const parsed = JSON.parse(raw || '[]');
      return Array.isArray(parsed) ? parsed : [];
    } catch (e) {
      return [];
    }
  };

  const columns: ProColumns<any>[] = [
    { title: 'ID', dataIndex: 'id', width: 70 },
    { title: intl.formatMessage({ id: 'plugin.order.order-id' }), dataIndex: 'order_id' },
    {
      title: intl.formatMessage({ id: 'plugin.aftersales.type' }),
      dataIndex: 'type',
      valueEnum: {
        return: { text: intl.formatMessage({ id: 'plugin.aftersales.type.return' }) },
        exchange: { text: intl.formatMessage({ id: 'plugin.aftersales.type.exchange' }) },
      },
    },
    { title: intl.formatMessage({ id: 'plugin.aftersales.reason' }), dataIndex: 'reason' },
    {
      title: intl.formatMessage({ id: 'plugin.aftersales.media' }),
      dataIndex: 'media',
      render: (_, record) => (
        <Space size={8} wrap>
          {mediaOf(record.media).map((url: string, i: number) => (
            <Image key={i} src={url} width={40} height={40} />
          ))}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({ id: 'plugin.aftersales.status' }),
      dataIndex: 'status',
      valueEnum: {
        0: { text: intl.formatMessage({ id: 'plugin.aftersales.status.waiting' }) },
        1: { text: intl.formatMessage({ id: 'plugin.aftersales.status.approved' }) },
        2: { text: intl.formatMessage({ id: 'plugin.aftersales.status.shipped' }) },
        3: { text: intl.formatMessage({ id: 'plugin.aftersales.status.done' }) },
        '-1': { text: intl.formatMessage({ id: 'plugin.aftersales.status.rejected' }) },
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.aftersales.return-address' }),
      dataIndex: 'return_address',
    },
    {
      title: intl.formatMessage({ id: 'plugin.order.express-company' }),
      dataIndex: 'express_company',
    },
    {
      title: intl.formatMessage({ id: 'plugin.order.tracking-number' }),
      dataIndex: 'tracking_number',
    },
    {
      title: intl.formatMessage({ id: 'plugin.subscription.created-time' }),
      dataIndex: 'created_time',
      render: (_, record) =>
        dayjs(record.created_time * 1000).format('YYYY-MM-DD HH:mm'),
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      valueType: 'option',
      width: 180,
      render: (_, record) => (
        <Space size={8} wrap>
          {record.status === 0 && (
            <>
              <a onClick={() => handleAudit(record.id, 1)}>
                <FormattedMessage id="plugin.aftersales.audit.agree" />
              </a>
              <a onClick={() => handleAudit(record.id, -1)}>
                <FormattedMessage id="plugin.aftersales.audit.reject" />
              </a>
            </>
          )}
          {record.status === 2 && (
            <a onClick={() => handleReceive(record.id)}>
              <FormattedMessage id="plugin.aftersales.receive" />
            </a>
          )}
        </Space>
      ),
    },
  ];

  return (
    <ProTable<any>
      actionRef={actionRef}
      rowKey="id"
      headerTitle={intl.formatMessage({ id: 'plugin.aftersales.title' })}
      search={false}
      request={async (params) => pluginGetAftersales(params)}
      columns={columns}
      toolBarRender={() => [
        <Button
          key="return-address"
          onClick={() => (window.location.href = '/setting/contact')}
        >
          <FormattedMessage id="setting.contact.return-address" />
        </Button>,
      ]}
      pagination={{ showSizeChanger: true, showQuickJumper: true }}
    />
  );
};

export default OrderAftersales;
