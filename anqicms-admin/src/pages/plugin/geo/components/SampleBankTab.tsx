import {
  confirmGeoSamples,
  exportGeoSamples,
  getGeoMonitorSetting,
  getGeoSamples,
  importGeoSamples,
  setGeoSampleStatus,
  type GeoMonitorSetting,
  type GeoSampleRow,
} from '@/services';
import {
  GEO_INTENT_TYPES,
  formatGeoCount,
  formatGeoTimestamp,
  mergeDrillFilters,
  serializeGeoFilters,
} from '../utils';
import { useIntl } from '@umijs/max';
import {
  Button,
  Col,
  DatePicker,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Table,
  Tag,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useCallback, useEffect, useState } from 'react';
import GeoImportModal from './GeoImportModal';
import SampleFormDrawer from './SampleFormDrawer';
import type { GeoActionPreset } from './ActionFormDrawer';

const SampleBankTab: React.FC<{
  initialFilters?: Record<string, any>;
  monitorSetting?: GeoMonitorSetting;
  onNewAction?: (preset: GeoActionPreset) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [rows, setRows] = useState<GeoSampleRow[]>([]);
  const [total, setTotal] = useState<number>(0);
  const [current, setCurrent] = useState<number>(1);
  const [pageSize, setPageSize] = useState<number>(20);
  const [filters, setFilters] = useState<Record<string, any>>(
    props.initialFilters || {},
  );
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [platforms, setPlatforms] = useState<{ key: string; label: string }[]>([]);
  const [setting, setSetting] = useState<GeoMonitorSetting | undefined>(
    props.monitorSetting,
  );
  const [drawerOpen, setDrawerOpen] = useState<boolean>(false);
  const [editingId, setEditingId] = useState<number | null>(null);
  const [importOpen, setImportOpen] = useState<boolean>(false);
  const [dateRange, setDateRange] = useState<[dayjs.Dayjs | null, dayjs.Dayjs | null] | null>(null);

  const fetchList = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getGeoSamples({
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

  // 看板下钻：与本地已有筛选合并，不覆盖掉自定义条件。
  useEffect(() => {
    if (props.initialFilters) {
      setCurrent(1);
      setFilters((prev) => mergeDrillFilters(prev, props.initialFilters));
    }
  }, [props.initialFilters]);

  const patchFilter = (key: string, value: any) => {
    setCurrent(1);
    setFilters((prev) => ({ ...prev, [key]: value }));
  };

  const onDateRangeChange = (range: any) => {
    setDateRange(range);
    setCurrent(1);
    setFilters((prev) => ({
      ...prev,
      date_from: range?.[0] ? range[0].format('YYYY-MM-DD') : '',
      date_to: range?.[1] ? range[1].format('YYYY-MM-DD') : '',
    }));
  };

  const onBatchConfirm = async () => {
    if (selectedIds.length === 0) return;
    const res = await confirmGeoSamples({ ids: selectedIds });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    setSelectedIds([]);
    fetchList();
  };

  const onToggleStatus = async (row: GeoSampleRow) => {
    const next = row.status === 1 ? 0 : 1;
    const res = await setGeoSampleStatus({ id: row.id, status: next });
    if (res.code !== 0) {
      message.error(res.msg || t('plugin.geo.common.saveFailed'));
      return;
    }
    message.success(res.msg || t('plugin.geo.common.saveSuccess'));
    fetchList();
  };

  const onExport = async () => {
    try {
      const res = await exportGeoSamples(serializeGeoFilters(filters));
      const blob: Blob = res.data;
      const disposition: string = res.headers?.['content-disposition'] || '';
      const match = /filename="?([^"]+)"?/.exec(disposition);
      const filename = match?.[1] || 'geo-samples.csv';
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

  const brandTag = (v: number) => {
    const map: Record<number, { label: string; color: string }> = {
      0: { label: t('plugin.geo.sample.brand.no'), color: 'default' },
      1: { label: t('plugin.geo.sample.brand.yes'), color: 'green' },
      2: { label: t('plugin.geo.sample.brand.pending'), color: 'orange' },
    };
    const hit = map[v] || map[2];
    return <Tag color={hit.color}>{hit.label}</Tag>;
  };

  const ownCitation = (row: GeoSampleRow) => {
    if (!row.citation_observable) {
      return t('plugin.geo.sample.own.unobservable');
    }
    return row.has_own_citation
      ? t('plugin.geo.sample.own.yes')
      : t('plugin.geo.sample.own.no');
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
      title: t('plugin.geo.sample.question_text'),
      dataIndex: 'question_text',
      ellipsis: true,
      render: (v: string) => v || '-',
    },
    {
      title: t('plugin.geo.sample.platform'),
      dataIndex: 'platform_label',
      width: 120,
      render: (v: string, row: GeoSampleRow) => v || row.platform,
    },
    {
      title: t('plugin.geo.sample.sampled_at'),
      dataIndex: 'sampled_at',
      width: 150,
      render: (v: number) => formatGeoTimestamp(v),
    },
    {
      title: t('plugin.geo.sample.recommendation_level'),
      dataIndex: 'recommendation_level',
      width: 120,
      render: (v: number) => t(`plugin.geo.sample.level.${v}`),
    },
    {
      title: t('plugin.geo.sample.brand_mentioned'),
      dataIndex: 'brand_mentioned',
      width: 100,
      render: (v: number) => brandTag(v),
    },
    {
      title: t('plugin.geo.sample.own_citation'),
      dataIndex: 'has_own_citation',
      width: 110,
      render: (_: boolean, row: GeoSampleRow) => ownCitation(row),
    },
    {
      title: t('plugin.geo.sample.accuracy_status'),
      dataIndex: 'accuracy_status',
      width: 110,
      render: (v: number) => t(`plugin.geo.sample.accuracy.${v}`),
    },
    {
      title: t('plugin.geo.sample.analysis_status'),
      dataIndex: 'analysis_status',
      width: 100,
      render: (v: number) =>
        v === 1
          ? t('plugin.geo.sample.analysis.confirmed')
          : t('plugin.geo.sample.analysis.pending'),
    },
    {
      title: t('plugin.geo.sample.screenshots'),
      dataIndex: 'screenshot_count',
      width: 80,
      render: (v: number) => formatGeoCount(v),
    },
    {
      title: t('plugin.geo.common.operation'),
      width: 260,
      render: (_: any, row: GeoSampleRow) => (
        <Space size={4} wrap>
          <Button
            size="small"
            type="link"
            onClick={() => {
              setEditingId(row.id);
              setDrawerOpen(true);
            }}
          >
            {t('plugin.geo.common.edit')}
          </Button>
          <Button
            size="small"
            type="link"
            danger={row.status === 1}
            onClick={() => onToggleStatus(row)}
          >
            {row.status === 1
              ? t('plugin.geo.sample.invalidate')
              : t('plugin.geo.sample.restore')}
          </Button>
          <Button
            size="small"
            type="link"
            onClick={() => {
              const preset: GeoActionPreset = {
                source_type: 'sample',
                sample_id: row.id,
                question_id: row.question_id,
                title: (row.question_text || '').slice(0, 255),
                detail: [
                  row.question_text || '',
                  `${t('plugin.geo.sample.platform')}: ${row.platform_label || row.platform}`,
                  `${t('plugin.geo.sample.accuracy_status')}: ${t(`plugin.geo.sample.accuracy.${row.accuracy_status}`)}`,
                  `${t('plugin.geo.sample.own_citation')}: ${ownCitation(row)}`,
                ]
                  .filter(Boolean)
                  .join('\n'),
              };
              props.onNewAction?.(preset);
            }}
          >
            {t('plugin.geo.action.fromSample')}
          </Button>
        </Space>
      ),
    },
  ];

  const levelOptions = [0, 1, 2, 3, 4, 9].map((v) => ({
    label: t(`plugin.geo.sample.level.${v}`),
    value: v,
  }));
  const accuracyOptions = [0, 1, 2, 3, 4].map((v) => ({
    label: t(`plugin.geo.sample.accuracy.${v}`),
    value: v,
  }));

  return (
    <div className="mt-normal mb-normal">
      <Row gutter={[12, 12]} style={{ marginBottom: 16 }}>
        <Col>
          <Input.Search
            allowClear
            placeholder={t('plugin.geo.sample.keyword')}
            onSearch={(v) => patchFilter('keyword', v)}
            style={{ width: 180 }}
          />
        </Col>
        <Col>
          <InputNumber
            min={0}
            placeholder={t('plugin.geo.sample.question_id')}
            style={{ width: 110 }}
            onChange={(v) => patchFilter('question_id', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.platform')}
            style={{ width: 140 }}
            options={platforms.map((p) => ({ label: p.label, value: p.key }))}
            onChange={(v) => patchFilter('platform', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.common.status')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.sample.status.valid'), value: 1 },
              { label: t('plugin.geo.sample.status.invalid'), value: 0 },
            ]}
            onChange={(v) => patchFilter('status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.sample_mode')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.sample.mode.manual'), value: 'manual' },
              { label: t('plugin.geo.sample.mode.csv'), value: 'csv' },
            ]}
            onChange={(v) => patchFilter('sample_mode', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.analysis_status')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.sample.analysis.pending'), value: 0 },
              { label: t('plugin.geo.sample.analysis.confirmed'), value: 1 },
            ]}
            onChange={(v) => patchFilter('analysis_status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.brand_mentioned')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.sample.brand.no'), value: 0 },
              { label: t('plugin.geo.sample.brand.yes'), value: 1 },
              { label: t('plugin.geo.sample.brand.pending'), value: 2 },
            ]}
            onChange={(v) => patchFilter('brand_mentioned', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.recommendation_level')}
            style={{ width: 140 }}
            options={levelOptions}
            onChange={(v) => patchFilter('recommendation_level', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.accuracy_status')}
            style={{ width: 130 }}
            options={accuracyOptions}
            onChange={(v) => patchFilter('accuracy_status', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.citation_observable')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.common.yes'), value: 1 },
              { label: t('plugin.geo.common.no'), value: 0 },
            ]}
            onChange={(v) => patchFilter('citation_observable', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.has_own_citation')}
            style={{ width: 120 }}
            options={[
              { label: t('plugin.geo.common.yes'), value: 1 },
              { label: t('plugin.geo.common.no'), value: 0 },
            ]}
            onChange={(v) => patchFilter('has_own_citation', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.sample.intent_type')}
            style={{ width: 140 }}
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
            placeholder={t('plugin.geo.question.place_id')}
            style={{ width: 140 }}
            options={placeOptions}
            onChange={(v) => patchFilter('place_id', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.question.business_id')}
            style={{ width: 140 }}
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
          <DatePicker.RangePicker
            format="YYYY-MM-DD"
            value={dateRange}
            onChange={onDateRangeChange}
          />
        </Col>
      </Row>

      <Space style={{ marginBottom: 16 }} wrap>
        <Button
          type="primary"
          onClick={() => {
            setEditingId(null);
            setDrawerOpen(true);
          }}
        >
          {t('plugin.geo.sample.add')}
        </Button>
        <Button onClick={() => setImportOpen(true)}>
          {t('plugin.geo.sample.import')}
        </Button>
        <Button onClick={onExport}>{t('plugin.geo.sample.export')}</Button>
        <Button disabled={selectedIds.length === 0} onClick={onBatchConfirm}>
          {t('plugin.geo.sample.batchConfirm')}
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

      <SampleFormDrawer
        open={drawerOpen}
        sampleId={editingId}
        onClose={() => setDrawerOpen(false)}
        onSaved={fetchList}
      />
      <GeoImportModal
        open={importOpen}
        title={t('plugin.geo.sample.import')}
        onClose={() => setImportOpen(false)}
        onUpload={async (file) => {
          const formData = new FormData();
          formData.append('file', file);
          const res = await importGeoSamples(formData);
          if (res.code === 0) fetchList();
          return res;
        }}
      />
    </div>
  );
};

export default SampleBankTab;
