import {
  getGeoMonitorSetting,
  getGeoOverview,
  type GeoMetric,
  type GeoMonitorSetting,
  type GeoOverview,
} from '@/services';
import {
  GEO_FUNNEL_STAGES,
  GEO_INTENT_TYPES,
  buildDrillParams,
  formatGeoCount,
  formatGeoDeltaPP,
  formatGeoRatio,
  formatGeoRate,
  formatSiteTime,
  getSiteDateRange,
  serializeGeoFilters,
} from '../utils';
import { useIntl } from '@umijs/max';
import { Line } from '@ant-design/plots';
import {
  Button,
  Card,
  Col,
  DatePicker,
  Descriptions,
  Empty,
  Row,
  Select,
  Space,
  Statistic,
  Table,
  Tag,
  message,
} from 'antd';
import dayjs from 'dayjs';
import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import MonitorSettingDrawer from './MonitorSettingDrawer';

const { RangePicker } = DatePicker;

const VisibilityOverviewTab: React.FC<{
  monitorSetting?: GeoMonitorSetting;
  onDrill: (filters: Record<string, any>) => void;
}> = (props) => {
  const intl = useIntl();
  const t = (id: string, defaultMessage?: string) =>
    intl.formatMessage({ id, defaultMessage });

  const [loading, setLoading] = useState<boolean>(false);
  const [overview, setOverview] = useState<GeoOverview | null>(null);
  const [setting, setSetting] = useState<GeoMonitorSetting | undefined>(
    props.monitorSetting,
  );
  const [platformOptions, setPlatformOptions] = useState<
    { label: string; value: string }[]
  >([]);
  const [settingOpen, setSettingOpen] = useState<boolean>(false);
  const [dateRange, setDateRange] = useState<[dayjs.Dayjs, dayjs.Dayjs]>(() => {
    const [from, to] = getSiteDateRange();
    return [dayjs(from), dayjs(to)];
  });
  const dateTouched = useRef<boolean>(false);
  const [filters, setFilters] = useState<Record<string, any>>({});

  const timezone = setting?.timezone || 'Asia/Shanghai';

  const fetchList = useCallback(async () => {
    setLoading(true);
    try {
      const [from, to] = dateRange;
      const res = await getGeoOverview({
        date_from: from.format('YYYY-MM-DD'),
        date_to: to.format('YYYY-MM-DD'),
        ...serializeGeoFilters(filters),
      });
      setOverview(res.data || null);
    } catch (err: any) {
      message.error(err?.msg || t('plugin.geo.overview.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [dateRange, filters]);

  useEffect(() => {
    fetchList();
  }, [fetchList]);

  useEffect(() => {
    if (props.monitorSetting) {
      setSetting(props.monitorSetting);
      setPlatformOptions(
        (props.monitorSetting.platforms || []).map((p) => ({
          label: p.label || p.key,
          value: p.key,
        })),
      );
      return;
    }
    getGeoMonitorSetting()
      .then((res) => {
        const data = (res.data || {}) as GeoMonitorSetting;
        setSetting(data);
        setPlatformOptions(
          (data.platforms || []).map((p) => ({
            label: p.label || p.key,
            value: p.key,
          })),
        );
      })
      .catch(() => undefined);
  }, [props.monitorSetting]);

  // 站点时区 / now 到达后，按站点本地日期初始化默认 30 天范围（用户未改动前）。
  useEffect(() => {
    if (setting && !dateTouched.current) {
      const [from, to] = getSiteDateRange(setting.now, setting.timezone, 30);
      setDateRange([dayjs(from), dayjs(to)]);
    }
  }, [setting]);

  const patchFilter = (key: string, value: any) => {
    setFilters((prev) => ({ ...prev, [key]: value }));
  };

  const drill = (extra: Record<string, any>) => {
    const [from, to] = dateRange;
    const params = buildDrillParams(
      filters,
      {
        date_from: from.format('YYYY-MM-DD'),
        date_to: to.format('YYYY-MM-DD'),
      },
      extra,
    );
    props.onDrill(params);
  };

  const summary = overview?.summary;

  const metricCard = (
    label: string,
    metric: GeoMetric | undefined,
    drillFn?: () => void,
  ) => {
    const insufficient = !!metric?.insufficient;
    const main = formatGeoRate(metric);
    const ratio = formatGeoRatio(metric);
    const delta =
      metric?.delta_pp == null ? null : formatGeoDeltaPP(metric.delta_pp);
    return (
      <Card
        size="small"
        onClick={drillFn}
        style={{ cursor: drillFn ? 'pointer' : 'default' }}
      >
        <Space direction="vertical" size={4}>
          <span style={{ color: '#888', fontSize: 12 }}>{label}</span>
          <Statistic
            valueStyle={{ fontSize: 22 }}
            title={undefined}
            value={main}
            suffix={
              insufficient ? (
                <Tag color="orange">{t('plugin.geo.overview.insufficient')}</Tag>
              ) : null
            }
          />
          <span style={{ fontSize: 12, color: '#888' }}>
            {ratio}
            {delta ? ` (${delta}pp)` : ''}
          </span>
        </Space>
      </Card>
    );
  };

  const countCard = (label: string, value: number | undefined) => (
    <Card size="small">
      <Space direction="vertical" size={4}>
        <span style={{ color: '#888', fontSize: 12 }}>{label}</span>
        <Statistic valueStyle={{ fontSize: 22 }} value={formatGeoCount(value)} />
      </Space>
    </Card>
  );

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

  const trendData = useMemo(() => {
    const points = overview?.trend || [];
    const rows: Record<string, any>[] = [];
    const mentionLabel = t('plugin.geo.overview.mention_rate');
    const recLabel = t('plugin.geo.overview.recommendation_rate');
    points.forEach((p) => {
      const mention = p.mention_rate?.rate;
      rows.push({
        date: p.date,
        name: mentionLabel,
        value: mention == null ? null : +(mention * 100).toFixed(1),
      });
      const rec = p.recommendation_rate?.rate;
      rows.push({
        date: p.date,
        name: recLabel,
        value: rec == null ? null : +(rec * 100).toFixed(1),
      });
    });
    return rows;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [overview]);

  const trendHasData = trendData.some((r) => r.value != null);

  const hasData =
    overview &&
    ((overview.summary?.valid_samples?.value ?? 0) > 0 ||
      (overview.trend || []).length > 0);

  const trendConfig = {
    data: trendData,
    xField: 'date',
    yField: 'value',
    seriesField: 'name',
    colorField: 'name',
    smooth: true,
    yAxis: {
      label: {
        formatter: (v: any) => `${v}%`,
      },
    },
    legend: { color: { position: 'top' } },
    height: 260,
  };

  return (
    <div className="mt-normal mb-normal">
      <Row gutter={[12, 12]} style={{ marginBottom: 16 }} align="middle">
        <Col>
          <RangePicker
            format="YYYY-MM-DD"
            value={dateRange}
            onChange={(range) => {
              dateTouched.current = true;
              if (range && range[0] && range[1]) {
                setDateRange(range as [dayjs.Dayjs, dayjs.Dayjs]);
              }
            }}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.common.platform')}
            style={{ width: 140 }}
            options={platformOptions}
            onChange={(v) => patchFilter('platform', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.overview.intent_type')}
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
            placeholder={t('plugin.geo.overview.funnel_stage')}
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
            placeholder={t('plugin.geo.overview.place_id')}
            style={{ width: 150 }}
            options={placeOptions}
            onChange={(v) => patchFilter('place_id', v)}
          />
        </Col>
        <Col>
          <Select
            allowClear
            placeholder={t('plugin.geo.overview.business_id')}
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
          <Select
            allowClear
            placeholder={t('plugin.geo.overview.sample_mode')}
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
            placeholder={t('plugin.geo.overview.question_status')}
            style={{ width: 130 }}
            options={[
              { label: t('plugin.geo.overview.q_all'), value: 'all' },
              { label: t('plugin.geo.overview.q_active'), value: 'active' },
            ]}
            onChange={(v) => patchFilter('question_status', v)}
          />
        </Col>
        <Col style={{ marginLeft: 'auto' }}>
          <Space>
            <Button onClick={() => setSettingOpen(true)}>
              {t('plugin.geo.overview.setting')}
            </Button>
          </Space>
        </Col>
      </Row>

      {!hasData ? (
        <Empty description={t('plugin.geo.overview.empty')}>
          <Button type="primary" onClick={() => drill({})}>
            {t('plugin.geo.overview.goSamples')}
          </Button>
        </Empty>
      ) : (
        <>
          <Row gutter={[12, 12]}>
            <Col xs={12} md={8} xl={6}>
              {countCard(
                t('plugin.geo.overview.valid_samples'),
                summary?.valid_samples?.value,
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              <Card
                size="small"
                onClick={() => drill({ analysis_status: 0 })}
                style={{ cursor: 'pointer' }}
              >
                <Space direction="vertical" size={4}>
                  <span style={{ color: '#888', fontSize: 12 }}>
                    {t('plugin.geo.overview.pending_samples')}
                  </span>
                  <Statistic
                    valueStyle={{ fontSize: 22 }}
                    value={formatGeoCount(summary?.pending_samples?.value)}
                  />
                </Space>
              </Card>
            </Col>
            <Col xs={12} md={8} xl={6}>
              {metricCard(
                t('plugin.geo.overview.mention_rate'),
                summary?.mention_rate,
                () => drill({ brand_mentioned: 1 }),
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              {metricCard(
                t('plugin.geo.overview.candidate_rate'),
                summary?.candidate_rate,
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              {metricCard(
                t('plugin.geo.overview.recommendation_rate'),
                summary?.recommendation_rate,
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              {metricCard(
                t('plugin.geo.overview.own_citation_rate'),
                summary?.own_citation_rate,
                () => drill({ citation_observable: 1, has_own_citation: 1 }),
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              {countCard(
                t('plugin.geo.overview.citation_observable_samples'),
                summary?.citation_observable_samples?.value,
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              {metricCard(
                t('plugin.geo.overview.accuracy_rate'),
                summary?.accuracy_rate,
              )}
            </Col>
            <Col xs={12} md={8} xl={6}>
              {countCard(
                t('plugin.geo.overview.fact_error_samples'),
                summary?.fact_error_samples?.value,
              )}
            </Col>
          </Row>

          <Row gutter={[12, 16]} style={{ marginTop: 16 }}>
            <Col xs={24} lg={12}>
              <Card size="small" title={t('plugin.geo.overview.by_platform')}>
                <Table
                  size="small"
                  pagination={false}
                  rowKey="platform"
                  dataSource={overview?.by_platform || []}
                  loading={loading}
                  columns={[
                    {
                      title: t('plugin.geo.common.platform'),
                      dataIndex: 'label',
                      render: (v: string, row: any) => v || row.platform,
                    },
                    {
                      title: t('plugin.geo.overview.valid_samples'),
                      dataIndex: 'valid_samples',
                      width: 90,
                    },
                    {
                      title: t('plugin.geo.overview.mention_rate'),
                      render: (_: any, row: any) => formatGeoRate(row.mention_rate),
                    },
                    {
                      title: t('plugin.geo.overview.recommendation_rate'),
                      render: (_: any, row: any) =>
                        formatGeoRate(row.recommendation_rate),
                    },
                    {
                      title: t('plugin.geo.overview.own_citation_rate'),
                      render: (_: any, row: any) =>
                        formatGeoRate(row.own_citation_rate),
                    },
                  ]}
                />
              </Card>
            </Col>
            <Col xs={24} lg={12}>
              <Card size="small" title={t('plugin.geo.overview.by_intent')}>
                <Table
                  size="small"
                  pagination={false}
                  rowKey="intent_type"
                  dataSource={overview?.by_intent || []}
                  loading={loading}
                  columns={[
                    {
                      title: t('plugin.geo.overview.intent_type'),
                      dataIndex: 'intent_type',
                      render: (v: string) => t(`plugin.geo.intent.${v}`),
                    },
                    {
                      title: t('plugin.geo.overview.valid_samples'),
                      dataIndex: 'valid_samples',
                      width: 90,
                    },
                    {
                      title: t('plugin.geo.overview.mention_rate'),
                      render: (_: any, row: any) => formatGeoRate(row.mention_rate),
                    },
                    {
                      title: t('plugin.geo.overview.recommendation_rate'),
                      render: (_: any, row: any) =>
                        formatGeoRate(row.recommendation_rate),
                    },
                  ]}
                />
              </Card>
            </Col>
          </Row>

          <Card
            size="small"
            title={t('plugin.geo.overview.trend')}
            style={{ marginTop: 16 }}
          >
            {trendHasData ? (
              <Line {...trendConfig} />
            ) : (
              <Empty description={t('plugin.geo.overview.empty')} />
            )}
            <Table
              size="small"
              pagination={false}
              rowKey="date"
              dataSource={overview?.trend || []}
              loading={loading}
              style={{ marginTop: 12 }}
              columns={[
                { title: t('plugin.geo.overview.trendDate'), dataIndex: 'date' },
                {
                  title: t('plugin.geo.overview.valid_samples'),
                  dataIndex: 'valid_samples',
                  width: 100,
                },
                {
                  title: t('plugin.geo.overview.mention_rate'),
                  render: (_: any, row: any) => formatGeoRate(row.mention_rate),
                },
                {
                  title: t('plugin.geo.overview.recommendation_rate'),
                  render: (_: any, row: any) =>
                    formatGeoRate(row.recommendation_rate),
                },
              ]}
            />
          </Card>

          <Row gutter={[12, 16]} style={{ marginTop: 16 }}>
            <Col xs={24} lg={12}>
              <Card size="small" title={t('plugin.geo.overview.coverage')}>
                <Descriptions size="small" column={2}>
                  <Descriptions.Item label={t('plugin.geo.overview.active_questions')}>
                    {overview?.coverage?.active_questions ?? '-'}
                  </Descriptions.Item>
                  <Descriptions.Item label={t('plugin.geo.overview.sampled_questions')}>
                    {overview?.coverage?.sampled_questions ?? '-'}
                  </Descriptions.Item>
                  <Descriptions.Item label={t('plugin.geo.overview.unsampled_questions')}>
                    {overview?.coverage?.unsampled_questions ?? '-'}
                  </Descriptions.Item>
                  <Descriptions.Item label={t('plugin.geo.overview.pending_samples')}>
                    {overview?.coverage?.pending_samples ?? '-'}
                  </Descriptions.Item>
                </Descriptions>
              </Card>
            </Col>
            <Col xs={24} lg={12}>
              <Card size="small" title={t('plugin.geo.overview.latest_audit')}>
                {overview?.latest_audit ? (
                  <Descriptions size="small" column={2}>
                    <Descriptions.Item label={t('plugin.geo.overview.auditScore')}>
                      {overview.latest_audit.score}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('plugin.geo.overview.auditGrade')}>
                      {overview.latest_audit.grade}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('plugin.geo.overview.auditStatus')}>
                      {overview.latest_audit.status}
                    </Descriptions.Item>
                    <Descriptions.Item label={t('plugin.geo.overview.auditTime')}>
                      {formatSiteTime(overview.latest_audit.created_time, timezone)}
                    </Descriptions.Item>
                    {overview.latest_audit.fail_reason ? (
                      <Descriptions.Item
                        label={t('plugin.geo.overview.auditFailReason')}
                        span={2}
                      >
                        {overview.latest_audit.fail_reason}
                      </Descriptions.Item>
                    ) : null}
                  </Descriptions>
                ) : (
                  <Empty description={t('plugin.geo.overview.noAudit')} />
                )}
              </Card>
            </Col>
          </Row>

          <Card
            size="small"
            title={t('plugin.geo.overview.crawl_7d')}
            style={{ marginTop: 16 }}
          >
            <Descriptions size="small" column={1}>
              <Descriptions.Item label={t('plugin.geo.overview.crawl_requests')}>
                {overview?.crawl_7d?.requests ?? '-'}
              </Descriptions.Item>
            </Descriptions>
            <Table
              size="small"
              pagination={false}
              rowKey={(row) => `${row.vendor}-${row.kind}`}
              dataSource={overview?.crawl_7d?.by_vendor || []}
              columns={[
                { title: t('plugin.geo.overview.vendor'), dataIndex: 'vendor' },
                { title: t('plugin.geo.overview.kind'), dataIndex: 'kind' },
                {
                  title: t('plugin.geo.overview.crawl_requests'),
                  dataIndex: 'requests',
                  width: 100,
                },
              ]}
            />
          </Card>
        </>
      )}

      <MonitorSettingDrawer
        open={settingOpen}
        onClose={() => setSettingOpen(false)}
        onSaved={fetchList}
      />
    </div>
  );
};

export default VisibilityOverviewTab;
