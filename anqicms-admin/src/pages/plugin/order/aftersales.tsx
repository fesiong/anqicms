import {
  pluginAuditAftersales,
  pluginGetAftersales,
  pluginReceiveAftersales,
} from '@/services';
import { ActionType, ModalForm, ProColumns, ProFormTextArea, ProTable } from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { Button, Image, Modal, Space, message } from 'antd';
import dayjs from 'dayjs';
import React, { useRef, useState } from 'react';

const OrderAftersales: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const intl = useIntl();
  // 审核意见：后端 AuditAftersales(id, status, remark) 一直收这个参数，
  // 但页面只用 Modal.confirm 传了 {id, status}，remark 永远是空串 ——
  // 驳回原因无从记录。改成带输入框的表单弹窗。
  const [auditTarget, setAuditTarget] = useState<{
    id: number;
    status: number;
  } | null>(null);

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
    setAuditTarget({ id, status });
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
        '-2': { text: intl.formatMessage({ id: 'plugin.aftersales.status.canceled' }) },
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
    <>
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
            onClick={() => history.push('/setting/contact')}
          >
            <FormattedMessage id="setting.contact.return-address" />
          </Button>,
        ]}
        pagination={{ showSizeChanger: true, showQuickJumper: true }}
      />
      <ModalForm
        title={intl.formatMessage({
          id:
            auditTarget?.status === 1
              ? 'plugin.aftersales.audit.agree'
              : 'plugin.aftersales.audit.reject',
        })}
        open={!!auditTarget}
        modalProps={{ destroyOnClose: true }}
        onOpenChange={(open) => {
          if (!open) {
            setAuditTarget(null);
          }
        }}
        onFinish={async (values: any) => {
          if (!auditTarget) {
            return false;
          }
          const res = await pluginAuditAftersales({
            id: auditTarget.id,
            status: auditTarget.status,
            remark: values.remark || '',
          });
          if (res.code !== 0) {
            message.error(res.msg);
            return false;
          }
          message.success(res.msg);
          actionRef.current?.reload();
          setAuditTarget(null);
          return true;
        }}
      >
        <ProFormTextArea
          name="remark"
          label={intl.formatMessage({
            id: 'plugin.aftersales.audit.remark',
          })}
          extra={intl.formatMessage({
            id: 'plugin.aftersales.audit.remark.description',
          })}
          fieldProps={{ rows: 3, maxLength: 500, showCount: true }}
        />
      </ModalForm>
    </>
  );
};

export default OrderAftersales;
