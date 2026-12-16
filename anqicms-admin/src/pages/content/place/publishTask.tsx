import NewContainer from '@/components/NewContainer';
import {
  deletePlacePublishTask,
  getGeoBusinessList,
  getPlacePublishTasks,
  savePlacePublishTask,
} from '@/services/place';
import {
  ActionType,
  ModalForm,
  ProColumns,
  ProFormDigit,
  ProFormRadio,
  ProFormSelect,
  ProFormText,
  ProTable,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Button, message, Modal, Space, Tag } from 'antd';
import React, { useEffect, useMemo, useRef, useState } from 'react';

const REASON_KEYS: Record<string, string> = {
  simhash: 'content.place.publish-task.reason.simhash',
  banned_words: 'content.place.publish-task.reason.banned_words',
  phone_mismatch: 'content.place.publish-task.reason.phone_mismatch',
  company_mismatch: 'content.place.publish-task.reason.company_mismatch',
  publish_error: 'content.place.publish-task.reason.publish_error',
};

const PublishTaskList: React.FC = () => {
  const intl = useIntl();
  const actionRef = useRef<ActionType>();
  const [editVisible, setEditVisible] = useState<boolean>(false);
  const [editInfo, setEditInfo] = useState<any>({});
  const [newKey, setNewKey] = useState<string>('');
  const [businesses, setBusinesses] = useState<any[]>([]);

  useEffect(() => {
    getGeoBusinessList({ status: -1 }).then((res: any) => {
      if (res?.code === 0 && Array.isArray(res.data)) {
        setBusinesses(res.data);
      }
    });
  }, []);

  const bizNameMap = useMemo(() => {
    const map: Record<number, string> = {};
    for (const item of businesses) {
      map[Number(item.id)] = item.name;
    }
    return map;
  }, [businesses]);

  const reasonLabel = (key: string) => {
    const id = REASON_KEYS[key];
    return id ? intl.formatMessage({ id }) : key;
  };

  const handleEdit = (record: any) => {
    setEditInfo(record || { status: 1, daily_count: 2, publish_time: '09:00' });
    setEditVisible(true);
  };

  const handleToggle = async (record: any) => {
    const nextStatus = Number(record.status) === 1 ? 0 : 1;
    const res = await savePlacePublishTask({ id: record.id, status: nextStatus });
    if (res.code === 0) {
      message.success(
        res.msg ||
          intl.formatMessage({ id: 'content.place.publish-task.save.success' }),
      );
      actionRef.current?.reload();
    } else {
      message.error(res.msg);
    }
  };

  const handleRemove = (record: any) => {
    Modal.confirm({
      title: intl.formatMessage(
        { id: 'content.place.publish-task.delete.confirm' },
        { name: record.name },
      ),
      okText: intl.formatMessage({ id: 'content.place.common.confirm' }),
      cancelText: intl.formatMessage({ id: 'content.place.common.cancel' }),
      onOk: async () => {
        const res = await deletePlacePublishTask({ id: record.id });
        if (res.code === 0) {
          message.success(
            res.msg ||
              intl.formatMessage({
                id: 'content.place.publish-task.delete.success',
              }),
          );
          actionRef.current?.reload();
        } else {
          message.error(res.msg);
        }
      },
    });
  };

  const columns: ProColumns<any>[] = [
    {
      title: 'ID',
      dataIndex: 'id',
      hideInSearch: true,
      width: 70,
    },
    {
      title: intl.formatMessage({ id: 'content.place.publish-task.name' }),
      dataIndex: 'name',
    },
    {
      title: intl.formatMessage({ id: 'content.place.publish-task.biz' }),
      dataIndex: 'biz_id',
      hideInSearch: true,
      render: (_, record) =>
        bizNameMap[Number(record.biz_id)] || record.biz_id || '-',
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.publish-time',
      }),
      dataIndex: 'publish_time',
      hideInSearch: true,
      width: 100,
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.daily-count',
      }),
      dataIndex: 'daily_count',
      hideInSearch: true,
      width: 90,
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.status' }),
      dataIndex: 'status',
      valueEnum: {
        1: {
          text: intl.formatMessage({
            id: 'content.place.publish-task.status.enabled',
          }),
          status: 'Success',
        },
        0: {
          text: intl.formatMessage({
            id: 'content.place.publish-task.status.paused',
          }),
          status: 'Default',
        },
      },
      width: 90,
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.total-published',
      }),
      dataIndex: 'total_published',
      hideInSearch: true,
      width: 90,
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.error-count',
      }),
      dataIndex: 'error_count',
      hideInSearch: true,
      width: 90,
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.reject-rate',
      }),
      dataIndex: 'reject_rate',
      hideInSearch: true,
      width: 110,
      render: (_, record) => {
        const rate = Number(record.reject_rate || 0);
        return (
          <Tag color={rate > 30 ? 'red' : 'blue'}>{rate.toFixed(2)}%</Tag>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.reason-distribution',
      }),
      dataIndex: 'reason_distribution',
      hideInSearch: true,
      render: (_, record) => {
        const dist = record.reason_distribution || {};
        const entries = Object.keys(dist).sort();
        if (entries.length === 0) {
          return '-';
        }
        return (
          <Space size={4} wrap>
            {entries.map((key) => (
              <Tag color="red" key={key}>
                {reasonLabel(key)} × {dist[key]}
              </Tag>
            ))}
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-task.last-publish-time',
      }),
      dataIndex: 'last_publish_time',
      hideInSearch: true,
      width: 170,
      render: (_, record) => {
        const ts = Number(record.last_publish_time || 0);
        return ts > 0 ? new Date(ts * 1000).toLocaleString() : '-';
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      valueType: 'option',
      render: (_, record) => (
        <Space size={20}>
          <a key="edit" onClick={() => handleEdit(record)}>
            {intl.formatMessage({ id: 'setting.action.edit' })}
          </a>
          <a key="toggle" onClick={() => handleToggle(record)}>
            {Number(record.status) === 1
              ? intl.formatMessage({ id: 'content.place.publish-task.pause' })
              : intl.formatMessage({ id: 'content.place.publish-task.resume' })}
          </a>
          <a
            key="delete"
            className="text-red"
            onClick={() => handleRemove(record)}
          >
            {intl.formatMessage({ id: 'setting.system.delete' })}
          </a>
        </Space>
      ),
    },
  ];

  return (
    <NewContainer onTabChange={(key) => setNewKey(key)}>
      <ProTable<any>
        key={newKey}
        rowKey="id"
        actionRef={actionRef}
        headerTitle={intl.formatMessage({
          id: 'content.place.publish-task.title',
        })}
        search={{ defaultCollapsed: false }}
        pagination={false}
        columnsState={{
          persistenceKey: 'place-publish-task-table',
          persistenceType: 'localStorage',
        }}
        columns={columns}
        request={async (params) => {
          const res = await getPlacePublishTasks(params);
          if (res.code !== 0) {
            message.error(res.msg);
            return { data: [], success: false };
          }
          return {
            data: res.data || [],
            success: true,
          };
        }}
        toolBarRender={() => [
          <Button
            type="primary"
            key="add"
            onClick={() => handleEdit({})}
          >
            {intl.formatMessage({ id: 'content.place.publish-task.add' })}
          </Button>,
        ]}
      />
      {editVisible && (
        <ModalForm
          width={640}
          open={editVisible}
          title={
            editInfo.id
              ? intl.formatMessage({ id: 'content.place.publish-task.edit' })
              : intl.formatMessage({ id: 'content.place.publish-task.add' })
          }
          initialValues={editInfo}
          layout="horizontal"
          modalProps={{
            destroyOnClose: true,
            onCancel: () => setEditVisible(false),
          }}
          onFinish={async (values) => {
            const payload: any = {
              name: values.name,
              biz_id: Number(values.biz_id),
              publish_time: values.publish_time,
              daily_count: Number(values.daily_count),
              status: values.status === undefined ? 1 : Number(values.status),
            };
            if (editInfo.id) {
              payload.id = editInfo.id;
            }
            const res = await savePlacePublishTask(payload);
            if (res.code === 0) {
              message.success(
                res.msg ||
                  intl.formatMessage({
                    id: 'content.place.publish-task.save.success',
                  }),
              );
              setEditVisible(false);
              actionRef.current?.reload();
              return true;
            }
            message.error(res.msg);
            return false;
          }}
        >
          <ProFormText
            name="name"
            required
            label={intl.formatMessage({ id: 'content.place.publish-task.name' })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.publish-task.name.required',
                }),
              },
            ]}
          />
          <ProFormSelect
            name="biz_id"
            required
            label={intl.formatMessage({ id: 'content.place.publish-task.biz' })}
            options={businesses.map((item: any) => ({
              label: item.name,
              value: Number(item.id),
            }))}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.publish-task.biz.required',
                }),
              },
            ]}
          />
          <ProFormText
            name="publish_time"
            required
            label={intl.formatMessage({
              id: 'content.place.publish-task.publish-time',
            })}
            placeholder="09:00"
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.publish-task.publish-time.required',
                }),
              },
              {
                pattern: /^([01]\d|2[0-3]):[0-5]\d$/,
                message: intl.formatMessage({
                  id: 'content.place.publish-task.publish-time.invalid',
                }),
              },
            ]}
          />
          <ProFormDigit
            name="daily_count"
            required
            min={1}
            label={intl.formatMessage({
              id: 'content.place.publish-task.daily-count',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.publish-task.daily-count.required',
                }),
              },
            ]}
          />
          <ProFormRadio.Group
            name="status"
            label={intl.formatMessage({ id: 'content.place.region.status' })}
            options={[
              {
                label: intl.formatMessage({
                  id: 'content.place.publish-task.status.enabled',
                }),
                value: 1,
              },
              {
                label: intl.formatMessage({
                  id: 'content.place.publish-task.status.paused',
                }),
                value: 0,
              },
            ]}
          />
        </ModalForm>
      )}
    </NewContainer>
  );
};

export default PublishTaskList;