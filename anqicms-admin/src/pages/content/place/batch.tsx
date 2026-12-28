import NewContainer from '@/components/NewContainer';
import RegionPickerModal from './components/regionPicker';
import {
  batchDeletePlaces,
  batchGeneratePlaces,
  getBatchGenerateStatus,
  getGeoBusinessList,
  getPlaceSetting,
} from '@/services/place';
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Input,
  message,
  Modal,
  Progress,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
} from 'antd';
import { useIntl } from '@umijs/max';
import React, { useEffect, useRef, useState } from 'react';
import {
  buildBatchDeletePayload,
  buildBatchGeneratePayload,
  countFrozenItems,
  formatBatchBizLabel,
  isAsyncBatchResult,
  isBatchTaskTerminal,
} from './utils';

const BatchPlace: React.FC = () => {
  const intl = useIntl();
  const [newKey, setNewKey] = useState<string>('');
  const [activeTab, setActiveTab] = useState<string>('generate');
  const [allBusinesses, setAllBusinesses] = useState<any[]>([]);
  const [enabledBusinesses, setEnabledBusinesses] = useState<any[]>([]);
  const [placeSetting, setPlaceSetting] = useState<any>({});

  // generate state
  const [genRegionIds, setGenRegionIds] = useState<number[]>([]);
  const [genRegionMeta, setGenRegionMeta] = useState<Record<number, any>>({});
  const [genBizIds, setGenBizIds] = useState<number[]>([]);
  const [genTheme, setGenTheme] = useState<string>('');
  const [genPublish, setGenPublish] = useState<boolean>(false);
  const [genPickerOpen, setGenPickerOpen] = useState<boolean>(false);
  const [preview, setPreview] = useState<any>(null);
  const [previewLoading, setPreviewLoading] = useState<boolean>(false);
  const [executing, setExecuting] = useState<boolean>(false);
  const [taskProgress, setTaskProgress] = useState<any>(null);
  const [genResult, setGenResult] = useState<any>(null);

  // delete state
  const [delRegionIds, setDelRegionIds] = useState<number[]>([]);
  const [delRegionMeta, setDelRegionMeta] = useState<Record<number, any>>({});
  const [delBizIds, setDelBizIds] = useState<number[]>([]);
  const [delPickerOpen, setDelPickerOpen] = useState<boolean>(false);
  const [delPreview, setDelPreview] = useState<any>(null);
  const [delPreviewLoading, setDelPreviewLoading] = useState<boolean>(false);
  const [deleting, setDeleting] = useState<boolean>(false);
  const [delResult, setDelResult] = useState<any>(null);

  const pollTimerRef = useRef<any>(null);

  useEffect(() => {
    loadOptions();
    return () => {
      if (pollTimerRef.current) {
        clearTimeout(pollTimerRef.current);
      }
    };
  }, []);

  const loadOptions = async () => {
    const [bizRes, settingRes] = await Promise.all([
      getGeoBusinessList({ status: -1 }),
      getPlaceSetting({}),
    ]);
    if (bizRes.code === 0) {
      const list = bizRes.data || [];
      setAllBusinesses(list);
      setEnabledBusinesses(list.filter((item: any) => Number(item.status) === 1));
    }
    if (settingRes.code === 0 && settingRes.data) {
      setPlaceSetting(settingRes.data);
      const theme = settingRes.data.batch_theme || '';
      setGenTheme((prev) => (prev ? prev : theme));
    }
  };

  const toggleId = (list: number[], id: number, checked: boolean) => {
    if (checked) {
      return list.includes(id) ? list : [...list, id];
    }
    return list.filter((item) => item !== id);
  };

  const regionsSelectedText = (meta: Record<number, any>, ids: number[]) => {
    if (!ids.length) {
      return null;
    }
    return ids.map((id) => {
      const region = meta[id];
      return {
        id,
        label: region?.name || `#${id}`,
      };
    });
  };

  const stopPolling = () => {
    if (pollTimerRef.current) {
      clearTimeout(pollTimerRef.current);
      pollTimerRef.current = null;
    }
  };

  const startPolling = (taskId: string) => {
    stopPolling();
    const tick = async () => {
      try {
        const res = await getBatchGenerateStatus({ task_id: taskId });
        if (res.code !== 0 || !res.data) {
          setExecuting(false);
          message.error(res.msg || intl.formatMessage({ id: 'content.place.batch.task.failed' }, { error: res.msg || '' }));
          return;
        }
        const data = res.data;
        setTaskProgress(data);
        if (isBatchTaskTerminal(data.status)) {
          setExecuting(false);
          stopPolling();
          if (data.status === 'done') {
            message.success(
              intl.formatMessage(
                { id: 'content.place.batch.task.done' },
                {
                  created: data.created || 0,
                  skipped: data.skipped || 0,
                  failed: data.failed || 0,
                },
              ),
            );
          } else {
            message.error(
              intl.formatMessage(
                { id: 'content.place.batch.task.failed' },
                { error: data.error || '' },
              ),
            );
          }
          return;
        }
        pollTimerRef.current = setTimeout(tick, 1500);
      } catch (error: any) {
        setExecuting(false);
        message.error(error?.msg || intl.formatMessage({ id: 'content.place.batch.task.failed' }, { error: error?.message || '' }));
      }
    };
    tick();
  };

  const handlePreviewGenerate = async () => {
    if (!genRegionIds.length) {
      message.warning(
        intl.formatMessage({ id: 'content.place.region.required' }),
      );
      return;
    }
    setPreviewLoading(true);
    try {
      const res = await batchGeneratePlaces(
        buildBatchGeneratePayload({
          regions: genRegionIds,
          bizIds: genBizIds,
          theme: genTheme,
          publish: genPublish,
          dryRun: true,
        }),
      );
      if (res.code === 0) {
        setPreview(res.data || null);
        setGenResult(null);
        setTaskProgress(null);
      } else {
        message.error(res.msg);
      }
    } finally {
      setPreviewLoading(false);
    }
  };

  const runExecuteGenerate = async () => {
    setExecuting(true);
    setGenResult(null);
    setTaskProgress(null);
    try {
      const res = await batchGeneratePlaces(
        buildBatchGeneratePayload({
          regions: genRegionIds,
          bizIds: genBizIds,
          theme: genTheme,
          publish: genPublish,
          dryRun: false,
        }),
      );
      if (res.code !== 0) {
        message.error(res.msg);
        setExecuting(false);
        return;
      }
      const data = res.data || {};
      setGenResult(data);
      if (isAsyncBatchResult(data) && data.task_id) {
        message.info(
          intl.formatMessage(
            { id: 'content.place.batch.task.async' },
            { taskId: data.task_id },
          ),
        );
        startPolling(data.task_id);
        return;
      }
      setExecuting(false);
      message.success(
        intl.formatMessage(
          { id: 'content.place.batch.execute.success' },
          {
            created: data.created || 0,
            skipped: data.skipped || 0,
            failed: (data.failed || []).length,
          },
        ),
      );
    } catch (error: any) {
      setExecuting(false);
      message.error(error?.msg || error?.message || 'error');
    }
  };

  const handleExecuteGenerate = () => {
    const count = preview?.will_create || 0;
    Modal.confirm({
      title: intl.formatMessage(
        { id: 'content.place.batch.execute.confirm' },
        { count },
      ),
      okText: intl.formatMessage({ id: 'content.place.common.confirm' }),
      cancelText: intl.formatMessage({ id: 'content.place.common.cancel' }),
      onOk: runExecuteGenerate,
    });
  };

  const handlePreviewDelete = async () => {
    if (!delRegionIds.length && !delBizIds.length) {
      message.warning(
        intl.formatMessage({
          id: 'content.place.batch.delete.need-selection',
        }),
      );
      return;
    }
    setDelPreviewLoading(true);
    try {
      const res = await batchDeletePlaces(
        buildBatchDeletePayload({
          regions: delRegionIds,
          bizIds: delBizIds,
          confirm: false,
        }),
      );
      if (res.code === 0) {
        setDelPreview(res.data || null);
        setDelResult(null);
      } else {
        message.error(res.msg);
      }
    } finally {
      setDelPreviewLoading(false);
    }
  };

  const runExecuteDelete = async () => {
    setDeleting(true);
    setDelResult(null);
    try {
      const res = await batchDeletePlaces(
        buildBatchDeletePayload({
          regions: delRegionIds,
          bizIds: delBizIds,
          confirm: true,
        }),
      );
      if (res.code !== 0) {
        message.error(res.msg);
        return;
      }
      const data = res.data || {};
      setDelResult(data);
      message.success(
        intl.formatMessage(
          { id: 'content.place.batch.delete.success' },
          {
            deleted: data.deleted || 0,
            failed: (data.failed || []).length,
          },
        ),
      );
      setDelPreview(null);
    } finally {
      setDeleting(false);
    }
  };

  const handleConfirmDelete = () => {
    const items = delPreview?.items || [];
    const count = items.length || delPreview?.will_create || 0;
    const frozen = countFrozenItems(items);
    const openFinalConfirm = () => {
      Modal.confirm({
        title: intl.formatMessage(
          { id: 'content.place.batch.delete.confirm' },
          { count },
        ),
        okText: intl.formatMessage({ id: 'content.place.common.confirm' }),
        cancelText: intl.formatMessage({ id: 'content.place.common.cancel' }),
        onOk: runExecuteDelete,
      });
    };
    if (frozen > 0) {
      Modal.confirm({
        title: intl.formatMessage(
          { id: 'content.place.batch.delete.frozen-confirm' },
          { count: frozen },
        ),
        okText: intl.formatMessage({ id: 'content.place.common.confirm' }),
        cancelText: intl.formatMessage({ id: 'content.place.common.cancel' }),
        onOk: openFinalConfirm,
      });
      return;
    }
    openFinalConfirm();
  };

  const batchItemColumns: any[] = [
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.region' }),
      dataIndex: 'region_name',
      render: (_: any, record: any) =>
        record.region_name || `#${record.region_id}`,
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.business' }),
      dataIndex: 'biz_name',
      render: (_: any, record: any) => formatBatchBizLabel(record),
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.token' }),
      dataIndex: 'url_token',
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.host' }),
      dataIndex: 'host',
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.level' }),
      dataIndex: 'level',
      render: (_: any, record: any) =>
        intl.formatMessage({
          id: `content.place.level.${Number(record.level || 0) <= 2 ? Number(record.level || 0) : 2}`,
        }),
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.parent' }),
      dataIndex: 'parent_hint',
    },
  ];

  const failColumns: any[] = [
    {
      title: intl.formatMessage({ id: 'content.place.batch.failed.region' }),
      dataIndex: 'region_id',
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.failed.biz' }),
      dataIndex: 'biz_id',
      render: (_: any, record: any) => (record.biz_id ? record.biz_id : '-'),
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.failed.error' }),
      dataIndex: 'error',
    },
  ];

  const deleteItemColumns: any[] = [
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.region' }),
      dataIndex: 'region_name',
      render: (_: any, record: any) =>
        record.region_name || `#${record.region_id}`,
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.business' }),
      dataIndex: 'biz_name',
      render: (_: any, record: any) => formatBatchBizLabel(record),
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.token' }),
      dataIndex: 'url_token',
    },
    {
      title: intl.formatMessage({ id: 'content.place.batch.item.place-id' }),
      dataIndex: 'place_id',
    },
    {
      title: intl.formatMessage({
        id: 'content.place.publish-status',
      }),
      dataIndex: 'published',
      render: (_: any, record: any) =>
        record.published ? (
          <Tag color="green">
            {intl.formatMessage({ id: 'content.place.publish-status.1' })}
          </Tag>
        ) : (
          <Tag>
            {intl.formatMessage({ id: 'content.place.publish-status.0' })}
          </Tag>
        ),
    },
    {
      title: intl.formatMessage({ id: 'content.place.frozen' }),
      dataIndex: 'frozen',
      render: (_: any, record: any) =>
        record.frozen ? (
          <Tag color="orange">
            {intl.formatMessage({ id: 'content.place.frozen' })}
          </Tag>
        ) : (
          '-'
        ),
    },
  ];

  const renderRegionTags = (
    meta: Record<number, any>,
    ids: number[],
    onRemove: (id: number) => void,
  ) => {
    const list = regionsSelectedText(meta, ids);
    if (!list) {
      return (
        <span className="text-muted">
          {intl.formatMessage({
            id: 'content.place.batch.selected-regions-empty',
          })}
        </span>
      );
    }
    return (
      <Space wrap>
        {list.map((item: any) => (
          <Tag key={item.id} closable onClose={() => onRemove(item.id)}>
            {item.label}
          </Tag>
        ))}
      </Space>
    );
  };

  const generateTab = (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Card title={intl.formatMessage({ id: 'content.place.batch.step.regions' })}>
        <Space direction="vertical" style={{ width: '100%' }}>
          <Space wrap>
            {renderRegionTags(genRegionMeta, genRegionIds, (id) => {
              setGenRegionIds((prev) => prev.filter((item) => item !== id));
            })}
          </Space>
          <Button onClick={() => setGenPickerOpen(true)}>
            {intl.formatMessage({ id: 'content.place.batch.choose-regions' })}
          </Button>
        </Space>
      </Card>
      <Card
        title={intl.formatMessage({ id: 'content.place.batch.step.business' })}
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          <span className="text-muted">
            {intl.formatMessage({
              id: 'content.place.batch.business.optional',
            })}
          </span>
          {enabledBusinesses.length === 0 ? (
            <Alert
              type="info"
              message={intl.formatMessage({ id: 'content.place.business.empty' })}
            />
          ) : (
            <Space wrap>
              {enabledBusinesses.map((biz: any) => (
                <Checkbox
                  key={biz.id}
                  checked={genBizIds.includes(biz.id)}
                  onChange={(e) =>
                    setGenBizIds((prev) =>
                      toggleId(prev, biz.id, e.target.checked),
                    )
                  }
                >
                  {biz.name} ({biz.pinyin_code})
                </Checkbox>
              ))}
            </Space>
          )}
        </Space>
      </Card>
      <Card
        title={intl.formatMessage({ id: 'content.place.batch.step.preview' })}
      >
        <Space direction="vertical" style={{ width: '100%' }} size="middle">
          <Space wrap>
            <span>
              {intl.formatMessage({ id: 'content.place.batch.theme' })}
            </span>
            <Input
              style={{ width: 260 }}
              value={genTheme}
              onChange={(e) => setGenTheme(e.target.value)}
              placeholder={intl.formatMessage({
                id: 'content.place.batch.theme.placeholder',
              })}
            />
            <span className="text-muted">
              {intl.formatMessage({ id: 'content.place.batch.theme.extra' })}
            </span>
          </Space>
          <Space>
            <Switch checked={genPublish} onChange={setGenPublish} />
            <span>
              {intl.formatMessage({ id: 'content.place.batch.publish' })}
            </span>
          </Space>
          <Space>
            <Button
              type="primary"
              loading={previewLoading}
              onClick={handlePreviewGenerate}
            >
              {intl.formatMessage({ id: 'content.place.batch.preview' })}
            </Button>
            <Button
              type="primary"
              danger
              disabled={!preview || !preview.will_create || executing}
              loading={executing}
              onClick={handleExecuteGenerate}
            >
              {intl.formatMessage({ id: 'content.place.batch.execute' })}
            </Button>
          </Space>
          {preview && (
            <Card
              size="small"
              title={intl.formatMessage({
                id: 'content.place.batch.preview.title',
              })}
            >
              <Space direction="vertical" style={{ width: '100%' }}>
                <Space wrap>
                  <Tag color="blue">
                    {intl.formatMessage(
                      { id: 'content.place.batch.will-create' },
                      { count: preview.will_create || 0 },
                    )}
                  </Tag>
                  <Tag>
                    {intl.formatMessage(
                      { id: 'content.place.batch.skipped' },
                      { count: preview.skipped || 0 },
                    )}
                  </Tag>
                </Space>
                {preview.warnings && preview.warnings.length > 0 && (
                  <Alert
                    type="warning"
                    message={intl.formatMessage({
                      id: 'content.place.batch.warnings',
                    })}
                    description={
                      <ul style={{ marginBottom: 0 }}>
                        {preview.warnings.map(
                          (warning: string, index: number) => (
                            <li key={index}>{warning}</li>
                          ),
                        )}
                      </ul>
                    }
                  />
                )}
                {!preview.items || preview.items.length === 0 ? (
                  <Alert
                    type="info"
                    message={intl.formatMessage({
                      id: 'content.place.batch.preview.empty',
                    })}
                  />
                ) : (
                  <Table
                    size="small"
                    rowKey={(record: any) =>
                      `${record.region_id}-${record.biz_id}`
                    }
                    columns={batchItemColumns}
                    dataSource={preview.items}
                    pagination={{
                      pageSize: 10,
                      showSizeChanger: true,
                    }}
                  />
                )}
              </Space>
            </Card>
          )}
          {taskProgress && (
            <Card size="small">
              <Space direction="vertical" style={{ width: '100%' }}>
                <Progress
                  percent={
                    taskProgress.total > 0
                      ? Math.min(
                          100,
                          Math.round(
                            ((taskProgress.done || 0) / taskProgress.total) *
                              100,
                          ),
                        )
                      : 0
                  }
                  status={
                    taskProgress.status === 'failed' ? 'exception' : 'active'
                  }
                />
                <Space wrap>
                  <span>
                    {intl.formatMessage(
                      { id: 'content.place.batch.task.running' },
                      {
                        done: taskProgress.done || 0,
                        total: taskProgress.total || 0,
                      },
                    )}
                  </span>
                  <Tag>
                    {intl.formatMessage(
                      { id: 'content.place.batch.task.created' },
                      { count: taskProgress.created || 0 },
                    )}
                  </Tag>
                  <Tag>
                    {intl.formatMessage(
                      { id: 'content.place.batch.skipped' },
                      { count: taskProgress.skipped || 0 },
                    )}
                  </Tag>
                  <Tag color={taskProgress.failed ? 'red' : 'default'}>
                    {intl.formatMessage(
                      { id: 'content.place.batch.task.failed-count' },
                      { count: taskProgress.failed || 0 },
                    )}
                  </Tag>
                </Space>
                {taskProgress.current && (
                  <span className="text-muted">
                    {intl.formatMessage(
                      { id: 'content.place.batch.task.current' },
                      { current: taskProgress.current },
                    )}
                  </span>
                )}
              </Space>
            </Card>
          )}
          {genResult && (
            <Card size="small">
              <Space direction="vertical" style={{ width: '100%' }}>
                <Alert
                  type={(genResult.failed || []).length ? 'warning' : 'success'}
                  message={intl.formatMessage(
                    { id: 'content.place.batch.execute.success' },
                    {
                      created: genResult.created || 0,
                      skipped: genResult.skipped || 0,
                      failed: (genResult.failed || []).length,
                    },
                  )}
                />
                {genResult.failed && genResult.failed.length > 0 && (
                  <Table
                    size="small"
                    rowKey={(record: any) =>
                      `${record.region_id}-${record.biz_id}`
                    }
                    columns={failColumns}
                    dataSource={genResult.failed}
                    pagination={false}
                  />
                )}
              </Space>
            </Card>
          )}
        </Space>
      </Card>
      <RegionPickerModal
        open={genPickerOpen}
        value={genRegionIds}
        valueMeta={genRegionMeta}
        onCancel={() => setGenPickerOpen(false)}
        onOk={(ids, meta) => {
          setGenRegionIds(ids);
          setGenRegionMeta(meta);
          setGenPickerOpen(false);
        }}
      />
    </Space>
  );

  const deleteTab = (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Card title={intl.formatMessage({ id: 'content.place.batch.step.regions' })}>
        <Space direction="vertical" style={{ width: '100%' }}>
          <Space wrap>
            {renderRegionTags(delRegionMeta, delRegionIds, (id) => {
              setDelRegionIds((prev) => prev.filter((item) => item !== id));
            })}
          </Space>
          <Button onClick={() => setDelPickerOpen(true)}>
            {intl.formatMessage({ id: 'content.place.batch.choose-regions' })}
          </Button>
        </Space>
      </Card>
      <Card
        title={intl.formatMessage({ id: 'content.place.batch.step.business' })}
      >
        {allBusinesses.length === 0 ? (
          <Alert
            type="info"
            message={intl.formatMessage({ id: 'content.place.business.empty' })}
          />
        ) : (
          <Space wrap>
            {allBusinesses.map((biz: any) => (
              <Checkbox
                key={biz.id}
                checked={delBizIds.includes(biz.id)}
                onChange={(e) =>
                  setDelBizIds((prev) =>
                    toggleId(prev, biz.id, e.target.checked),
                  )
                }
              >
                {biz.name} ({biz.pinyin_code})
              </Checkbox>
            ))}
          </Space>
        )}
      </Card>
      <Card title={intl.formatMessage({ id: 'content.place.batch.delete.title' })}>
        <Space direction="vertical" style={{ width: '100%' }} size="middle">
          <Space>
            <Button
              type="primary"
              loading={delPreviewLoading}
              onClick={handlePreviewDelete}
            >
              {intl.formatMessage({
                id: 'content.place.batch.delete.preview',
              })}
            </Button>
            <Button
              type="primary"
              danger
              disabled={
                !delPreview ||
                !(delPreview.items || []).length ||
                deleting
              }
              loading={deleting}
              onClick={handleConfirmDelete}
            >
              {intl.formatMessage({ id: 'content.place.batch.delete.button' })}
            </Button>
          </Space>
          {delPreview && (
            <Card
              size="small"
              title={intl.formatMessage({
                id: 'content.place.batch.delete.preview.title',
              })}
            >
              <Space direction="vertical" style={{ width: '100%' }}>
                <Space wrap>
                  <Tag color="red">
                    {intl.formatMessage(
                      { id: 'content.place.batch.delete.will-delete' },
                      {
                        count:
                          (delPreview.items || []).length ||
                          delPreview.will_create ||
                          0,
                      },
                    )}
                  </Tag>
                  {countFrozenItems(delPreview.items) > 0 && (
                    <Tag color="orange">
                      {intl.formatMessage(
                        { id: 'content.place.batch.delete.frozen-count' },
                        { count: countFrozenItems(delPreview.items) },
                      )}
                    </Tag>
                  )}
                </Space>
                <Table
                  size="small"
                  rowKey={(record: any) =>
                    `${record.place_id}-${record.region_id}-${record.biz_id}`
                  }
                  columns={deleteItemColumns}
                  dataSource={delPreview.items || []}
                  pagination={{ pageSize: 10, showSizeChanger: true }}
                />
              </Space>
            </Card>
          )}
          {delResult && (
            <Card size="small">
              <Space direction="vertical" style={{ width: '100%' }}>
                <Alert
                  type={
                    (delResult.failed || []).length ? 'warning' : 'success'
                  }
                  message={intl.formatMessage(
                    { id: 'content.place.batch.delete.success' },
                    {
                      deleted: delResult.deleted || 0,
                      failed: (delResult.failed || []).length,
                    },
                  )}
                />
                {delResult.failed && delResult.failed.length > 0 && (
                  <Table
                    size="small"
                    rowKey={(record: any) =>
                      `${record.region_id}-${record.biz_id}`
                    }
                    columns={failColumns}
                    dataSource={delResult.failed}
                    pagination={false}
                  />
                )}
              </Space>
            </Card>
          )}
        </Space>
      </Card>
      <RegionPickerModal
        open={delPickerOpen}
        value={delRegionIds}
        valueMeta={delRegionMeta}
        onCancel={() => setDelPickerOpen(false)}
        onOk={(ids, meta) => {
          setDelRegionIds(ids);
          setDelRegionMeta(meta);
          setDelPickerOpen(false);
        }}
      />
    </Space>
  );

  return (
    <NewContainer onTabChange={(key) => setNewKey(key)}>
      <Card key={newKey}>
        <Tabs
          activeKey={activeTab}
          onChange={setActiveTab}
          tabBarStyle={{ marginBottom: 24 }}
          items={[
            {
              key: 'generate',
              label: intl.formatMessage({ id: 'content.place.batch.tab.generate' }),
              children: generateTab,
            },
            {
              key: 'delete',
              label: intl.formatMessage({ id: 'content.place.batch.tab.delete' }),
              children: deleteTab,
            },
          ]}
        />
        {placeSetting?.open === false && (
          <div style={{ marginTop: 12 }}>
            <Alert
              type="info"
              message={intl.formatMessage({ id: 'content.place.not-open' })}
            />
          </div>
        )}
      </Card>
    </NewContainer>
  );
};

export default BatchPlace;
