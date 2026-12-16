import { getRegions } from '@/services/place';
import { useIntl } from '@umijs/max';
import { Checkbox, Empty, Input, Modal, Spin, Tag, Tree } from 'antd';
import React, { useEffect, useMemo, useRef, useState } from 'react';

export type RegionPickerModalProps = {
  open: boolean;
  value?: number[];
  valueMeta?: Record<number, any>;
  onCancel: () => void;
  onOk: (ids: number[], meta: Record<number, any>) => void;
};

function updateTreeNode(
  nodes: any[],
  key: string,
  updater: (node: any) => any,
): any[] {
  return nodes.map((node) => {
    if (node.key === key) {
      return updater(node);
    }
    if (node.children && node.children.length) {
      return { ...node, children: updateTreeNode(node.children, key, updater) };
    }
    return node;
  });
}

function toTreeData(list: any[], meta: Record<string, any>) {
  return (list || []).map((region) => {
    meta[String(region.id)] = region;
    return {
      key: String(region.id),
      title: (
        <span>
          {region.name}
          {region.merger_name && region.merger_name !== region.name ? (
            <span className="text-muted"> ({region.merger_name})</span>
          ) : null}
        </span>
      ),
      isLeaf: false,
    };
  });
}

const RegionPickerModal: React.FC<RegionPickerModalProps> = (props) => {
  const intl = useIntl();
  const [keyword, setKeyword] = useState<string>('');
  const [treeData, setTreeData] = useState<any[]>([]);
  const [searchResults, setSearchResults] = useState<any[]>([]);
  const [searching, setSearching] = useState<boolean>(false);
  const [loadingTree, setLoadingTree] = useState<boolean>(false);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [meta, setMeta] = useState<Record<string, any>>({});
  const metaRef = useRef<Record<string, any>>({});
  const seqRef = useRef(0);

  const remember = (list: any[]) => {
    (list || []).forEach((item) => {
      if (item && item.id) {
        metaRef.current[String(item.id)] = item;
      }
    });
    setMeta((prev) => ({ ...prev, ...metaRef.current }));
  };

  useEffect(() => {
    if (!props.open) return;
    const initialMeta: Record<string, any> = {};
    Object.entries(props.valueMeta || {}).forEach(([key, value]) => {
      if (value && (value as any).id) {
        initialMeta[String(key)] = value;
      }
    });
    metaRef.current = initialMeta;
    setMeta(initialMeta);
    setSelectedKeys((props.value || []).map((id) => String(id)));
    setKeyword('');
    setSearchResults([]);
    loadRoots();
  }, [props.open]);

  const loadRoots = async () => {
    setLoadingTree(true);
    try {
      const res = await getRegions({ parent_id: 0, status: 1 });
      const list = res.data || [];
      const localMeta = { ...metaRef.current };
      const nodes = toTreeData(list, localMeta);
      metaRef.current = localMeta;
      setMeta(localMeta);
      setTreeData(nodes);
    } finally {
      setLoadingTree(false);
    }
  };

  useEffect(() => {
    const kw = keyword.trim();
    if (!kw) {
      setSearchResults([]);
      setSearching(false);
      return;
    }
    const seq = ++seqRef.current;
    setSearching(true);
    const timer = setTimeout(async () => {
      try {
        const res = await getRegions({ keyword: kw, status: 1 });
        if (seq !== seqRef.current) return;
        const list = res.data || [];
        remember(list);
        setSearchResults(list);
      } finally {
        if (seq === seqRef.current) {
          setSearching(false);
        }
      }
    }, 250);
    return () => clearTimeout(timer);
  }, [keyword]);

  const loadedKeysRef = useRef<Record<string, boolean>>({});

  useEffect(() => {
    if (!props.open) {
      loadedKeysRef.current = {};
    }
  }, [props.open]);

  const onLoadData = async (treeNode: any) => {
    const key = String(treeNode.key);
    if (loadedKeysRef.current[key]) {
      return;
    }
    const res = await getRegions({ parent_id: Number(key), status: 1 });
    const list = res.data || [];
    loadedKeysRef.current[key] = true;
    remember(list);
    const children = toTreeData(list, metaRef.current);
    if (!list.length) {
      setTreeData((prev) =>
        updateTreeNode(prev, key, (node) => ({ ...node, isLeaf: true })),
      );
      return;
    }
    setTreeData((prev) =>
      updateTreeNode(prev, key, (node) => ({ ...node, children })),
    );
  };

  const toggleId = (id: number, checked: boolean) => {
    const key = String(id);
    setSelectedKeys((prev) => {
      if (checked) {
        return prev.includes(key) ? prev : [...prev, key];
      }
      return prev.filter((item) => item !== key);
    });
  };

  const handleCheck = (keys: any) => {
    const list: string[] = Array.isArray(keys)
      ? keys
      : (keys?.checked || []).map((item: any) => String(item));
    setSelectedKeys(list.map((item) => String(item)));
  };

  const handleOk = () => {
    const ids = selectedKeys
      .map((key) => Number(key))
      .filter((id) => id > 0);
    const subset: Record<number, any> = {};
    ids.forEach((id) => {
      if (meta[id]) {
        subset[id] = meta[id];
      }
    });
    props.onOk(ids, subset);
  };

  const selectedCount = useMemo(() => selectedKeys.length, [selectedKeys]);

  const flatList = searchResults;
  const showFlat = keyword.trim().length > 0;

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
      <div style={{ marginBottom: 8 }}>
        <Tag color="blue">
          {intl.formatMessage(
            { id: 'content.place.region.selected' },
            { count: selectedCount },
          )}
        </Tag>
      </div>
      <div style={{ maxHeight: 420, overflow: 'auto', minHeight: 200 }}>
        {showFlat ? (
          <Spin spinning={searching}>
            {flatList.length === 0 ? (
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
                        onChange={(e) =>
                          toggleId(region.id, e.target.checked)
                        }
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
            )}
          </Spin>
        ) : (
          <Spin spinning={loadingTree}>
            {treeData.length === 0 && !loadingTree ? (
              <Empty
                description={intl.formatMessage({
                  id: 'content.place.region.search.empty',
                })}
              />
            ) : (
              <Tree
                checkable
                checkStrictly
                loadData={onLoadData}
                treeData={treeData}
                checkedKeys={{ checked: selectedKeys, halfChecked: [] }}
                onCheck={handleCheck}
              />
            )}
          </Spin>
        )}
      </div>
    </Modal>
  );
};

export default RegionPickerModal;
