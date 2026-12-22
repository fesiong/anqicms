import {
  exportGeoQuestions,
  getGeoMonitorSetting,
  getGeoQuestions,
  importGeoQuestions,
  setGeoQuestionStatus,
  type GeoMonitorSetting,
  type GeoQuestionRow,
} from '@/services';
import {
  GEO_FUNNEL_STAGES,
  GEO_INTENT_TYPES,
  formatGeoCount,
  formatGeoRate,
  formatGeoTimestamp,
  platformLabel,
  serializeGeoFilters,
} from '../utils';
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
import GeoImportModal from './GeoImportModal';
import QuestionBriefModal from './QuestionBriefModal';
import QuestionFormDrawer from './QuestionFormDrawer';
import type { GeoActionPreset } from './ActionFormDrawer';

const QuestionBankTab: React.FC<{
  monitorSetting?: GeoMonitorSetting;
  onNewAction?: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoQuestionRow[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [current, setCurrent] = useState<number>(1);
  const [pageSize, setPageSize] = useState<number>(20);
  const [filters, setFilters] = useState<Record<string, any>>({});
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [platforms, setPlatforms] = useState<{ key: string; label: string }[]>([]);
  const [setting, setSetting] = useState<GeoMonitorSetting | undefined>(
    props.monitorSetting,
  );
  const [drawerOpen, setDrawerOpen] = useState<boolean>(false);
  const [editing, setEditing] = useState<GeoQuestionRow | null>(null);
  const [importOpen, setImportOpen] = useState<boolean>(false);
  const [briefOpen, setBriefOpen] = useState<boolean>(false);
  const [briefQuestion, setBriefQuestion] = useState<{
    id: number;
    title: string;
  } | null>(null);

  const fetchList = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getGeoQuestions({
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

  useEffect(() => {
    if (props.monitorSetting) {
      setSetting(props.monitorSetting);
      setPlatforms(props.monitorSetting.platforms || []);
      return;
    }
    getGeoMonitorSetting()
      .then((res) => {
        const data = (res.data || {}) as GeoMonitorSetting;
        setSetting(data);
        setPlatforms(data.platforms || []);
      })
      .catch(() => undefined);
  }, [props.monitorSetting]);

  const patchFilter = (key: string, value: any) => {
    setCurrent(1);
    setFilters((prev) => ({ ...prev, [key]: value }));
  };

  const onBatchStatus = async (status: number) => {
    if (selectedIds.length === 0) return;
    const res = await setGeoQuestionStatus({ ids: selectedIds, status });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    setSelectedIds([]);
    fetchList();
  };

  const onExport = async () => {
    try {
      const res = await exportGeoQuestions(serializeGeoFilters(filters));
      const blob: Blob = res.data;
      const disposition: string = res.headers?.['content-disposition'] || '';
      const match = /filename="?([^"]+)"?/.exec(disposition);
      const filename = match?.[1] || 'geo-questions.csv';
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

  const statusTag = (status: number) => {
    const map: Record<number, { label: string; color: string }> = {
      1: { label: t('plugin.geo.question.status.active'), color: 'green' },
      0: { label: t('plugin.geo.question.status.paused'), color: 'orange' },
      2: { label: t('plugin.geo.question.status.archived'), color: 'default' },
    };
    const hit = map[status] || map[1];
    return <Tag color={hit.color}>{hit.label}</Tag>;
  };

  const placeOptions = (setting?.places || []).map((p) => ({
    label: p.label,
    value: p.id,
  }));
  const businessOptions = (setting?.businesses || []).map((b) => ({
    label: b.label,
    value: b.id,
  }));
  const localeOptions = (setting?.locales || []).map((l) => ({
    label: l,
    value: l,
  }));

  const columns = [
    {
      title: t('plugin.geo.question.questionText'),
      dataIndex: 'question',
      ellipsis: true,
      render: (v: string) => v || '-',
    },
    {
      title: t('plugin.geo.question.intent_type'),
      dataIndex: 'intent_type',
      width: 120,
      render: (v: string) => t(`plugin.geo.intent.${v}`),
    },
    {
      title: t('plugin.geo.question.funnel_stage'),
      dataIndex: 'funnel_stage',
      width: 130,
      render: (v: string) => t(`plugin.geo.funnel.${v}`),
    },
    {
      title: t('plugin.geo.question.platforms'),
      dataIndex: 'platforms',
      width: 160,
      render: (list: string[]) =>
        (list || []).map((key) => (
          <Tag key={key}>{platformLabel(platforms, key)}</Tag>
        )),
    },
    {
      title: t('plugin.geo.question.place_id'),
      dataIndex: 'place_id',
      width: 90,
      render: (v: number) => formatGeoCount(v),
    },
    {
      title: t('plugin.geo.question.business_id'),
      dataIndex: 'business_id',
      width: 90,
      render: (v: number) => formatGeoCount(v),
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
      title: t('plugin.geo.question.valid_samples'),
      dataIndex: 'valid_sample_count',
      width: 90,
      render: (v: number) => formatGeoCount(v),
    },
    {
      title: t('plugin.geo.question.pending_samples'),
      dataIndex: 'pending_sample_count',
      width: 90,
      render: (v: number) => formatGeoCount(v),
    },
    {
      title: t('plugin.geo.question.last_sampled_at'),
      dataIndex: 'last_sampled_at',
      width: 150,
      render: (v: number) => formatGeoTimestamp(v),
    },
    {
      title: t('plugin.geo.question.recent_mention_rate'),
      dataIndex: 'recent_mention_rate',
      width: 110,
      render: (v: any) => formatGeoRate(v),
    },
    {
      title: t('plugin.geo.common.status'),
      dataIndex: 'status',
      width: 100,
      render: (v: number) => statusTag(v),
    },
    {
      title: t('plugin.geo.common.operation'),
      width: 260,
      render: (_: any, row: GeoQuestionRow) => (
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
          <Button
            size="small"
            type="link"
            onClick={() => {
              const preset: GeoActionPreset = {
                source_type: 'question',
                question_id: row.id,
                title: (row.question || '').slice(0, 255),
                detail: [
                  row.question || '',
                  (row.target_urls || []).length
                    ? `${t('plugin.geo.question.target_urls')}: ${(row.target_urls || []).join(', ')}`
                    : '',
                ]
                  .filter(Boolean)
                  .join('\n'),
              };
              props.onNewAction?.(preset);
            }}
          >
            {t('plugin.geo.question.createAction')}
          </Button>
          <Button
            size="small"
            type="link"
            onClick={() => {
              setBriefQuestion({ id: row.id, title: row.question });
              setBriefOpen(true);
            }}
          >
            {t('plugin.geo.question.brief')}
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
            placeholder={t('plugin.geo.question.keyword')}
            onSearch={(v) => patchFilter('keyword', v)}
            style={{ width: 200 }}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.common.status')}
            style={{ width: 130 }}
            options={[
              { label: t('plugin.geo.question.status.active'), value: 1 },
              { label: t('plugin.geo.question.status.paused'), value: 0 },
              { label: t('plugin.geo.question.status.archived'), value: 2 },
            ]}
            onChange={(v) => patchFilter('status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.question.intent_type')}
            style={{ width: 150 }}
            options={GEO_INTENT_TYPES.map((v) => ({
              label: t(`plugin.geo.intent.${v}`),
              value: v,
            }))}
            onChange={(v) => patchFilter('intent_type', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.question.funnel_stage')}
            style={{ width: 150 }}
            options={GEO_FUNNEL_STAGES.map((v) => ({
              label: t(`plugin.geo.funnel.${v}`),
              value: v,
            }))}
            onChange={(v) => patchFilter('funnel_stage', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.question.place_id')}
            style={{ width: 150 }}
            options={placeOptions}
            onChange={(v) => patchFilter('place_id', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.question.business_id')}
            style={{ width: 150 }}
            options={businessOptions}
            onChange={(v) => patchFilter('business_id', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.common.locale')}
            style={{ width: 120 }}
            options={localeOptions}
            onChange={(v) => patchFilter('locale', v)}
          />
        </Col>
        <Col>
          <Input
            allowClear
            placeholder={t('plugin.geo.question.tag')}
            style={{ width: 120 }}
            onChange={(e) => patchFilter('tag', e.target.value)}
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
      </Row>

      <Space style={{ marginBottom: 16 }} wrap>
        <Button
          type="primary"
          onClick={() => {
            setEditing(null);
            setDrawerOpen(true);
          }}
        >
          {t('plugin.geo.question.add')}
        </Button>
        <Button onClick={() => setImportOpen(true)}>
          {t('plugin.geo.question.import')}
        </Button>
        <Button onClick={onExport}>{t('plugin.geo.question.export')}</Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(1)}
        >
          {t('plugin.geo.question.batchActive')}
        </Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(0)}
        >
          {t('plugin.geo.question.batchPause')}
        </Button>
        <Button
          disabled={selectedIds.length === 0}
          onClick={() => onBatchStatus(2)}
        >
          {t('plugin.geo.question.batchArchive')}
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

      <QuestionFormDrawer
        open={drawerOpen}
        record={editing}
        onClose={() => setDrawerOpen(false)}
        onSaved={fetchList}
      />
      <GeoImportModal
        open={importOpen}
        title={t('plugin.geo.question.import')}
        onClose={() => setImportOpen(false)}
        onUpload={async (file) => {
          const formData = new FormData();
          formData.append('file', file);
          const res = await importGeoQuestions(formData);
          if (res.code === 0) fetchList();
          return res;
        }}
      />
      <QuestionBriefModal
        open={briefOpen}
        questionId={briefQuestion?.id ?? null}
        initialTitle={briefQuestion?.title}
        onClose={() => setBriefOpen(false)}
      />
    </div>
  );
};

export default QuestionBankTab;
