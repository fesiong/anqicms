import {
  exportGeoSources,
  getGeoSources,
  importGeoSources,
  setGeoSourceStatus,
  verifyGeoSource,
  type GeoSourceRow,
} from '@/services';
import {
  GEO_SOURCE_TYPES,
  formatGeoCount,
  formatGeoTimestamp,
  isSafeHttpUrl,
  serializeGeoFilters,
} from '../utils';
import { useIntl } from '@umijs/max';
import {
  Button,
  Col,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Table,
  Tag,
  message,
} from 'antd';
import React, { useCallback, useEffect, useState } from 'react';
import GeoImportModal from './GeoImportModal';
import SourceFormDrawer from './SourceFormDrawer';
import type { GeoActionPreset } from './ActionFormDrawer';

const SourceLedgerTab: React.FC<{
  onNewAction?: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoSourceRow[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [current, setCurrent] = useState<number>(1);
  const [pageSize, setPageSize] = useState<number>(20);
  const [filters, setFilters] = useState<Record<string, any>>({});
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [drawerOpen, setDrawerOpen] = useState<boolean>(false);
  const [editing, setEditing] = useState<GeoSourceRow | null>(null);
  const [importOpen, setImportOpen] = useState<boolean>(false);

  const fetchList = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getGeoSources({
        current,
        pageSize,
        ...serializeGeoFilters(filters),
      });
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

  const patchFilter = (key: string, value: any) => {
    setCurrent(1);
    setFilters((prev) => ({ ...prev, [key]: value }));
  };

  const onBatchStatus = async (status: number) => {
    if (selectedIds.length === 0) return;
    const res = await setGeoSourceStatus({ ids: selectedIds, status });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    setSelectedIds([]);
    fetchList();
  };

  const onVerify = async (row: GeoSourceRow) => {
    const res = await verifyGeoSource({ id: row.id });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    fetchList();
  };

  const onExport = async () => {
    try {
      const res = await exportGeoSources(serializeGeoFilters(filters));
      const blob: Blob = res.data;
      const disposition: string = res.headers?.['content-disposition'] || '';
      const match = /filename="?([^"]+)"?/.exec(disposition);
      const filename = match?.[1] || 'geo-sources.csv';
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      if (res.headers?.['x-geo-truncated'] === '1') {
        message.warning(t('plugin.geo.common.exportTruncated'));
      }
    } catch {
      message.error(t('plugin.geo.common.exportFailed'));
    }
  };

  const renderUrl = (url: string) => {
    if (!isSafeHttpUrl(url)) return url || '-';
    return (
      <a href={url} target="_blank" rel="noopener noreferrer">
        {url}
      </a>
    );
  };

  const columns = [
    {
      title: t('plugin.geo.source.title_col'),
      dataIndex: 'title',
      ellipsis: true,
      render: (v: string) => v || '-',
    },
    {
      title: t('plugin.geo.source.url'),
      dataIndex: 'url',
      ellipsis: true,
      render: (v: string) => renderUrl(v),
    },
    {
      title: t('plugin.geo.source.source_type'),
      dataIndex: 'source_type',
      width: 110,
      render: (v: string) => t(`plugin.geo.source.type.${v}`),
    },
    {
      title: t('plugin.geo.source.publisher'),
      dataIndex: 'publisher',
      width: 130,
      render: (v: string) => v || '-',
    },
    {
      title: t('plugin.geo.source.publish_status'),
      dataIndex: 'publish_status',
      width: 110,
      render: (v: number) => t(`plugin.geo.source.publish.${v}`),
    },
    {
      title: t('plugin.geo.source.linked_question_count'),
      dataIndex: 'linked_question_count',
      width: 100,
      render: (v: number) => formatGeoCount(v),
    },
    {
      title: t('plugin.geo.source.cited_sample_count'),
      dataIndex: 'cited_sample_count',
      width: 100,
      render: (v: number) => formatGeoCount(v),
    },
    {
      title: t('plugin.geo.source.last_cited_at'),
      dataIndex: 'last_cited_at',
      width: 150,
      render: (v: number) => formatGeoTimestamp(v),
    },
    {
      title: t('plugin.geo.source.next_review_at'),
      dataIndex: 'next_review_at',
      width: 150,
      render: (v: number) => formatGeoTimestamp(v),
    },
    {
      title: t('plugin.geo.common.operation'),
      width: 280,
      render: (_: any, row: GeoSourceRow) => (
        <Space size={4} wrap>
          <Button
            size="small"
            type="link"
            onClick={() => {
              setEditing(row);
              setDrawerOpen(true);
            }}
          >
            {t('plugin.geo.common.edit')}
          </Button>
          <Button size="small" type="link" onClick={() => onVerify(row)}>
            {t('plugin.geo.source.verify')}
          </Button>
          <Button
            size="small"
            type="link"
            danger={row.status === 1}
            onClick={() => onBatchStatus(row.status === 1 ? 2 : 1)}
          >
            {row.status === 1
              ? t('plugin.geo.source.archive')
              : t('plugin.geo.source.restore')}
          </Button>
          <Button
            size="small"
            type="link"
            onClick={() => {
              const preset: GeoActionPreset = {
                source_type: 'source',
                source_id: row.id,
                title: (row.title || row.url || '').slice(0, 255),
                detail: row.url || '',
                due_at: row.next_review_at || 0,
              };
              props.onNewAction?.(preset);
            }}
          >
            {t('plugin.geo.action.fromSource')}
          </Button>
        </Space>
      ),
    },
  ];

  return (
    <div className="mt-normal mb-normal">
      <Row gutter={[12, 12]} style={{ marginBottom: 16 }}>
        <Col>
          <Input.Search
            allowClear
            placeholder={t('plugin.geo.source.keyword')}
            onSearch={(v) => patchFilter('keyword', v)}
            style={{ width: 200 }}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.source.source_type')}
            style={{ width: 140 }}
            options={GEO_SOURCE_TYPES.map((v) => ({
              label: t(`plugin.geo.source.type.${v}`),
              value: v,
            }))}
            onChange={(v) => patchFilter('source_type', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.source.publish_status')}
            style={{ width: 130 }}
            options={[0, 1, 2, 3, 4].map((v) => ({
              label: t(`plugin.geo.source.publish.${v}`),
              value: v,
            }))}
            onChange={(v) => patchFilter('publish_status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.source.status')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.source.status.active'), value: 1 },
              { label: t('plugin.geo.source.status.archived'), value: 2 },
            ]}
            onChange={(v) => patchFilter('status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.source.cited')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.source.cited.yes'), value: 1 },
              { label: t('plugin.geo.source.cited.no'), value: 0 },
            ]}
            onChange={(v) => patchFilter('cited', v)}
          />
        </Col>
        <Col>
          <InputNumber
            min={0}
            placeholder={t('plugin.geo.source.question_id')}
            style={{ width: 120 }}
            onChange={(v) => patchFilter('question_id', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.source.due')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.source.dueOnly'), value: 1 },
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
            setDrawerOpen(true);
          }}
        >
          {t('plugin.geo.source.add')}
        </Button>
        <Button onClick={() => setImportOpen(true)}>
          {t('plugin.geo.source.import')}
        </Button>
        <Button onClick={onExport}>{t('plugin.geo.source.export')}</Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(2)}
        >
          {t('plugin.geo.source.archive')}
        </Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(1)}
        >
          {t('plugin.geo.source.restore')}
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

      <SourceFormDrawer
        open={drawerOpen}
        record={editing}
        onClose={() => setDrawerOpen(false)}
        onSaved={fetchList}
      />
      <GeoImportModal
        open={importOpen}
        title={t('plugin.geo.source.import')}
        onClose={() => setImportOpen(false)}
        onUpload={async (file) => {
          const formData = new FormData();
          formData.append('file', file);
          const res = await importGeoSources(formData);
          if (res.code === 0) fetchList();
          return res;
        }}
      />
    </div>
  );
};

export default SourceLedgerTab;
