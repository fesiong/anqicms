import { pluginGetUserIntegralLogs } from '@/services';
import {
  ActionType,
  PageContainer,
  ProColumns,
  ProTable,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import dayjs from 'dayjs';
import React, { useRef, useState } from 'react';

// 用户列表行内“积分记录”会带 ?user_id=xx 跳转过来，首次进入时预填到筛选表单。
const readInitialUserId = (): number | undefined => {
  if (typeof window === 'undefined') {
    return undefined;
  }
  const raw = new URLSearchParams(window.location.search).get('user_id');
  if (!raw) {
    return undefined;
  }
  const id = Number(raw);
  return Number.isInteger(id) && id > 0 ? id : undefined;
};

const PluginUserIntegralLogs: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const intl = useIntl();
  const [initialUserId] = useState<number | undefined>(readInitialUserId);

  const columns: ProColumns<any>[] = [
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.user' }),
      dataIndex: 'user_name',
      hideInSearch: true,
      render: (_, record) => `${record.user_name || '-'} (#${record.user_id})`,
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.user-id' }),
      dataIndex: 'user_id',
      hideInTable: true,
      valueType: 'digit',
    },
    {
      // 积分为整数，单位就是“积分”，不能像余额流水那样做除 100 的换算。
      title: intl.formatMessage({ id: 'plugin.user.integral-change' }),
      dataIndex: 'integral',
      hideInSearch: true,
      render: (_, record) => {
        const integral = Number(record.integral) || 0;
        const color =
          integral > 0 ? '#cf1322' : integral < 0 ? '#389e0d' : undefined;
        return (
          <span style={{ color }}>
            {integral > 0 ? `+${integral}` : integral}
          </span>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.after' }),
      dataIndex: 'after_integral',
      hideInSearch: true,
      render: (_, record) =>
        record.after_integral === undefined || record.after_integral === null
          ? '-'
          : record.after_integral,
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.type' }),
      dataIndex: 'type',
      valueEnum: {
        1: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.charge' }),
        },
        2: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.system' }),
        },
        3: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.register' }),
        },
        4: {
          text: intl.formatMessage({
            id: 'plugin.user.integral-type.order-reward',
          }),
        },
        7: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.refund' }),
        },
        10: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.admin' }),
        },
        11: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.exchange' }),
        },
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.order' }),
      dataIndex: 'order_id',
      hideInSearch: true,
      render: (_, record) => record.order_id || '-',
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.remark' }),
      dataIndex: 'remark',
      hideInSearch: true,
      ellipsis: true,
      render: (_, record) => record.remark || '-',
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.time' }),
      dataIndex: 'created_time',
      hideInSearch: true,
      render: (_, record) =>
        record.created_time > 0
          ? dayjs(record.created_time * 1000).format('YYYY-MM-DD HH:mm')
          : '-',
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.start-date' }),
      dataIndex: 'start_date',
      valueType: 'date',
      hideInTable: true,
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.end-date' }),
      dataIndex: 'end_date',
      valueType: 'date',
      hideInTable: true,
    },
  ];

  return (
    <PageContainer>
      <ProTable<any>
        headerTitle={intl.formatMessage({ id: 'plugin.user.integral-logs' })}
        actionRef={actionRef}
        rowKey="id"
        // 用搜索表单的 initialValues 预填，不要用 ProTable 的 params：
        // params 在每次请求都会覆盖表单筛选值，用户再改 user_id 会失效。
        form={{
          initialValues: initialUserId ? { user_id: initialUserId } : undefined,
        }}
        search={{ labelWidth: 'auto' }}
        request={async (params) => {
          const query: any = {
            current: params.current,
            pageSize: params.pageSize,
          };
          if (params.user_id) {
            query.user_id = params.user_id;
          }
          if (params.type !== undefined && params.type !== '') {
            query.type = params.type;
          }
          if (params.start_date) {
            // 后端要 unix 秒；开始日期取当天 00:00:00，结束日期取当天 23:59:59。
            query.start_time = dayjs(params.start_date).startOf('day').unix();
          }
          if (params.end_date) {
            query.end_time = dayjs(params.end_date).endOf('day').unix();
          }
          const res = await pluginGetUserIntegralLogs(query);
          return {
            data: res.data || [],
            total: res.total || 0,
            success: res.code === 0,
          };
        }}
        columns={columns}
        rowSelection={false}
        tableAlertOptionRender={false}
        pagination={{
          showSizeChanger: true,
          showQuickJumper: true,
        }}
      />
    </PageContainer>
  );
};

export default PluginUserIntegralLogs;
