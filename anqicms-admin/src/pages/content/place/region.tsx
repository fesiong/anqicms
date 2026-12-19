import NewContainer from '@/components/NewContainer';
import {
  deleteGeoRegion,
  getRegionCount,
  getRegions,
  saveGeoRegion,
} from '@/services/place';
import {
  ModalForm,
  ProFormDigit,
  ProFormInstance,
  ProFormRadio,
  ProFormText,
} from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import {
  Button,
  Input,
  message,
  Modal,
  Space,
  Switch,
  Table,
  Tag,
} from 'antd';
import React, { useEffect, useRef, useState } from 'react';

// 区域库按需展开：省/市节点先挂空 children，rc-table 才会渲染展开箭头；
// 区县级（level>=3）是叶子，不挂 children，避免出现无意义的展开图标。
function isExpandableRegion(node: any) {
  return Number(node?.level || 0) < 3;
}

function normalizeRegionNodes(nodes: any[]): any[] {
  return (nodes || []).map((node) => {
    if (isExpandableRegion(node) && !Array.isArray(node.children)) {
      return { ...node, children: [] };
    }
    return node;
  });
}

function attachChildren(
  nodes: any[],
  parentId: number,
  children: any[],
): any[] {
  const normalizedChildren = normalizeRegionNodes(children);
  const attach = (list: any[]): any[] =>
    list.map((node) => {
      if (node.id === parentId) {
        return { ...node, children: normalizedChildren, childrenLoaded: true };
      }
      if (node.children && node.children.length) {
        return {
          ...node,
          children: attach(node.children),
        };
      }
      return node;
    });
  return attach(nodes);
}

const RegionList: React.FC = () => {
  const intl = useIntl();
  const formRef = useRef<ProFormInstance>();
  const [treeData, setTreeData] = useState<any[]>([]);
  const [loading, setLoading] = useState<boolean>(false);
  const [expandedKeys, setExpandedKeys] = useState<number[]>([]);
  const [flatMode, setFlatMode] = useState<boolean>(false);
  const [keywordInput, setKeywordInput] = useState<string>('');
  const [searchKeyword, setSearchKeyword] = useState<string>('');
  const [editVisible, setEditVisible] = useState<boolean>(false);
  const [editInfo, setEditInfo] = useState<any>({});
  const [fanoutMap, setFanoutMap] = useState<Record<number, number>>({});
  const [newKey, setNewKey] = useState<string>('');

  const levelText = (level: number) => {
    const safe = level >= 0 && level <= 3 ? level : 3;
    return intl.formatMessage({ id: `content.place.region.level.${safe}` });
  };

  const loadRoots = async () => {
    setLoading(true);
    try {
      const res = await getRegions({ parent_id: 0, status: 0 });
      if (res.code === 0) {
        setTreeData(normalizeRegionNodes(res.data || []));
        setExpandedKeys([]);
      } else {
        message.error(res.msg);
      }
    } finally {
      setLoading(false);
    }
  };

  const loadSearch = async (kw: string) => {
    const trimmed = (kw || '').trim();
    if (!trimmed) {
      setFlatMode(false);
      setSearchKeyword('');
      setFanoutMap({});
      await loadRoots();
      return;
    }
    setLoading(true);
    try {
      const res = await getRegions({ keyword: trimmed, status: 0 });
      if (res.code === 0) {
        setTreeData(res.data || []);
        setFlatMode(true);
        setSearchKeyword(trimmed);
        setExpandedKeys([]);
        setFanoutMap({});
      } else {
        message.error(res.msg);
      }
    } finally {
      setLoading(false);
    }
  };

  const reloadCurrent = async () => {
    if (flatMode && searchKeyword) {
      await loadSearch(searchKeyword);
    } else {
      await loadRoots();
    }
  };

  useEffect(() => {
    loadRoots();
  }, []);

  const handleExpand = async (expanded: boolean, record: any) => {
    if (!expanded) {
      setExpandedKeys((prev) => prev.filter((id) => id !== record.id));
      return;
    }
    setExpandedKeys((prev) =>
      prev.includes(record.id) ? prev : [...prev, record.id],
    );
    if (record.childrenLoaded) {
      return;
    }
    const res = await getRegions({ parent_id: record.id, status: 0 });
    if (res.code !== 0) {
      message.error(res.msg);
      return;
    }
    setTreeData((prev) => attachChildren(prev, record.id, res.data || []));
  };

  const handleToggleStatus = async (record: any, checked: boolean) => {
    const res = await saveGeoRegion({
      id: record.id,
      status: checked ? 1 : 2,
    });
    if (res.code === 0) {
      message.success(
        intl.formatMessage({ id: 'content.place.region.toggle.success' }),
      );
      await reloadCurrent();
    } else {
      message.error(res.msg);
    }
  };

  const handleDelete = (record: any) => {
    Modal.confirm({
      title: intl.formatMessage(
        { id: 'content.place.region.delete.confirm' },
        { name: record.name },
      ),
      okText: intl.formatMessage({ id: 'content.place.common.confirm' }),
      cancelText: intl.formatMessage({ id: 'content.place.common.cancel' }),
      onOk: async () => {
        const res = await deleteGeoRegion({ id: record.id });
        if (res.code === 0) {
          message.success(
            res.msg ||
              intl.formatMessage({
                id: 'content.place.region.delete.success',
              }),
          );
          await reloadCurrent();
        } else {
          message.error(res.msg);
        }
      },
    });
  };

  const handleFanout = async (record: any) => {
    const res = await getRegionCount({ parent_id: record.id });
    if (res.code === 0) {
      setFanoutMap((prev) => ({
        ...prev,
        [record.id]: res.data?.count || 0,
      }));
    } else {
      message.error(res.msg);
    }
  };

  const handleSave = async (values: any) => {
    const toNumber = (val: any) => {
      if (val === undefined || val === null || val === '') {
        return 0;
      }
      return Number(val);
    };
    const payload: any = {
      name: values.name,
      pinyin: values.pinyin || '',
      pinyin_abbr: values.pinyin_abbr || '',
      sort: values.sort === undefined ? 99 : Number(values.sort),
      status: values.status === undefined ? 1 : Number(values.status),
      latitude: toNumber(values.latitude),
      longitude: toNumber(values.longitude),
      timezone: (values.timezone || '').trim(),
    };
    if (editInfo.id) {
      payload.id = editInfo.id;
    } else {
      payload.parent_id = editInfo.parent_id || 0;
    }
    const res = await saveGeoRegion(payload);
    if (res.code === 0) {
      message.success(
        res.msg ||
          intl.formatMessage({ id: 'content.place.region.save.success' }),
      );
      setEditVisible(false);
      await reloadCurrent();
      return true;
    }
    message.error(res.msg);
    return false;
  };

  const columns: any[] = [
    {
      title: intl.formatMessage({ id: 'content.place.region.name' }),
      dataIndex: 'name',
      width: 200,
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.level' }),
      dataIndex: 'level',
      width: 100,
      render: (_: any, record: any) => (
        <Tag>{levelText(Number(record.level || 0))}</Tag>
      ),
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.merger-name' }),
      dataIndex: 'merger_name',
      ellipsis: true,
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.pinyin' }),
      dataIndex: 'pinyin',
      width: 140,
      render: (_: any, record: any) => record.pinyin || '-',
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.coordinates' }),
      dataIndex: 'latitude',
      width: 190,
      render: (_: any, record: any) => {
        const lat = Number(record.latitude || 0);
        const lng = Number(record.longitude || 0);
        if (!lat && !lng) {
          return intl.formatMessage({
            id: 'content.place.region.coordinates.unset',
          });
        }
        return `${lat}, ${lng}`;
      },
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.sort' }),
      dataIndex: 'sort',
      width: 80,
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.status' }),
      dataIndex: 'status',
      width: 100,
      render: (_: any, record: any) => (
        <Switch
          checked={Number(record.status) === 1}
          onChange={(checked) => handleToggleStatus(record, checked)}
        />
      ),
    },
    {
      title: intl.formatMessage({ id: 'content.place.region.fanout' }),
      dataIndex: 'fanout',
      width: 220,
      render: (_: any, record: any) => {
        const count = fanoutMap[record.id];
        if (count === undefined) {
          return (
            <a onClick={() => handleFanout(record)}>
              {intl.formatMessage({ id: 'content.place.region.fanout' })}
            </a>
          );
        }
        return (
          <Tag color={count > 0 ? 'green' : 'default'}>
            {count > 0
              ? intl.formatMessage(
                  { id: 'content.place.region.fanout.result' },
                  { count },
                )
              : intl.formatMessage({
                  id: 'content.place.region.fanout.empty',
                })}
          </Tag>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'setting.action' }),
      dataIndex: 'option',
      width: 240,
      render: (_: any, record: any) => (
        <Space size={16}>
          <a
            onClick={() => {
              setEditInfo({
                parent_id: record.id,
                parent_name: record.name,
                status: 1,
                sort: 99,
              });
              setEditVisible(true);
            }}
          >
            {intl.formatMessage({ id: 'content.place.region.add-child' })}
          </a>
          <a
            onClick={() => {
              setEditInfo(record);
              setEditVisible(true);
            }}
          >
            {intl.formatMessage({ id: 'setting.action.edit' })}
          </a>
          <a className="text-red" onClick={() => handleDelete(record)}>
            {intl.formatMessage({ id: 'setting.system.delete' })}
          </a>
        </Space>
      ),
    },
  ];

  return (
    <NewContainer onTabChange={(key) => setNewKey(key)}>
      <div
        style={{
          display: 'flex',
          justifyContent: 'space-between',
          marginBottom: 16,
          gap: 12,
          flexWrap: 'wrap',
        }}
      >
        <Space>
          <Input
            allowClear
            style={{ width: 320 }}
            value={keywordInput}
            onChange={(e) => {
              const val = e.target.value;
              setKeywordInput(val);
              if (!val.trim()) {
                loadSearch('');
              }
            }}
            onPressEnter={() => loadSearch(keywordInput)}
            placeholder={intl.formatMessage({
              id: 'content.place.region.keyword.placeholder',
            })}
          />
          <Button onClick={() => loadSearch(keywordInput)}>
            {intl.formatMessage({ id: 'content.place.common.search' })}
          </Button>
          <Button onClick={() => loadSearch('')}>
            {intl.formatMessage({ id: 'content.place.common.refresh' })}
          </Button>
        </Space>
        <Button
          type="primary"
          onClick={() => {
            setEditInfo({ parent_id: 0, status: 1, sort: 99 });
            setEditVisible(true);
          }}
        >
          {intl.formatMessage({ id: 'content.place.region.add' })}
        </Button>
      </div>
      <Table
        key={newKey}
        rowKey="id"
        loading={loading}
        dataSource={treeData}
        columns={columns}
        pagination={false}
        expandable={{
          expandedRowKeys: expandedKeys,
          onExpand: handleExpand,
          rowExpandable: (record: any) => !flatMode && Number(record.level || 0) < 3,
        }}
      />
      {editVisible && (
        <ModalForm
          width={640}
          open={editVisible}
          title={
            editInfo.id
              ? intl.formatMessage({ id: 'content.place.region.edit' })
              : intl.formatMessage({ id: 'content.place.region.add' })
          }
          formRef={formRef}
          initialValues={editInfo}
          layout="horizontal"
          modalProps={{
            destroyOnClose: true,
            onCancel: () => setEditVisible(false),
          }}
          onFinish={handleSave}
        >
          {!editInfo.id &&
            (!editInfo.parent_id ? (
              <div style={{ marginBottom: 12 }}>
                <Tag>
                  {intl.formatMessage({ id: 'content.place.region.root' })}
                </Tag>
              </div>
            ) : (
              <div style={{ marginBottom: 12 }}>
                <Tag color="blue">
                  {intl.formatMessage({ id: 'content.place.region.parent' })}:{' '}
                  {editInfo.parent_name}
                </Tag>
              </div>
            ))}
          <ProFormText
            name="name"
            required
            label={intl.formatMessage({ id: 'content.place.region.name' })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'content.place.region.name.required',
                }),
              },
            ]}
          />
          <ProFormText
            name="pinyin"
            label={intl.formatMessage({ id: 'content.place.region.pinyin' })}
          />
          <ProFormText
            name="pinyin_abbr"
            label={intl.formatMessage({
              id: 'content.place.region.pinyin-abbr',
            })}
          />
          <ProFormDigit
            name="latitude"
            min={-90}
            max={90}
            fieldProps={{ precision: 6, step: 0.000001 }}
            label={intl.formatMessage({ id: 'content.place.latitude' })}
          />
          <ProFormDigit
            name="longitude"
            min={-180}
            max={180}
            fieldProps={{ precision: 6, step: 0.000001 }}
            label={intl.formatMessage({ id: 'content.place.longitude' })}
          />
          <ProFormText
            name="timezone"
            placeholder="Asia/Shanghai"
            label={intl.formatMessage({ id: 'content.place.timezone' })}
          />
          <ProFormDigit
            name="sort"
            min={0}
            label={intl.formatMessage({ id: 'content.place.region.sort' })}
          />
          <ProFormRadio.Group
            name="status"
            label={intl.formatMessage({ id: 'content.place.region.status' })}
            options={[
              {
                label: intl.formatMessage({
                  id: 'content.place.region.status.enabled',
                }),
                value: 1,
              },
              {
                label: intl.formatMessage({
                  id: 'content.place.region.status.disabled',
                }),
                value: 2,
              },
            ]}
          />
        </ModalForm>
      )}
    </NewContainer>
  );
};

export default RegionList;
