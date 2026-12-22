import {
  getGeoActions,
  setGeoActionStatus,
  type GeoActionFilters,
  type GeoActionItem,
  type GeoActionSourceType,
} from '@/services';
import { formatSiteTime, serializeGeoFilters } from '../utils';
import { useIntl } from '@umijs/max';
import {
  Button,
  Col,
  Input,
  Row,
  Select,
  Space,
  Table,
  Tag,
  message,
} from 'antd';
import React, { useCallback, useEffect, useState } from 'react';
import ActionFormDrawer, {
  type GeoActionPreset,
} from './ActionFormDrawer';

const ActionLedgerTab: React.FC<{
  externalPreset?: GeoActionPreset | null;
  onConsumePreset?: () => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoActionItem[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [current, setCurrent] = useState<number>(1);
  const [pageSize, setPageSize] = useState<number>(20);
  const [filters, setFilters] = useState<Record<string, any>>({});
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [drawerOpen, setDrawerOpen] = useState<boolean>(false);
  const [editing, setEditing] = useState<GeoActionItem | null>(null);
  const [preset, setPreset] = useState<GeoActionPreset | null>(null);

  const fetchList = useCallback(async () => {
    setLoading(true);
    try {
      const params: GeoActionFilters = {
        current,
        pageSize,
        ...serializeGeoFilters(filters),
      };
      const res = await getGeoActions(params);
      setRows(res.data || []);
      setTotal(res.total || 0);
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.common.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [current, pageSize, filters]);

  useEffect(() => {
    fetchList();
  }, [fetchList]);

  // 外部入口（审计 / 问题 / 样本 / 信源）带入预填后打开抽屉。
  useEffect(() => {
    if (props.externalPreset) {
      setEditing(null);
      setPreset(props.externalPreset);
      setDrawerOpen(true);
      props.onConsumePreset?.();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.externalPreset]);

  const patchFilter = (key: string, value: any) => {
    setCurrent(1);
    setFilters((prev) => ({ ...prev, [key]: value }));
  };

  const onStatus = async (record: GeoActionItem, status: number) => {
    const res = await setGeoActionStatus({ id: record.id, status });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    fetchList();
  };

  const onBatchStatus = async (status: number) => {
    if (selectedIds.length === 0) return;
    const res = await setGeoActionStatus({ ids: selectedIds, status });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    setSelectedIds([]);
    fetchList();
  };

  const statusMeta = (status: number) => {
    const map: Record<number, { label: string; color: string }> = {
      0: { label: t('plugin.geo.action.status.0'), color: 'default' },
      1: { label: t('plugin.geo.action.status.1'), color: 'blue' },
      2: { label: t('plugin.geo.action.status.2'), color: 'green' },
      3: { label: t('plugin.geo.action.status.3'), color: 'orange' },
    };
    return map[status] || map[0];
  };

  const sourceLabel = (type: string) =>
    t(`plugin.geo.action.source.${type || 'manual'}`);

  const sourceRef = (row: GeoActionItem): string => {
    if (row.audit_id) return `#${row.audit_id}${row.check_id ? ` / ${row.check_id}` : ''}`;
    if (row.question_id) return `#${row.question_id}`;
    if (row.sample_id) return `#${row.sample_id}`;
    if (row.source_id) return `#${row.source_id}`;
    return '-';
  };

  const columns = [
    {
      title: t('plugin.geo.action.title'),
      dataIndex: 'title',
      ellipsis: true,
      render: (v: string) => v || '-',
    },
    {
      title: t('plugin.geo.action.source_type'),
      dataIndex: 'source_type',
      width: 120,
      render: (v: string) => sourceLabel(v),
    },
    {
      title: t('plugin.geo.action.sourceRef'),
      width: 130,
      render: (_: any, row: GeoActionItem) => sourceRef(row),
    },
    {
      title: t('plugin.geo.common.priority'),
      dataIndex: 'priority',
      width: 90,
      render: (v: number) =>
        v === 3
          ? t('plugin.geo.question.priority.high')
          : v === 1
            ? t('plugin.geo.question.priority.low')
            : t('plugin.geo.question.priority.normal'),
    },
    {
      title: t('plugin.geo.action.status'),
      dataIndex: 'status',
      width: 100,
      render: (v: number) => {
        const meta = statusMeta(v);
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: t('plugin.geo.common.due_at'),
      dataIndex: 'due_at',
      width: 150,
      render: (v: number) => formatSiteTime(v),
    },
    {
      title: t('plugin.geo.action.done_at'),
      dataIndex: 'done_at',
      width: 150,
      render: (v: number) => formatSiteTime(v),
    },
    {
      title: t('plugin.geo.common.operation'),
      width: 220,
      render: (_: any, row: GeoActionItem) => {
        const buttons: React.ReactNode[] = [];
        if (row.status === 0) {
          buttons.push(
            <Button
              key="start"
              size="small"
              type="link"
              onClick={() => onStatus(row, 1)}
            >
              {t('plugin.geo.action.start')}
            </Button>,
          );
          buttons.push(
            <Button
              key="cancel"
              size="small"
              type="link"
              danger
              onClick={() => onStatus(row, 3)}
            >
              {t('plugin.geo.action.cancel')}
            </Button>,
          );
        } else if (row.status === 1) {
          buttons.push(
            <Button
              key="done"
              size="small"
              type="link"
              onClick={() => onStatus(row, 2)}
            >
              {t('plugin.geo.action.done')}
            </Button>,
          );
          buttons.push(
            <Button
              key="cancel"
              size="small"
              type="link"
              danger
              onClick={() => onStatus(row, 3)}
            >
              {t('plugin.geo.action.cancel')}
            </Button>,
          );
        } else {
          buttons.push(
            <Button
              key="reopen"
              size="small"
              type="link"
              onClick={() => onStatus(row, 0)}
            >
              {t('plugin.geo.action.reopen')}
            </Button>,
          );
        }
        buttons.push(
          <Button
            key="edit"
            size="small"
            type="link"
            onClick={() => {
              setEditing(row);
              setPreset(null);
              setDrawerOpen(true);
            }}
          >
            {t('plugin.geo.common.edit')}
          </Button>,
        );
        return <Space size={4}>{buttons}</Space>;
      },
    },
  ];

  return (
    <div className="mt-normal mb-normal">
      <Row gutter={[12, 12]} style={{ marginBottom: 16 }}>
        <Col>
          <Input.Search
            allowClear
            placeholder={t('plugin.geo.action.keyword')}
            onSearch={(v) => patchFilter('keyword', v)}
            style={{ width: 200 }}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.action.status')}
            style={{ width: 120 }}
            options={[0, 1, 2, 3].map((v) => ({
              label: statusMeta(v).label,
              value: v,
            }))}
            onChange={(v) => patchFilter('status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.common.priority')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.question.priority.low'), value: 1 },
              { label: t('plugin.geo.question.priority.normal'), value: 2 },
              { label: t('plugin.geo.question.priority.high'), value: 3 },
            ]}
            onChange={(v) => patchFilter('priority', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.action.source_type')}
            style={{ width: 130 }}
            options={
              (['audit', 'question', 'sample', 'source', 'manual'] as GeoActionSourceType[]).map(
                (v) => ({ label: sourceLabel(v), value: v }),
              )
            }
            onChange={(v) => patchFilter('source_type', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.action.due')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.action.dueOnly'), value: 1 },
            ]}
            onChange={(v) => patchFilter('due', v)}
          />
        </Col>
      </Row>

      <Space style={{ marginBottom: 16 }} wrap>
        <Button
          type="primary"
          onClick={() => {
            setEditing(null);
            setPreset({ source_type: 'manual' });
            setDrawerOpen(true);
          }}
        >
          {t('plugin.geo.action.add')}
        </Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(1)}
        >
          {t('plugin.geo.action.batchStart')}
        </Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(2)}
        >
          {t('plugin.geo.action.batchDone')}
        </Button>
        <Button
          disabled={selectedIds.length === 0}
          danger
          onClick={() => onBatchStatus(3)}
        >
          {t('plugin.geo.action.batchCancel')}
        </Button>
      </Space>

      <Table
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={rows}
        columns={columns as any}
        rowSelection={{
          selectedRowKeys: selectedIds,
          onChange: (keys) => setSelectedIds(keys as number[]),
        }}
        pagination={{
          current,
          pageSize,
          total,
          showSizeChanger: true,
          onChange: (page, size) => {
            setCurrent(page);
            setPageSize(size);
          },
        }}
      />

      <ActionFormDrawer
        open={drawerOpen}
        record={editing}
        preset={preset}
        onClose={() => setDrawerOpen(false)}
        onSaved={fetchList}
      />
    </div>
  );
};

export default ActionLedgerTab;
