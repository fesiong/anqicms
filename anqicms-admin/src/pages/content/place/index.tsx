import NewContainer from '@/components/NewContainer';
import { useVipModal } from '@/components/vipModal';
import {
  deletePlace,
  getGeoBusinessList,
  getPlaces,
  getPlaceSetting,
} from '@/services/place';
import {
  ActionType,
  ProColumns,
  ProFormInstance,
  ProTable,
} from '@ant-design/pro-components';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { Button, Empty, message, Modal, Space, Tag, Tooltip } from 'antd';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import MultiPlaceAdd from './components/multi';
import RegionSearchSelect from './components/regionSearchSelect';
import PlaceSetting from './components/setting';
import {
  buildDeletePlacePayload,
  buildPlaceListRequest,
  emptyPlaceListResult,
  isFrozenDeleteRequiresConfirm,
  normalizePlaceListResponse,
} from './utils';
import './index.less';

let lastParams: any = {};

const PlaceList: React.FC = () => {
  const { checkVip, VipModal } = useVipModal();
  const actionRef = useRef<ActionType>();
  const formRef = useRef<ProFormInstance>();
  const [setting, setSetting] = useState<any>({});
  const [selectedRowKeys, setSelectedRowKeys] = useState<any[]>([]);
  const [currentPlace, setCurrentPlace] = useState<any>({});
  const [firstFetch, setFirstFetch] = useState<boolean>(false);
  const [settingVisible, setSettingVisible] = useState<boolean>(false);
  const [multiVisible, setMultiVisible] = useState<boolean>(false);
  const [newKey, setNewKey] = useState<string>('');
  const [isSubSite, setIsSubSite] = useState<boolean>(false);
  const [businesses, setBusinesses] = useState<any[]>([]);
  const intl = useIntl();

  const getSetting = async () => {
    const res = await getPlaceSetting({});
    let setting = res.data || { fields: [] };
    setSetting(setting);
  };

  const loadBusinesses = async () => {
    const res = await getGeoBusinessList({ status: -1 });
    if (res.code === 0) {
      setBusinesses(res.data || []);
    }
  };

  const businessOptions = useMemo(
    () =>
      businesses.map((item: any) => ({
        label: `${item.name} (${item.pinyin_code})`,
        value: item.id,
      })),
    [businesses],
  );

  const businessName = (record: any) => {
    if (record.biz_name) {
      return record.biz_name;
    }
    if (!record.biz_id) {
      return '-';
    }
    const found = businesses.find((item: any) => item.id === record.biz_id);
    return found ? found.name : `#${record.biz_id}`;
  };

  const regionName = (record: any) => {
    if (record.region_path) {
      return record.region_path;
    }
    if (record.region_name) {
      return record.region_name;
    }
    if (!record.region_id) {
      return '-';
    }
    return `#${record.region_id}`;
  };

  const levelLabel = (level: number) => {
    const safe = level === 1 || level === 2 ? level : 0;
    return intl.formatMessage({ id: `content.place.level.${safe}` });
  };

  const onTabChange = (key: string, isSubSite: boolean) => {
    getSetting();
    setNewKey(key);
    setIsSubSite(isSubSite);
  };

  useEffect(() => {
    getSetting();
    loadBusinesses();
  }, []);

  const beforeSearch = (searchParams: any) => {
    let params = searchParams;
    if (!firstFetch) {
      setFirstFetch(true);
      const searchParams = new URLSearchParams(window.location.search);
      lastParams.parent_id = Number(searchParams.get('parent_id') || 0);
      lastParams.status = searchParams.get('status') || 'ok';
      formRef.current?.setFieldsValue(lastParams);
      params = lastParams;
    } else {
      lastParams = params;
    }

    return params;
  };

  const getExactCount = () => {
    message.loading(intl.formatMessage({ id: 'content.count.loading' }));
    lastParams.exact = true;
    actionRef.current?.reload?.();
  };

  const handleRemove = async (selectedRowKeys: any[]) => {
    Modal.confirm({
      title: intl.formatMessage({ id: 'content.place.delete.confirm' }),
      onOk: async () => {
        const hide = message.loading(
          intl.formatMessage({ id: 'content.delete.deletting' }),
          0,
        );
        if (!selectedRowKeys || !selectedRowKeys.length) {
          hide();
          return true;
        }
        const frozenIds: any[] = [];
        let deleted = 0;
        const refresh = () => {
          setSelectedRowKeys([]);
          actionRef.current?.reloadAndRest?.();
        };
        try {
          for (let item of selectedRowKeys) {
            const res = await deletePlace(
              buildDeletePlacePayload(item, false),
            );
            if (res.code === 0) {
              deleted += 1;
              continue;
            }
            if (isFrozenDeleteRequiresConfirm(res)) {
              frozenIds.push(item);
              continue;
            }
            throw new Error(res.msg);
          }
        } catch (error: any) {
          hide();
          message.error(
            error?.message ||
              intl.formatMessage({ id: 'content.delete.failure' }),
          );
          if (deleted > 0) {
            refresh();
          }
          return true;
        }
        hide();
        if (frozenIds.length === 0) {
          message.success(intl.formatMessage({ id: 'content.delete.success' }));
          refresh();
          return true;
        }
        if (deleted > 0) {
          message.success(intl.formatMessage({ id: 'content.delete.success' }));
          refresh();
        }
        Modal.confirm({
          title: intl.formatMessage(
            { id: 'content.place.delete.frozen-confirm' },
            { count: frozenIds.length },
          ),
          onOk: async () => {
            const hideFrozen = message.loading(
              intl.formatMessage({ id: 'content.delete.deletting' }),
              0,
            );
            try {
              for (let item of frozenIds) {
                const res = await deletePlace(
                  buildDeletePlacePayload(item, true),
                );
                if (res.code !== 0) {
                  throw new Error(res.msg);
                }
              }
              hideFrozen();
              message.success(
                intl.formatMessage({ id: 'content.delete.success' }),
              );
              refresh();
              return true;
            } catch (error: any) {
              hideFrozen();
              message.error(
                error?.message ||
                  intl.formatMessage({ id: 'content.delete.failure' }),
              );
              refresh();
              return true;
            }
          },
        });
        return true;
      },
    });
  };

  const handleEditPlace = async (record: any) => {
    history.push(
      '/archive/place/detail?id=' +
        (record.id || 'new') +
        '&parent_id=' +
        record.parent_id,
    );
  };

  const handleAddPlace = () => {
    checkVip(() => {
      handleEditPlace({});
    }, intl.formatMessage({ id: 'content.place.vip.city' }));
  };

  const handleAddMultiPlace = async (record: any) => {
    checkVip(() => {
      setCurrentPlace(record);
      setMultiVisible(true);
    }, intl.formatMessage({ id: 'content.place.vip.city' }));
  };

  const handleShowSetting = () => {
    checkVip(() => {
      setSettingVisible(true);
    }, intl.formatMessage({ id: 'content.place.vip.city' }));
  };

  const columns: ProColumns<any>[] = [
    {
      title: 'ID',
      dataIndex: 'id',
      hideInSearch: true,
    },
    {
      title: intl.formatMessage({ id: 'content.sort.name' }),
      dataIndex: 'sort',
      hideInSearch: true,
    },
    {
      title: intl.formatMessage({ id: 'content.place.biz' }),
      dataIndex: 'biz_id',
      valueType: 'select',
      fieldProps: {
        options: businessOptions,
        showSearch: true,
        allowClear: true,
        optionFilterProp: 'label',
      },
      render: (_, record) => businessName(record),
    },
    {
      title: intl.formatMessage({ id: 'content.place.region' }),
      dataIndex: 'region_id',
      renderFormItem: () => (
        <RegionSearchSelect
          status={0}
          placeholder={intl.formatMessage({
            id: 'content.place.region.keyword.placeholder',
          })}
        />
      ),
      render: (_, record) => regionName(record),
    },
    {
      title: intl.formatMessage({ id: 'content.place.level' }),
      dataIndex: 'level',
      valueEnum: {
        0: { text: intl.formatMessage({ id: 'content.place.level.0' }) },
        1: { text: intl.formatMessage({ id: 'content.place.level.1' }) },
        2: { text: intl.formatMessage({ id: 'content.place.level.2' }) },
      },
      render: (_, record) => (
        <Tag>{levelLabel(Number(record.level || 0))}</Tag>
      ),
    },
    {
      title: intl.formatMessage({ id: 'content.place.publish-status' }),
      dataIndex: 'published',
      valueEnum: {
        1: {
          text: intl.formatMessage({ id: 'content.place.publish-status.1' }),
          status: 'Success',
        },
        0: {
          text: intl.formatMessage({ id: 'content.place.publish-status.0' }),
          status: 'Default',
        },
      },
      render: (_, record) => (
        <Space size={4}>
          {Number(record.published_at || 0) > 0 ? (
            <Tag color="green">
              {intl.formatMessage({ id: 'content.place.publish-status.1' })}
            </Tag>
          ) : (
            <Tag>
              {intl.formatMessage({ id: 'content.place.publish-status.0' })}
            </Tag>
          )}
          {Number(record.frozen_at || 0) > 0 && (
            <Tag color="orange">
              {intl.formatMessage({ id: 'content.place.frozen' })}
            </Tag>
          )}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({ id: 'content.place.title' }),
      dataIndex: 'title',
      //hideInSearch: true,
      filters: true,
      render: (dom, entity) => {
        return (
          <>
            {entity.spacer}
            <a href={entity.link} target="_blank" rel="noreferrer">
              {dom}
            </a>
          </>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'content.place.template' }),
      dataIndex: 'template',
      hideInSearch: true,
    },
    {
      title: intl.formatMessage({ id: 'content.category.status' }),
      dataIndex: 'status',
      hideInSearch: true,
      valueEnum: {
        0: {
          text: intl.formatMessage({ id: 'content.category.status.hide' }),
          status: 'Default',
        },
        1: {
          text: intl.formatMessage({ id: 'content.category.status.ok' }),
          status: 'Success',
        },
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      valueType: 'option',
      render: (_, record) => (
        <Space size={20}>
          {!isSubSite && (
            <>
              <a
                key="add-child"
                onClick={() => {
                  handleEditPlace({
                    parent_id: record.id,
                    status: 1,
                  });
                }}
              >
                <FormattedMessage id="content.place.add-children" />
              </a>
              <a
                key="add"
                onClick={() => {
                  handleAddMultiPlace({
                    parent_id: record.id,
                    status: 1,
                  });
                }}
              >
                <FormattedMessage id="content.place.batch-add-children" />
              </a>
            </>
          )}
          <a
            key="edit"
            onClick={() => {
              handleEditPlace(record);
            }}
          >
            <FormattedMessage id="setting.action.edit" />
          </a>
          <a
            className="text-red"
            key="delete"
            onClick={() => {
              handleRemove([record.id]);
            }}
          >
            <FormattedMessage id="setting.system.delete" />
          </a>
        </Space>
      ),
    },
  ];

  return (
    <NewContainer onTabChange={onTabChange}>
      <ProTable<any>
        key={newKey}
        headerTitle={intl.formatMessage({ id: 'menu.archive.place.list' })}
        actionRef={actionRef}
        rowKey="id"
        search={{
          span: { xs: 24, sm: 12, md: 8, lg: 8, xl: 8, xxl: 8 },
          defaultCollapsed: false,
        }}
        formRef={formRef}
        form={{
          initialValues: lastParams,
        }}
        beforeSearchSubmit={beforeSearch}
        toolBarRender={() => [
          <Button
            type="default"
            key="fields"
            onClick={() => {
              handleShowSetting();
            }}
          >
            <FormattedMessage id="content.place.setting" />
          </Button>,
          <Button
            type="default"
            key="region"
            onClick={() => {
              history.push('/archive/place/region');
            }}
          >
            {intl.formatMessage({ id: 'content.place.region.title' })}
          </Button>,
          <Button
            type="default"
            key="business"
            onClick={() => {
              history.push('/archive/place/business');
            }}
          >
            {intl.formatMessage({ id: 'content.place.business.title' })}
          </Button>,
          <Button
            type="default"
            key="batch"
            onClick={() => {
              history.push('/archive/place/batch');
            }}
          >
            {intl.formatMessage({ id: 'content.place.batch.title' })}
          </Button>,
          <Button
            type="default"
            key="publish"
            onClick={() => {
              history.push('/archive/place/publish');
            }}
          >
            {intl.formatMessage({ id: 'content.place.publish-task.title' })}
          </Button>,
          !isSubSite && (
            <Button
              type="default"
              key="add2"
              onClick={() => {
                handleAddMultiPlace({
                  parent_id: 0,
                  status: 1,
                });
              }}
            >
              <FormattedMessage id="content.place.batch-add" />
            </Button>
          ),
          !isSubSite && (
            <Button
              type="default"
              key="add"
              onClick={() => {
                handleAddPlace();
              }}
            >
              <FormattedMessage id="content.place.add" />
            </Button>
          ),
        ]}
        tableAlertOptionRender={({ selectedRowKeys, onCleanSelected }) => (
          <Space>
            <Button
              size={'small'}
              onClick={() => {
                handleRemove(selectedRowKeys);
              }}
            >
              <FormattedMessage id="content.option.batch-delete" />
            </Button>
            <Button type="link" size={'small'} onClick={onCleanSelected}>
              <FormattedMessage id="content.option.cancel-select" />
            </Button>
          </Space>
        )}
        request={async (params) => {
          if (!setting.open) {
            return emptyPlaceListResult();
          }
          // Mirror the archive list: keep the user's exact selection across
          // reloads, send it to the backend, then store the returned exact flag.
          const requestExact = lastParams.exact === true;
          lastParams = params;
          const res = await getPlaces(buildPlaceListRequest(params, requestExact));
          const normalized = normalizePlaceListResponse(res);
          lastParams.exact = normalized.exact;
          return normalized;
        }}
        locale={
          !setting.open
            ? {
                emptyText: (
                  <Empty
                    description={intl.formatMessage({
                      id: 'content.place.not-open',
                    })}
                  >
                    <Button
                      type="default"
                      key="fields"
                      onClick={() => {
                        handleShowSetting();
                      }}
                    >
                      <FormattedMessage id="content.place.setting" />
                    </Button>
                  </Empty>
                ),
              }
            : {}
        }
        columnsState={{
          persistenceKey: 'place-table',
          persistenceType: 'localStorage',
        }}
        columns={columns}
        rowSelection={{
          onChange: (selectedRowKeys) => {
            setSelectedRowKeys(selectedRowKeys);
          },
        }}
        pagination={{
          showSizeChanger: true,
          showQuickJumper: true,
          pageSizeOptions: ['10', '20', '50', '100'],
          defaultCurrent: lastParams.current,
          defaultPageSize: lastParams.pageSize,
          showTotal: (total, range) => (
            <div>
              {lastParams.exact === false && (
                <Tooltip
                  title={intl.formatMessage({
                    id: 'content.count.tips.tooltip',
                  })}
                >
                  <Tag className="link" color="orange" onClick={getExactCount}>
                    <FormattedMessage id="content.count.tips" />
                  </Tag>
                </Tooltip>
              )}
              <FormattedMessage
                id="content.place.total"
                values={{ total: total, range0: range[0], range1: range[1] }}
              />
            </div>
          ),
        }}
      />
      {settingVisible && (
        <PlaceSetting
          open={settingVisible}
          onCancel={() => setSettingVisible(false)}
          onSubmit={async () => {
            getSetting();
            setSettingVisible(false);
            actionRef.current?.reloadAndRest?.();
          }}
        />
      )}
      {multiVisible && (
        <MultiPlaceAdd
          open={multiVisible}
          onCancel={() => setMultiVisible(false)}
          onSubmit={async () => {
            setSelectedRowKeys([]);
            setMultiVisible(false);
            actionRef.current?.reloadAndRest?.();
          }}
          place={currentPlace}
        />
      )}
      <VipModal />
    </NewContainer>
  );
};

export default PlaceList;
