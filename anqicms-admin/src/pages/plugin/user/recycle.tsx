import {
  pluginGetUserRecycle,
  pluginPurgeUser,
  pluginRestoreUser,
} from '@/services';
import { ActionType, ProColumns, ProTable } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { Button, Modal, Space, message } from 'antd';
import dayjs from 'dayjs';
import React, { useRef, useState } from 'react';

const UserRecycle: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const [selectedRowKeys, setSelectedRowKeys] = useState<any[]>([]);
  const intl = useIntl();

  const run = async (fn: (body: any) => Promise<any>, keys: any[]) => {
    const res = await fn({ ids: keys });
    if (res.code === 0) {
      message.success(res.msg);
      setSelectedRowKeys([]);
      actionRef.current?.reloadAndRest?.();
    } else {
      message.error(res.msg);
    }
  };

  const handleRestore = (keys: any[]) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.recycle.restore.confirm' }),
      onOk: () => run(pluginRestoreUser, keys),
    });
  };

  const handlePurge = (keys: any[]) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.recycle.purge.confirm' }),
      okType: 'danger',
      onOk: () => run(pluginPurgeUser, keys),
    });
  };

  const columns: ProColumns<any>[] = [
    { title: intl.formatMessage({ id: 'plugin.retailer.user-id' }), dataIndex: 'id' },
    {
      title: intl.formatMessage({ id: 'plugin.user.user-name' }),
      dataIndex: 'user_name',
    },
    { title: intl.formatMessage({ id: 'plugin.user.email' }), dataIndex: 'email' },
    { title: intl.formatMessage({ id: 'plugin.user.phone' }), dataIndex: 'phone' },
    {
      title: intl.formatMessage({ id: 'plugin.recycle.deleted-at' }),
      dataIndex: 'recycled_at',
      render: (_, record) =>
        dayjs(record.recycled_at * 1000).format('YYYY-MM-DD HH:mm'),
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      valueType: 'option',
      width: 180,
      render: (_, record) => (
        <Space size={8} wrap>
          <a onClick={() => handleRestore([record.id])}>
            <FormattedMessage id="plugin.recycle.restore" />
          </a>
          <a onClick={() => handlePurge([record.id])}>
            <FormattedMessage id="plugin.recycle.purge" />
          </a>
        </Space>
      ),
    },
  ];

  return (
    <ProTable<any>
      actionRef={actionRef}
      rowKey="id"
      headerTitle={intl.formatMessage({ id: 'plugin.recycle.title.user' })}
      search={false}
      request={async (params) => pluginGetUserRecycle(params)}
      columns={columns}
      rowSelection={{
        selectedRowKeys,
        onChange: (keys) => setSelectedRowKeys(keys),
      }}
      toolBarRender={() => [
        selectedRowKeys.length > 0 && (
          <Button key="restore" onClick={() => handleRestore(selectedRowKeys)}>
            <FormattedMessage id="plugin.recycle.restore" />
          </Button>
        ),
        selectedRowKeys.length > 0 && (
          <Button
            key="purge"
            danger
            onClick={() => handlePurge(selectedRowKeys)}
          >
            <FormattedMessage id="plugin.recycle.purge" />
          </Button>
        ),
      ]}
      pagination={{ showSizeChanger: true, showQuickJumper: true }}
    />
  );
};

export default UserRecycle;
