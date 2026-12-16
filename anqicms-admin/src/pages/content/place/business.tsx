import NewContainer from '@/components/NewContainer';
import {
  deleteGeoBusiness,
  getGeoBusinessList,
  saveGeoBusiness,
} from '@/services/place';
import {
  ActionType,
  ModalForm,
  ProColumns,
  ProFormInstance,
  ProFormRadio,
  ProFormText,
  ProFormTextArea,
  ProTable,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Button, message, Modal, Space, Tag } from 'antd';
import React, { useRef, useState } from 'react';

const BusinessList: React.FC = () => {
  const intl = useIntl();
  const actionRef = useRef<ActionType>();
  const formRef = useRef<ProFormInstance>();
  const [editVisible, setEditVisible] = useState<boolean>(false);
  const [editInfo, setEditInfo] = useState<any>({});
  const [newKey, setNewKey] = useState<string>('');

  const handleEdit = (record: any) => {
    setEditInfo(record || {});
    setEditVisible(true);
  };

  const handleRemove = (record: any) => {
    Modal.confirm({
      title: intl.formatMessage(
        { id: 'content.place.business.delete.confirm' },
        { name: record.name },
      ),
      okText: intl.formatMessage({ id: 'content.place.common.confirm' }),
      cancelText: intl.formatMessage({ id: 'content.place.common.cancel' }),
      onOk: async () => {
        const res = await deleteGeoBusiness({ id: record.id });
        if (res.code === 0) {
          message.success(
            res.msg ||
              intl.formatMessage({
                id: 'content.place.business.delete.success',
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
      width: 80,
    },
    {
      title: intl.formatMessage({ id: 'content.place.business.name' }),
      dataIndex: 'name',
      hideInSearch: true,
    },
    {
      title: intl.formatMessage({ id: 'content.place.business.pinyin-code' }),
      dataIndex: 'pinyin_code',
      hideInSearch: true,
      render: (_, record) => <Tag>{record.pinyin_code}</Tag>,
    },
    {
      title: intl.formatMessage({ id: 'content.place.business.keyword' }),
      dataIndex: 'keyword',
      hideInSearch: true,
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.status' }),
      dataIndex: 'status',
      valueEnum: {
        1: {
          text: intl.formatMessage({
            id: 'content.place.business.status.enabled',
          }),
          status: 'Success',
        },
        0: {
          text: intl.formatMessage({
            id: 'content.place.business.status.disabled',
          }),
          status: 'Default',
        },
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
          id: 'content.place.business.title',
        })}
        search={{ defaultCollapsed: false }}
        pagination={false}
        columnsState={{
          persistenceKey: 'place-business-table',
          persistenceType: 'localStorage',
        }}
        columns={columns}
        request={async (params) => {
          const query: any = {};
          if (params.status !== undefined && params.status !== '') {
            query.status = Number(params.status);
          }
          const res = await getGeoBusinessList(query);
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
            onClick={() => {
              handleEdit({ status: 1 });
            }}
          >
            {intl.formatMessage({ id: 'content.place.business.add' })}
          </Button>,
        ]}
      />
      {editVisible && (
        <ModalForm
          width={720}
          open={editVisible}
          title={
            editInfo.id
              ? intl.formatMessage({ id: 'content.place.business.edit' })
              : intl.formatMessage({ id: 'content.place.business.add' })
          }
          formRef={formRef}
          initialValues={editInfo}
          layout="horizontal"
          modalProps={{
            destroyOnClose: true,
            onCancel: () => setEditVisible(false),
          }}
          onFinish={async (values) => {
            const payload: any = {
              name: values.name,
              pinyin_code: values.pinyin_code,
              keyword: values.keyword || '',
              title_tpl: values.title_tpl || '',
              keywords_tpl: values.keywords_tpl || '',
              desc_tpl: values.desc_tpl || '',
              status: values.status === undefined ? 1 : Number(values.status),
            };
            if (editInfo.id) {
              payload.id = editInfo.id;
            }
            const res = await saveGeoBusiness(payload);
            if (res.code === 0) {
              message.success(
                res.msg ||
                  intl.formatMessage({
                    id: 'content.place.business.save.success',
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
            label={intl.formatMessage({ id: 'content.place.business.name' })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.business.name.required',
                }),
              },
            ]}
          />
          <ProFormText
            name="pinyin_code"
            required
            label={intl.formatMessage({
              id: 'content.place.business.pinyin-code',
            })}
            extra={intl.formatMessage({
              id: 'content.place.business.pinyin-code.extra',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.business.pinyin-code.required',
                }),
              },
              {
                pattern: /^[a-z0-9-]{1,32}$/,
                message: intl.formatMessage({
                  id: 'content.place.business.pinyin-code.invalid',
                }),
              },
            ]}
          />
          <ProFormText
            name="keyword"
            label={intl.formatMessage({ id: 'content.place.business.keyword' })}
          />
          <ProFormTextArea
            name="title_tpl"
            label={intl.formatMessage({
              id: 'content.place.business.title-tpl',
            })}
            extra={intl.formatMessage({
              id: 'content.place.business.tpl.extra',
            })}
            fieldProps={{ rows: 2 }}
          />
          <ProFormTextArea
            name="keywords_tpl"
            label={intl.formatMessage({
              id: 'content.place.business.keywords-tpl',
            })}
            fieldProps={{ rows: 2 }}
          />
          <ProFormTextArea
            name="desc_tpl"
            label={intl.formatMessage({
              id: 'content.place.business.desc-tpl',
            })}
            fieldProps={{ rows: 3 }}
          />
          <ProFormRadio.Group
            name="status"
            label={intl.formatMessage({ id: 'content.place.region.status' })}
            options={[
              {
                label: intl.formatMessage({
                  id: 'content.place.business.status.enabled',
                }),
                value: 1,
              },
              {
                label: intl.formatMessage({
                  id: 'content.place.business.status.disabled',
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

export default BusinessList;
