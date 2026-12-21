import {
  pluginDeleteUserInfo,
  pluginGetUserGroups,
  pluginGetUsers,
} from '@/services';
import {
  ActionType,
  PageContainer,
  ProColumns,
  ProFormRadio,
  ProFormSelect,
  ProTable,
} from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { Button, Dropdown, Modal, Space, Tag, message } from 'antd';
import dayjs from 'dayjs';
import React, { useEffect, useRef, useState } from 'react';
import BalanceForm from './components/balanceForm';
import IntegralForm from './components/integralForm';
import UserFieldSetting from './components/setting';
import UserForm from './components/userForm';

const PluginUser: React.FC = () => {
  const actionRef = useRef<ActionType>();
  const [currentUser, setCurrentUser] = useState<any>({});
  const [editVisible, setEditVisible] = useState<boolean>(false);
  const [balanceVisible, setBalanceVisible] = useState<boolean>(false);
  const [integralVisible, setIntegralVisible] = useState<boolean>(false);
  const [userGroups, setUserGroups] = useState<any[]>([]);
  const [userType, setUserType] = useState<string>('all');
  const intl = useIntl();

  const getUserGroups = () => {
    pluginGetUserGroups().then((res) => {
      setUserGroups(res.data || []);
    });
  };

  useEffect(() => {
    getUserGroups();
  }, []);

  const handleEditUser = async (record: any) => {
    setCurrentUser(record);
    setEditVisible(true);
  };

  const handleChangeBalance = (record: any) => {
    setCurrentUser(record);
    setBalanceVisible(true);
  };

  const handleChangeIntegral = (record: any) => {
    setCurrentUser(record);
    setIntegralVisible(true);
  };

  const handleDelete = (row: any) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'plugin.user.delete.confirm' }),
      onOk: () => {
        pluginDeleteUserInfo(row).then((res) => {
          message.info(res.msg);
          actionRef.current?.reload();
        });
      },
    });
  };

  const handleAddUser = () => {
    setCurrentUser({ status: 1 });
    setEditVisible(true);
  };

  const switchUserType = (type: string) => {
    if (type === userType) {
      return;
    }
    setUserType(type);
    actionRef.current?.reload();
  };

  const columns: ProColumns<any>[] = [
    {
      title: intl.formatMessage({ id: 'plugin.retailer.user-id' }),
      dataIndex: 'id',
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.user-name' }),
      dataIndex: 'user_name',
    },
    {
      // 职务只在后台设置，是结构化数据 author.jobTitle 的来源，列表里要能一眼核对。
      title: intl.formatMessage({ id: 'plugin.user.job-title' }),
      dataIndex: 'job_title',
      hideInSearch: true,
      ellipsis: true,
      width: 120,
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.phone' }),
      dataIndex: 'phone',
      render: (text, record) => {
        if (!text) {
          return '-';
        }
        return (
          <div>
            <div>{`+${record.phone_country || '86'} ${text}`}</div>
            {record.phone_verified ? (
              <Tag color="green">
                {intl.formatMessage({ id: 'plugin.user.verified' })}
              </Tag>
            ) : (
              <Tag color="orange">
                {intl.formatMessage({ id: 'plugin.user.unverified' })}
              </Tag>
            )}
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.email' }),
      hideInSearch: true,
      dataIndex: 'email',
      render: (text, record) => {
        return (
          <div>
            {record.email ? (
              <>
                {text || record.email}{' '}
                {record.email_verified ? (
                  <Tag color="green">
                    {intl.formatMessage({ id: 'plugin.user.verified' })}
                  </Tag>
                ) : (
                  <Tag color="orange">
                    {intl.formatMessage({ id: 'plugin.user.unverified' })}
                  </Tag>
                )}
              </>
            ) : (
              '-'
            )}{' '}
            {record.subscribed ? (
              <Tag color="green">
                {intl.formatMessage({ id: 'plugin.user.subscribed' })}
              </Tag>
            ) : (
              <Tag>
                {intl.formatMessage({ id: 'plugin.user.unsubscribed' })}
              </Tag>
            )}
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.remark' }),
      dataIndex: 'remark',
      hideInSearch: true,
      ellipsis: true,
      width: 160,
      render: (text) => text || '-',
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.balance' }),
      dataIndex: 'balance',
      render: (text, record) => {
        return (
          <div>
            {record.balance > 0 ? (record.balance / 100).toFixed(2) : '-'}
          </div>
        );
      },
    },
    {
      // 积分为整数，单位就是“积分”，不能像余额那样做除 100 的换算。
      title: intl.formatMessage({ id: 'plugin.user.integral' }),
      dataIndex: 'integral',
      hideInSearch: true,
      render: (text, record) => {
        return <div>{record.integral ?? text ?? 0}</div>;
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.avatar_url' }),
      dataIndex: 'full_avatar_url',
      hideInSearch: true,
      width: 70,
      render: (text, record) => {
        return text ? (
          <img src={record.full_avatar_url} className="list-thumb" />
        ) : null;
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.user.group' }),
      dataIndex: 'group_id',
      render: (_, entity) => {
        return (
          <div>
            <div>{entity.group?.title}</div>
            {entity.expire_time > 0 && (
              <div style={{ fontSize: 12, color: 'rgba(0, 0, 0, 0.45)' }}>
                <div>{intl.formatMessage({ id: 'plugin.user.expire' })}:</div>
                {dayjs(entity.expire_time * 1000).format('YYYY-MM-DD')}
              </div>
            )}
          </div>
        );
      },
      renderFormItem: (_, { fieldProps }) => {
        return (
          <ProFormSelect
            name="group_id"
            request={async () => {
              return [
                {
                  title: intl.formatMessage({ id: 'plugin.user.group.all' }),
                  id: 0,
                },
              ].concat(userGroups || []);
            }}
            fieldProps={{
              fieldNames: {
                label: 'title',
                value: 'id',
              },
              ...fieldProps,
            }}
          />
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'plugin.retailer.create-time' }),
      dataIndex: 'created_time',
      hideInSearch: true,
      render: (dom: any, entity) => {
        return dayjs(entity.created_time * 1000).format('YYYY-MM-DD HH:mm');
      },
    },
    {
      title: intl.formatMessage({ id: 'website.status' }),
      dataIndex: 'status',
      valueEnum: {
        0: {
          text: intl.formatMessage({ id: 'plugin.user.pending' }),
          status: 'Default',
        },
        1: {
          text: intl.formatMessage({ id: 'plugin.user.normal' }),
          status: 'Success',
        },
        [-1]: {
          text: intl.formatMessage({ id: 'plugin.user.blocked' }),
          status: 'Warning',
        },
      },
      renderFormItem: () => {
        return (
          <ProFormRadio.Group
            name="status"
            options={[
              {
                label: intl.formatMessage({ id: 'plugin.user.normal' }),
                value: 'normal',
              },
              {
                label: intl.formatMessage({ id: 'plugin.user.pending' }),
                value: 'pending',
              },
              {
                label: intl.formatMessage({ id: 'plugin.user.blocked' }),
                value: 'blocked',
              },
            ]}
          />
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      valueType: 'option',
      render: (_, record) => (
        <Space size={20}>
          <a
            key="edit"
            onClick={() => {
              handleEditUser(record);
            }}
          >
            <FormattedMessage id="setting.action.edit" />
          </a>
          <Dropdown
            key="more"
            menu={{
              items: [
                {
                  key: 'balance',
                  label: (
                    <a
                      onClick={() => {
                        handleChangeBalance(record);
                      }}
                    >
                      <FormattedMessage id="plugin.user.change-balance" />
                    </a>
                  ),
                },
                {
                  key: 'integral',
                  label: (
                    <a
                      onClick={() => {
                        handleChangeIntegral(record);
                      }}
                    >
                      <FormattedMessage id="plugin.user.change-integral" />
                    </a>
                  ),
                },
                {
                  key: 'integral-logs',
                  label: (
                    <a
                      onClick={() => {
                        history.push(`/plugin/commerce/user/integral?user_id=${record.id}`);
                      }}
                    >
                      <FormattedMessage id="plugin.user.integral-logs" />
                    </a>
                  ),
                },
                {
                  type: 'divider',
                },
                {
                  key: 'delete',
                  label: (
                    <a
                      className="text-red"
                      onClick={() => {
                        handleDelete(record);
                      }}
                    >
                      <FormattedMessage id="setting.system.delete" />
                    </a>
                  ),
                },
              ],
            }}
          >
            <a>
              <FormattedMessage id="content.action.more" />
            </a>
          </Dropdown>
        </Space>
      ),
    },
  ];

  return (
    <PageContainer>
      <ProTable<any>
        headerTitle={
          <Space>
            <Button
              onClick={() => switchUserType('all')}
              type={userType === 'all' ? 'primary' : 'default'}
            >
              {intl.formatMessage({ id: 'plugin.user.all' })}
            </Button>
            <Button
              onClick={() => switchUserType('subscribed')}
              type={userType === 'subscribed' ? 'primary' : 'default'}
            >
              {intl.formatMessage({ id: 'plugin.user.subscribed' })}
            </Button>
            <Button
              onClick={() => switchUserType('ordered')}
              type={userType === 'ordered' ? 'primary' : 'default'}
            >
              {intl.formatMessage({ id: 'plugin.user.ordered' })}
            </Button>
            <Button
              onClick={() => switchUserType('repurchase')}
              type={userType === 'repurchase' ? 'primary' : 'default'}
            >
              {intl.formatMessage({ id: 'plugin.user.repurchase' })}
            </Button>
          </Space>
        }
        actionRef={actionRef}
        rowKey="id"
        toolBarRender={() => [
          <Button key="add" onClick={handleAddUser}>
            <FormattedMessage id="plugin.user.add" />
          </Button>,
          <UserFieldSetting key="setting">
            <Button>
              <FormattedMessage id="plugin.user.setting" />
            </Button>
          </UserFieldSetting>,
          <Button
            key="recycle"
            onClick={() => history.push('/plugin/commerce/user/recycle')}
          >
            <FormattedMessage id="plugin.recycle.title.user" />
          </Button>,
        ]}
        tableAlertOptionRender={false}
        request={(params) => {
          params.user_type = userType;
          return pluginGetUsers(params);
        }}
        columnsState={{
          persistenceKey: 'user-table',
          persistenceType: 'localStorage',
        }}
        columns={columns}
        rowSelection={false}
        pagination={{
          showSizeChanger: true,
          showQuickJumper: true,
        }}
      />
      {editVisible && (
        <UserForm
          open={editVisible}
          user={currentUser}
          onCancel={() => {
            setEditVisible(false);
          }}
          onSubmit={async () => {
            setEditVisible(false);
            if (actionRef.current) {
              actionRef.current.reload();
            }
          }}
        />
      )}
      {balanceVisible && (
        <BalanceForm
          open={balanceVisible}
          user={currentUser}
          onCancel={() => {
            setBalanceVisible(false);
          }}
          onSubmit={async () => {
            setBalanceVisible(false);
            if (actionRef.current) {
              actionRef.current.reload();
            }
          }}
        />
      )}
      {integralVisible && (
        <IntegralForm
          open={integralVisible}
          user={currentUser}
          onCancel={() => {
            setIntegralVisible(false);
          }}
          onSubmit={async () => {
            setIntegralVisible(false);
            if (actionRef.current) {
              actionRef.current.reload();
            }
          }}
        />
      )}
    </PageContainer>
  );
};

export default PluginUser;
