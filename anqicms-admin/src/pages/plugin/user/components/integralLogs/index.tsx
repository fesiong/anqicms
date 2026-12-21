import {
  pluginExportUserIntegralLogs,
  pluginGetUserIntegralLogs,
} from '@/services';
import { exportFile } from '@/utils';
import {
  ActionType,
  ProColumns,
  ProFormInstance,
  ProTable,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Button, message } from 'antd';
import dayjs from 'dayjs';
import React, { useRef, useState } from 'react';

export type IntegralLogsProps = {
  // 用户列表行内“积分记录”会带 ?user_id=xx 跳转过来，由页面传入预填筛选。
  initialUserId?: number;
};

// 把 ProTable 搜索表单值转换成列表/导出共用的筛选条件：
// 空值不传，时间转 unix 秒，order_id 去首尾空白。
export const buildIntegralLogQuery = (params: any) => {
  const query: any = {};
  if (params?.user_id) {
    query.user_id = params.user_id;
  }
  if (
    params?.type !== undefined &&
    params?.type !== null &&
    params?.type !== ''
  ) {
    query.type = params.type;
  }
  const orderId =
    typeof params?.order_id === 'string'
      ? params.order_id.trim()
      : params?.order_id;
  if (orderId !== undefined && orderId !== null && orderId !== '') {
    query.order_id = orderId;
  }
  if (params?.start_date) {
    // 后端要 unix 秒；开始日期取当天 00:00:00，结束日期取当天 23:59:59。
    query.start_time = dayjs(params.start_date).startOf('day').unix();
  }
  if (params?.end_date) {
    query.end_time = dayjs(params.end_date).endOf('day').unix();
  }
  return query;
};

const PluginUserIntegralLogsTable: React.FC<IntegralLogsProps> = (props) => {
  const actionRef = useRef<ActionType>();
  const searchFormRef = useRef<ProFormInstance>();
  const intl = useIntl();
  const [exporting, setExporting] = useState<boolean>(false);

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
      title: intl.formatMessage({
        id: 'plugin.user.integral-log.frozen-change',
      }),
      dataIndex: 'frozen_integral',
      hideInSearch: true,
      render: (_, record) => {
        const frozen = Number(record.frozen_integral) || 0;
        if (!frozen) {
          return '-';
        }
        return frozen > 0 ? `+${frozen}` : frozen;
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.after-frozen' }),
      dataIndex: 'after_frozen_integral',
      hideInSearch: true,
      render: (_, record) =>
        !record.after_frozen_integral ? '-' : record.after_frozen_integral,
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
        12: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.freeze' }),
        },
        13: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.unfreeze' }),
        },
        14: {
          text: intl.formatMessage({ id: 'plugin.user.integral-type.expire' }),
        },
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.integral-log.order' }),
      dataIndex: 'order_id',
      ellipsis: true,
      fieldProps: {
        placeholder: intl.formatMessage({
          id: 'plugin.user.integral-log.order-placeholder',
        }),
      },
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

  const handleExport = async () => {
    // 导出与列表共用同一套筛选条件：直接读取当前搜索表单值，空值不会硬编码进请求体。
    const values = searchFormRef.current?.getFieldsValue(true) || {};
    const body = buildIntegralLogQuery(values);
    setExporting(true);
    try {
      const res = await pluginExportUserIntegralLogs(body);
      if (res.code === 0) {
        exportFile(res.data?.header, res.data?.content, 'xlsx');
        message.success(
          intl.formatMessage({ id: 'plugin.user.integral-log.export-success' }),
        );
      } else {
        message.error(
          res.msg ||
            intl.formatMessage({
              id: 'plugin.user.integral-log.export-failed',
            }),
        );
      }
    } catch (e) {
      message.error(
        intl.formatMessage({ id: 'plugin.user.integral-log.export-failed' }),
      );
    } finally {
      setExporting(false);
    }
  };

  return (
    <ProTable<any>
      headerTitle={intl.formatMessage({ id: 'plugin.user.integral-logs' })}
      actionRef={actionRef}
      formRef={searchFormRef}
      rowKey="id"
      // 用搜索表单的 initialValues 预填，不要用 ProTable 的 params：
      // params 在每次请求都会覆盖表单筛选值，用户再改 user_id 会失效。
      form={{
        initialValues: props.initialUserId
          ? { user_id: props.initialUserId }
          : undefined,
      }}
      search={{ labelWidth: 'auto' }}
      toolBarRender={() => [
        <Button key="export" loading={exporting} onClick={handleExport}>
          {exporting
            ? intl.formatMessage({ id: 'plugin.user.integral-log.exporting' })
            : intl.formatMessage({ id: 'plugin.user.integral-log.export' })}
        </Button>,
      ]}
      request={async (params) => {
        const query: any = {
          ...buildIntegralLogQuery(params),
          current: params.current,
          pageSize: params.pageSize,
        };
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
  );
};

export default PluginUserIntegralLogsTable;
