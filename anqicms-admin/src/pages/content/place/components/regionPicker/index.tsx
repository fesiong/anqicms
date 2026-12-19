import { getRegions } from '@/services/place';
import { useIntl } from '@umijs/max';
import {
  Button,
  Checkbox,
  Empty,
  Input,
  message,
  Modal,
  Space,
  Spin,
  Tag,
  Tree,
} from 'antd';
import React, { useEffect, useMemo, useState } from 'react';
import {
  buildRegionIndex,
  cascadeToggleRegion,
  invertRegions,
  selectAllRegions,
  selectRegions,
} from './treeUtils';

export type RegionPickerModalProps = {
  open: boolean;
  value?: number[];
  valueMeta?: Record<number, any>;
  onCancel: () => void;
  onOk: (ids: number[], meta: Record<number, any>) => void;
};

const RegionPickerModal: React.FC<RegionPickerModalProps> = (props) => {
  const intl = useIntl();
  const [keyword, setKeyword] = useState<string>('');
  const [regions, setRegions] = useState<any[]>([]);
  const [loadingTree, setLoadingTree] = useState<boolean>(false);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);

  const selectedIds = useMemo(
    () =>
      selectedKeys
        .map((key) => Number(key))
        .filter((id) => Number.isFinite(id) && id > 0),
    [selectedKeys],
  );

  const index = useMemo(() => buildRegionIndex(regions), [regions]);

  const metaById = useMemo(() => {
    const map: Record<number, any> = {};
    regions.forEach((region) => {
      if (region && region.id) {
        map[Number(region.id)] = region;
      }
    });
    Object.entries(props.valueMeta || {}).forEach(([key, value]) => {
      if (value && (value as any).id && !map[Number(key)]) {
        map[Number(key)] = value;
      }
    });
    return map;
  }, [regions, props.valueMeta]);

  const loadAll = async () => {
    setLoadingTree(true);
    try {
      // all=1：一次取回全部启用区域，前端建完整树，
      // 才能实现「勾选上级自动带上全部子级」与全选/反选。
      const res = await getRegions({ all: 1, status: 1 });
      if (res.code === 0) {
        setRegions(res.data || []);
      } else {
        message.error(res.msg);
        setRegions([]);
      }
    } finally {
      setLoadingTree(false);
    }
  };

  useEffect(() => {
    if (!props.open) return;
    setKeyword('');
    setSelectedKeys((props.value || []).map((id) => String(id)));
    setRegions([]);
    loadAll();
  }, [props.open]);

  const treeData = useMemo(() => {
    const buildNode = (id: number): any => {
      const region = index.byId.get(id);
      const kids = index.childrenOf.get(id) || [];
      const node: any = {
        key: String(id),
        title: (
          <span>
            {region?.name}
            {region?.merger_name && region.merger_name !== region.name ? (
              <span className="text-muted"> ({region.merger_name})</span>
            ) : null}
          </span>
        ),
      };
      if (kids.length) {
        node.children = kids.map((kid) => buildNode(kid));
      }
      return node;
    };
    return index.roots.map((id) => buildNode(id));
  }, [index]);

  const flatList = useMemo(() => {
    const kw = keyword.trim().toLowerCase();
    if (!kw) {
      return [];
    }
    return regions.filter((region) => {
      const name = String(region.name || '').toLowerCase();
      const mergerName = String(region.merger_name || '').toLowerCase();
      const pinyin = String(region.pinyin || '').toLowerCase();
      return (
        name.includes(kw) || mergerName.includes(kw) || pinyin.includes(kw)
      );
    });
  }, [regions, keyword]);

  const showFlat = keyword.trim().length > 0;

  const applySelection = (ids: number[]) => {
    setSelectedKeys(ids.map((id) => String(id)));
  };

  const toggleId = (id: number, checked: boolean) => {
    applySelection(cascadeToggleRegion(index, selectedIds, id, checked));
  };

  const handleCheck = (keys: any) => {
    const list: string[] = Array.isArray(keys)
      ? keys
      : (keys?.checked || []).map((item: any) => String(item));
    // 非严格模式下 antd Tree 已按父子联动计算好选中集合，直接采用。
    setSelectedKeys(list.map((item) => String(item)));
  };

  const visibleIds = useMemo(() => {
    if (showFlat) {
      return flatList.map((region) => Number(region.id));
    }
    return Array.from(index.byId.keys());
  }, [showFlat, flatList, index]);

  const handleSelectAll = () => {
    if (showFlat) {
      applySelection(selectRegions(index, selectedIds, visibleIds));
      return;
    }
    applySelection(selectAllRegions(index));
  };

  const handleInvert = () => {
    applySelection(invertRegions(index, selectedIds, visibleIds));
  };

  const handleClear = () => {
    setSelectedKeys([]);
  };

  const handleOk = () => {
    const ids = selectedIds;
    const subset: Record<number, any> = {};
    ids.forEach((id) => {
      if (metaById[id]) {
        subset[id] = metaById[id];
      }
    });
    props.onOk(ids, subset);
  };

  const selectedCount = selectedKeys.length;

  return (
    <Modal
      open={props.open}
      width={760}
      title={intl.formatMessage({ id: 'content.place.region.select' })}
      onCancel={props.onCancel}
      onOk={handleOk}
      okText={intl.formatMessage({ id: 'content.place.common.confirm' })}
      cancelText={intl.formatMessage({ id: 'content.place.common.cancel' })}
      destroyOnClose
    >
      <div style={{ marginBottom: 12 }}>
        <Input
          allowClear
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder={intl.formatMessage({
            id: 'content.place.region.keyword.placeholder',
          })}
        />
      </div>
      <div
        style={{
          marginBottom: 8,
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'center',
          gap: 8,
          flexWrap: 'wrap',
        }}
      >
        <Space wrap>
          <Button size="small" onClick={handleSelectAll}>
            {intl.formatMessage({ id: 'content.place.region.select-all' })}
          </Button>
          <Button size="small" onClick={handleInvert}>
            {intl.formatMessage({ id: 'content.place.region.invert' })}
          </Button>
          <Button size="small" onClick={handleClear}>
            {intl.formatMessage({ id: 'content.place.region.clear' })}
          </Button>
        </Space>
        <Tag color="blue">
          {intl.formatMessage(
            { id: 'content.place.region.selected' },
            { count: selectedCount },
          )}
        </Tag>
      </div>
      <div style={{ maxHeight: 420, overflow: 'auto', minHeight: 200 }}>
        <Spin spinning={loadingTree}>
          {showFlat ? (
            flatList.length === 0 ? (
              <Empty
                description={intl.formatMessage({
                  id: 'content.place.region.search.empty',
                })}
              />
            ) : (
              <div>
                {flatList.map((region: any) => {
                  const key = String(region.id);
                  return (
                    <div
                      key={key}
                      style={{ padding: '6px 4px', display: 'flex', gap: 8 }}
                    >
                      <Checkbox
                        checked={selectedKeys.includes(key)}
                        onChange={(e) => toggleId(Number(region.id), e.target.checked)}
                      />
                      <span>
                        {region.name}
                        {region.merger_name &&
                        region.merger_name !== region.name ? (
                          <span className="text-muted">
                            {' '}
                            ({region.merger_name})
                          </span>
                        ) : null}
                      </span>
                      <span className="text-muted">
                        L{region.level || 0}
                      </span>
                    </div>
                  );
                })}
              </div>
            )
          ) : treeData.length === 0 && !loadingTree ? (
            <Empty
              description={intl.formatMessage({
                id: 'content.place.region.search.empty',
              })}
            />
          ) : (
            <Tree
              checkable
              treeData={treeData}
              checkedKeys={selectedKeys}
              onCheck={handleCheck}
            />
          )}
        </Spin>
      </div>
    </Modal>
  );
};

export default RegionPickerModal;
